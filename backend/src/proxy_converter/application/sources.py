"""Source domain (issue #31): subscription and inline node sources.

Storage shape (``state["source_book"]``)::

    {
      "revision": 1,
      "items": [
        {"id": "s…", "name": …, "kind": "subscription"|"inline",
         "enabled": true, "revision": 1, "created_at": …, "updated_at": …,
         # subscription only:
         "url_sealed", "masked_url", "excluded": [name, …],
         "preview": {"fetched_at", "error", "nodes"},
         # inline only:
         "nodes": [node_record]}
      ],
    }

Every mutation bumps both the item revision and the book revision. Subscription
URLs are sealed with ``SecretBox`` and only the masked form ever leaves the
service; previews carry names, protocol labels and masked endpoints — never
addresses or credentials.
"""

from __future__ import annotations

import hashlib
import secrets
import socket
import urllib.error
import urllib.request
from copy import deepcopy
from typing import Any, Callable
from urllib.parse import urlsplit

from ..core.regions import normalize_regions
from ..core.nodes import (
    NodeParseError,
    masked_endpoint,
    node_id_for,
    parse_vless_uri,
)
from ..core.references import KIND_SOURCE, ObjectRef, referrers
from ..core.subscriptions import (
    SubscriptionParseError,
    parse_subscription,
    parse_subscription_node_links,
)
from ..shared.errors import ApiError, ErrorCode
from ..storage.workspace import Workspace
from ..web.schemas import NodeInput
from .common import diag as _diag, not_found as _not_found, now as _now
from .common import revision_conflict

_FETCH_TIMEOUT = 20
_MAX_BYTES = 2_000_000


def _revision_conflict() -> ApiError:
    return revision_conflict("expected_revision does not match the current revision.")


def _empty_book() -> dict[str, Any]:
    return {"revision": 1, "items": []}


def book_of(state: dict[str, Any]) -> dict[str, Any]:
    """Return the source book, normalizing state written before #31.

    Read-only callers get the live object; writers must call this inside a
    transaction so the default is persisted.
    """
    book = state.get("source_book")
    if not isinstance(book, dict):
        book = _empty_book()
        state["source_book"] = book
    book.setdefault("revision", 1)
    book.setdefault("items", [])
    return book


def mask_subscription_url(url: str) -> str:
    """Scheme + host only; path, query and fragment are dropped."""
    try:
        split = urlsplit(url)
    except ValueError:
        return "https://***/…"
    host = split.hostname or "***"
    return f"{split.scheme}://{host}/…"


def _safe_error(code: str, message: str) -> dict[str, str]:
    return {"code": code, "message": message}


def redacted_subscription_error(exc: BaseException) -> dict[str, str]:
    """Return a stable fetch/parse reason without echoing exception details."""
    code = getattr(exc, "code", None)
    messages = {
        "SUBSCRIPTION_EMPTY": "The subscription response was empty.",
        "SUBSCRIPTION_PARSE": "The subscription response is not a supported proxy list.",
        "SUBSCRIPTION_FETCH": "The subscription could not be reached.",
        "SUBSCRIPTION_TIMEOUT": "The subscription request timed out.",
        "SUBSCRIPTION_TOO_LARGE": "The subscription response was too large.",
        "SUBSCRIPTION_INSECURE": "The subscription redirected to a non-HTTPS URL.",
        "INVALID_INPUT": "The subscription contains a VLESS node that cannot be parsed.",
        "UNSUPPORTED_NODE": "The subscription contains a VLESS node with unsupported options.",
    }
    if code == "SUBSCRIPTION_HTTP":
        message_text = str(getattr(exc, "message", ""))
        words = message_text.split()
        status = next(
            (
                words[index + 1].rstrip(".")
                for index, word in enumerate(words[:-1])
                if word.upper() == "HTTP"
                and len(words[index + 1].rstrip(".")) == 3
                and words[index + 1].rstrip(".").isdigit()
            ),
            None,
        )
        message = (
            f"The subscription server returned HTTP {status}."
            if status
            else "The subscription server returned an HTTP error."
        )
        return _safe_error(code, message)
    if code not in messages:
        code = "SUBSCRIPTION_FETCH"
    return _safe_error(code, messages[code])


def fetch_subscription(url: str) -> str:
    """One-off HTTPS fetch. Never echoes the URL in an error message."""
    request = urllib.request.Request(
        url,
        headers={
            "User-Agent": "clash.meta/proxy-converter-stack",
            "Accept": "text/yaml, application/json, text/plain, */*",
        },
    )
    try:
        with urllib.request.urlopen(request, timeout=_FETCH_TIMEOUT) as resp:
            final = resp.geturl()
            if not final.lower().startswith("https://"):
                raise SubscriptionParseError(
                    "SUBSCRIPTION_INSECURE",
                    "The subscription redirected to a non-HTTPS URL.",
                )
            raw = resp.read(_MAX_BYTES + 1)
    except urllib.error.HTTPError as exc:
        raise SubscriptionParseError(
            "SUBSCRIPTION_HTTP", f"The subscription server returned HTTP {exc.code}."
        ) from None
    except urllib.error.URLError as exc:
        reason = exc.reason
        if isinstance(reason, (TimeoutError, socket.timeout)):
            raise SubscriptionParseError(
                "SUBSCRIPTION_TIMEOUT", "The subscription request timed out."
            ) from None
        raise SubscriptionParseError(
            "SUBSCRIPTION_FETCH", "The subscription could not be reached."
        ) from None
    except (TimeoutError, socket.timeout):
        raise SubscriptionParseError(
            "SUBSCRIPTION_TIMEOUT", "The subscription request timed out."
        ) from None
    except OSError:
        raise SubscriptionParseError(
            "SUBSCRIPTION_FETCH", "The subscription could not be reached."
        ) from None
    if len(raw) > _MAX_BYTES:
        raise SubscriptionParseError(
            "SUBSCRIPTION_TOO_LARGE", "The subscription response was too large."
        )
    try:
        return raw.decode("utf-8-sig")
    except UnicodeDecodeError:
        raise SubscriptionParseError(
            "SUBSCRIPTION_PARSE", "The subscription response was not UTF-8 text."
        ) from None


class SourceService:
    def __init__(self, ws: Workspace, fetch: Callable[[str], str] | None = None) -> None:
        self._ws = ws
        self.hooks: dict[str, Any] = {"fetch": fetch}

    # -- reads ----------------------------------------------------------------

    def list_sources(self) -> dict[str, Any]:
        book = book_of(self._ws.state)
        return {
            "revision": book["revision"],
            "items": [self._view(item) for item in book["items"]],
        }

    def get_source(self, source_id: str) -> dict[str, Any]:
        return self._view(self._require(book_of(self._ws.state), source_id))

    # -- create / update / delete ---------------------------------------------

    def create_source(self, body) -> dict[str, Any]:
        kind = body.kind
        if kind == "subscription":
            if not body.url:
                raise ApiError(
                    422, ErrorCode.INVALID_INPUT,
                    "A subscription source requires a URL.",
                    [_diag("INVALID_INPUT", "url is required.", field="url")],
                )
            if body.nodes:
                raise ApiError(
                    422, ErrorCode.INVALID_INPUT,
                    "A subscription source takes a URL, not inline nodes.",
                    [_diag("INVALID_INPUT", "nodes is not allowed.", field="nodes")],
                )
        else:
            if body.url:
                raise ApiError(
                    422, ErrorCode.INVALID_INPUT,
                    "An inline source takes nodes, not a URL.",
                    [_diag("INVALID_INPUT", "url is not allowed.", field="url")],
                )
            if not body.nodes:
                raise ApiError(
                    422, ErrorCode.INVALID_INPUT,
                    "An inline source requires at least one node.",
                    [_diag("INVALID_INPUT", "nodes is required.", field="nodes")],
                )

        with self._ws.transaction() as state:
            book = book_of(state)
            source_id = self._allocate_id(book)
            record: dict[str, Any] = {
                "id": source_id,
                "name": body.name,
                "kind": kind,
                "enabled": True,
                "revision": 1,
                "created_at": _now(),
                "updated_at": _now(),
                # Empty = no region restriction. Both kinds accept it: a
                # subscription's filter runs kernel-side, an inline source's
                # nodes are filtered during generation.
                "regions": [],
            }
            if kind == "subscription":
                record.update(
                    {
                        "url_sealed": self._ws.secrets.seal(body.url),
                        "masked_url": mask_subscription_url(body.url),
                        "excluded": [],
                        "preview": {
                            "fetched_at": None,
                            "error": None,
                            "nodes": [],
                        },
                        "last_good_snapshot": None,
                    }
                )
            else:
                record["nodes"] = self._resolve_nodes(body.nodes)
            book["items"].append(record)
            book["revision"] += 1
            return self._view(record)

    def update_source(self, source_id: str, body) -> dict[str, Any]:
        with self._ws.transaction() as state:
            book = book_of(state)
            item = self._require(book, source_id)
            self._require_revision(item, body.expected_revision)
            if (
                body.name is None
                and body.enabled is None
                and body.excluded is None
                and body.regions is None
            ):
                raise ApiError(
                    422, ErrorCode.INVALID_INPUT,
                    "At least one changed field is required.", []
                )
            if body.excluded is not None and item["kind"] != "subscription":
                raise ApiError(
                    422, ErrorCode.INVALID_INPUT,
                    "Only subscription sources support node exclusion.",
                    [_diag("INVALID_INPUT", "excluded is not allowed.",
                           field="excluded")],
                )
            if body.name is not None:
                item["name"] = body.name
            if body.enabled is not None:
                item["enabled"] = body.enabled
            if body.excluded is not None:
                item["excluded"] = list(dict.fromkeys(body.excluded))
            if body.regions is not None:
                try:
                    item["regions"] = normalize_regions(body.regions)
                except ValueError as exc:
                    raise ApiError(
                        422,
                        ErrorCode.INVALID_INPUT,
                        "A region code is not recognized.",
                        [
                            _diag(
                                "REGION_UNKNOWN",
                                f"Unknown region code: {exc}.",
                                field="regions",
                            )
                        ],
                    ) from None
            item["revision"] += 1
            item["updated_at"] = _now()
            book["revision"] += 1
            return self._view(item)

    def delete_source(self, source_id: str, expected_revision: int) -> None:
        with self._ws.transaction() as state:
            book = book_of(state)
            item = self._require(book, source_id)
            self._require_revision(item, expected_revision)
            self._require_unreferenced(state, source_id)
            book["items"].remove(item)
            book["revision"] += 1

    @staticmethod
    def _require_unreferenced(state: dict[str, Any], source_id: str) -> None:
        """Block deletion while a saved configuration still names this source.

        A configuration stores source ids, not copies, so removing a
        referenced source leaves a config that can never generate again. The
        guard runs inside the transaction: the reference scan and the removal
        see the same snapshot.
        """
        edges = referrers(state, ObjectRef(KIND_SOURCE, source_id))
        if not edges:
            return
        configs = sorted({edge.source.id for edge in edges})
        raise ApiError(
            409,
            ErrorCode.SOURCE_IN_USE,
            "A source referenced by a saved configuration cannot be deleted.",
            [
                _diag(
                    ErrorCode.SOURCE_IN_USE,
                    f"Referenced by configuration {config_id}.",
                    field="id",
                )
                for config_id in configs
            ],
        )

    # -- refresh ---------------------------------------------------------------

    def refresh_source(self, source_id: str) -> dict[str, Any]:
        # Read the URL outside the write lock: the network call must not block
        # every other mutation.
        item = self._require(book_of(self._ws.state), source_id)
        if item["kind"] != "subscription":
            raise ApiError(
                422, ErrorCode.INVALID_INPUT,
                "Only a subscription source can be refreshed.",
                [_diag("INVALID_INPUT", "kind must be subscription.", field="kind")],
            )
        error: dict[str, str] | None = None
        nodes: list[dict[str, Any]] | None = None
        text: str | None = None
        last_good_snapshot: dict[str, str] | None = None
        try:
            url = self._ws.secrets.open(item["url_sealed"])
            text = self._fetch(url)
            nodes = parse_subscription(text)
            # Structurally valid subscriptions remain usable even when an
            # individual node cannot be exported; generation reports it per node.
            parse_subscription_node_links(text)
            last_good_snapshot = {
                "fetched_at": _now(),
                "content_sealed": self._ws.secrets.seal(text),
            }
        except SubscriptionParseError as exc:
            error = redacted_subscription_error(exc)
        except Exception:  # noqa: BLE001 - never surface a fetch exception
            error = redacted_subscription_error(RuntimeError())

        with self._ws.transaction() as state:
            book = book_of(state)
            current = self._require(book, source_id)
            preview = current.setdefault(
                "preview", {"fetched_at": None, "error": None, "nodes": []}
            )
            preview["error"] = error
            if error is None and nodes is not None and last_good_snapshot is not None:
                preview["fetched_at"] = last_good_snapshot["fetched_at"]
                preview["nodes"] = nodes
                current["last_good_snapshot"] = last_good_snapshot
            current["revision"] += 1
            current["updated_at"] = _now()
            book["revision"] += 1
            return self._view(current)

    def fetch_text(self, url: str) -> str:
        """Fetch subscription text through this service's configured seam."""
        return self._fetch(url)

    def _fetch(self, url: str) -> str:
        hook = self.hooks.get("fetch")
        return (hook or fetch_subscription)(url)

    # -- validation / views ----------------------------------------------------

    def _resolve_nodes(self, inputs: list[NodeInput]) -> list[dict[str, Any]]:
        diagnostics: list[dict[str, Any]] = []
        resolved: list[dict[str, Any]] = []
        seen: set[str] = set()
        for index, item in enumerate(inputs):
            try:
                parsed = parse_vless_uri(item.uri)
            except NodeParseError as exc:
                diagnostics.append(
                    _diag(exc.code, exc.message,
                          field=f"nodes.{index}.{exc.field or 'uri'}", line=index + 1)
                )
                continue
            node_id = node_id_for(parsed.identity)
            if node_id in seen:
                diagnostics.append(
                    _diag("NODE_DUPLICATED", "Duplicate node in the submitted collection; "
                          "the first occurrence is kept.", node_id=node_id,
                          line=index + 1, severity="warning")
                )
                continue
            seen.add(node_id)
            resolved.append({
                "node_id": node_id,
                "alias": item.alias or parsed.fragment or f"node-{node_id[1:9]}",
                "masked_endpoint": masked_endpoint(parsed.host, parsed.port),
                "network": parsed.network,
                "security": parsed.security,
                "flow": parsed.flow,
                "enc_uri": self._ws.secrets.seal(parsed.raw_uri),
            })
        errors = [item for item in diagnostics if item["severity"] == "error"]
        if errors:
            code = (ErrorCode.UNSUPPORTED_NODE
                    if all(item["code"] == "UNSUPPORTED_NODE" for item in errors)
                    else ErrorCode.INVALID_INPUT)
            raise ApiError(422, code, "Node collection is invalid.", errors)
        if not resolved:
            raise ApiError(422, ErrorCode.INVALID_INPUT, "A source requires at least one node.",
                           [_diag("INVALID_INPUT", "nodes must not be empty.", field="nodes")])
        taken: set[str] = set()
        for node in resolved:
            base = (node["alias"] or "node")[:110]
            alias, suffix = base, 2
            while alias in taken:
                alias = f"{base}-{suffix}"
                suffix += 1
            node["alias"] = alias
            taken.add(alias)
        return resolved

    @staticmethod
    def _require(book: dict[str, Any], source_id: str) -> dict[str, Any]:
        for item in book["items"]:
            if item["id"] == source_id:
                return item
        raise _not_found()

    @staticmethod
    def _require_revision(item: dict[str, Any], expected: int) -> None:
        if item["revision"] != expected:
            raise _revision_conflict()

    @staticmethod
    def _allocate_id(book: dict[str, Any]) -> str:
        existing = {item["id"] for item in book["items"]}
        for _ in range(64):
            candidate = "s" + secrets.token_hex(8)
            if candidate not in existing:
                return candidate
        raise ApiError(500, ErrorCode.INTERNAL_ERROR,
                       "Could not allocate a source id.", [])

    def _view(self, item: dict[str, Any]) -> dict[str, Any]:
        subscription = item["kind"] == "subscription"
        preview = item.get("preview") if subscription else None
        nodes = item.get("nodes", []) if not subscription else []
        return {
            "id": item["id"],
            "name": item["name"],
            "kind": item["kind"],
            "enabled": item["enabled"],
            "revision": item["revision"],
            "created_at": item["created_at"],
            "updated_at": item["updated_at"],
            "node_count": (
                len(preview.get("nodes", [])) if subscription else len(nodes)
            ),
            "masked_url": item.get("masked_url") if subscription else None,
            "excluded": list(item.get("excluded", [])) if subscription else [],
            "regions": list(item.get("regions", [])),
            "preview": preview if subscription else None,
            "nodes": [self._summary(node) for node in nodes],
        }

    @staticmethod
    def _summary(node: dict[str, Any]) -> dict[str, Any]:
        return {
            "node_id": node["node_id"],
            "alias": node["alias"],
            "protocol": "vless",
            "masked_endpoint": node["masked_endpoint"],
            "flow": node.get("flow", "xtls-rprx-vision"),
            "network": node.get("network", "tcp"),
            "security": node.get("security", "reality"),
            "warnings": [],
        }

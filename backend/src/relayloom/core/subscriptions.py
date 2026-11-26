"""Subscription response parsing for the source domain (issue #31).

A subscription URL may answer in any of the shapes the ecosystem actually
serves:

1. ``{"proxies": [...]}`` JSON;
2. ``proxies:`` YAML;
3. a complete Clash/mihomo configuration (any document with a ``proxies``
   list);
4. a Base64-encoded list of share URIs;
5. a plain-text list of share URIs.

``parse_subscription`` returns only redacted preview metadata: names (needed
for exclusion and provider namespaces), protocol labels and masked endpoints.
The VLESS-only conversion returns parsed credentials to the generation worker,
which keeps them in memory only and persists raw subscription text only sealed.

Parsing is deliberately tolerant on *shape* and strict on *secrets*: unknown
proxy types remain valid provider content, and a syntactically valid empty
``proxies`` list is a usable empty subscription snapshot.
"""

from __future__ import annotations

import base64
import binascii
import json
from typing import Any
from urllib.parse import quote, unquote, urlencode, urlsplit

import yaml

from .nodes import NodeParseError, ParsedNode, masked_endpoint, parse_vless_uri
from .node_links import (
    NodeLinkCandidate,
    NodeLinkFailureCode,
    mapping_to_share_uri,
    parse_share_uri,
    vmess_profile_name,
)


class SubscriptionParseError(Exception):
    """Redaction-safe failure: code + message only, never the payload."""

    def __init__(self, code: str, message: str) -> None:
        super().__init__(message)
        self.code = code
        self.message = message


def parse_subscription(text: str) -> list[dict[str, Any]]:
    """Return preview nodes ``[{name, type, masked_endpoint}]``.

    Raises ``SubscriptionParseError`` when the payload matches none of the
    five accepted shapes.
    """
    if not text or not text.strip():
        raise SubscriptionParseError(
            "SUBSCRIPTION_EMPTY", "The subscription response was empty."
        )

    document = _try_mapping(text)
    if document is not None:
        return _nodes_from_mapping(document)

    uris = _try_uri_list(text)
    if uris is not None:
        return _nodes_from_uris(uris)

    decoded = _try_base64(text)
    if decoded is not None:
        uris = _try_uri_list(decoded)
        if uris is not None:
            return _nodes_from_uris(uris)
        nested = _try_mapping(decoded)
        if nested is not None:
            return _nodes_from_mapping(nested)

    raise SubscriptionParseError(
        "SUBSCRIPTION_PARSE",
        "The subscription response is not a supported proxy list.",
    )


def _try_mapping(text: str) -> dict[str, Any] | None:
    stripped = text.lstrip()
    # JSON is a subset of YAML, but try it first so a malformed YAML document
    # that happens to be JSON never falls through to the URI branches.
    if stripped.startswith("{"):
        try:
            value = json.loads(text)
        except (ValueError, TypeError):
            value = None
        if isinstance(value, dict):
            return value
    try:
        value = yaml.safe_load(text)
    except yaml.YAMLError:
        return None
    return value if isinstance(value, dict) else None


def _nodes_from_mapping(document: dict[str, Any]) -> list[dict[str, Any]]:
    proxies = document.get("proxies")
    if proxies is None and isinstance(document.get("data"), dict):
        proxies = document["data"].get("proxies")
    if not isinstance(proxies, list):
        raise SubscriptionParseError(
            "SUBSCRIPTION_PARSE", "The subscription document has no proxies list."
        )
    nodes: list[dict[str, Any]] = []
    for index, proxy in enumerate(proxies, 1):
        if not isinstance(proxy, dict):
            continue
        name = proxy.get("name")
        if not isinstance(name, str) or not name.strip():
            name = f"node-{index}"
        protocol = proxy.get("type")
        server = proxy.get("server")
        port = proxy.get("port")
        endpoint = (
            masked_endpoint(str(server), int(port))
            if isinstance(server, str) and isinstance(port, int)
            else "***:***"
        )
        nodes.append(
            {
                "name": _clip(name),
                "type": _label(protocol),
                "masked_endpoint": endpoint,
            }
        )
    return nodes


def parse_subscription_vless_nodes(text: str) -> list[tuple[str, ParsedNode]]:
    """Return the currently supported VLESS nodes from a subscription.

    The common parser owns format validation, including accepting a valid empty
    ``proxies: []`` document. Other proxy protocols remain valid subscription
    content but are omitted from this VLESS-only export.
    """
    parse_subscription(text)

    document = _try_mapping(text)
    if document is not None:
        return _vless_nodes_from_mapping(document)

    uris = _try_uri_list(text)
    if uris is None:
        decoded = _try_base64(text)
        if decoded is None:
            return []
        document = _try_mapping(decoded)
        if document is not None:
            return _vless_nodes_from_mapping(document)
        uris = _try_uri_list(decoded)
    if uris is None:
        return []

    nodes: list[tuple[str, ParsedNode]] = []
    for index, uri in enumerate(uris, 1):
        if uri.split("://", 1)[0].lower() != "vless":
            continue
        try:
            parsed = parse_vless_uri(uri)
        except NodeParseError as exc:
            raise SubscriptionParseError(exc.code, exc.message) from None
        nodes.append((parsed.fragment or f"node-{index}", parsed))
    return nodes


def _node_link_failure_code(code: str) -> NodeLinkFailureCode:
    """Keep only the two safe per-node codes accepted by generation output."""
    if code == "UNSUPPORTED_NODE":
        return "UNSUPPORTED_NODE"
    return "INVALID_INPUT"


def parse_subscription_node_links(text: str) -> list[NodeLinkCandidate]:
    """Return every node-link candidate with a safe per-node failure reason."""
    parse_subscription(text)

    document = _try_mapping(text)
    if document is not None:
        proxies = document.get("proxies")
        if proxies is None and isinstance(document.get("data"), dict):
            proxies = document["data"].get("proxies")
        if not isinstance(proxies, list):
            raise SubscriptionParseError(
                "SUBSCRIPTION_PARSE", "The subscription document has no proxies list."
            )
        candidates: list[NodeLinkCandidate] = []
        for index, proxy in enumerate(proxies, 1):
            name = (
                proxy.get("name", "")
                if isinstance(proxy, dict) and isinstance(proxy.get("name"), str)
                else ""
            )
            name = name.strip() or f"node-{index}"
            if not isinstance(proxy, dict):
                candidates.append(
                    NodeLinkCandidate(
                        name,
                        None,
                        "Proxy entry is malformed.",
                        "INVALID_INPUT",
                    )
                )
                continue
            try:
                uri = mapping_to_share_uri(proxy)
                parsed = parse_share_uri(uri)
                candidates.append(NodeLinkCandidate(name, parsed))
            except NodeParseError as exc:
                candidates.append(
                    NodeLinkCandidate(
                        name,
                        None,
                        exc.message,
                        _node_link_failure_code(exc.code),
                    )
                )
            except SubscriptionParseError as exc:
                candidates.append(
                    NodeLinkCandidate(
                        name,
                        None,
                        exc.message,
                        _node_link_failure_code(exc.code),
                    )
                )
            except Exception:  # noqa: BLE001 - subscription fields are untrusted
                candidates.append(
                    NodeLinkCandidate(
                        name,
                        None,
                        "Proxy settings cannot be represented by a node link.",
                        "INVALID_INPUT",
                    )
                )
        return candidates

    uris = _try_uri_list(text)
    if uris is None:
        decoded = _try_base64(text)
        if decoded is None:
            return []
        document = _try_mapping(decoded)
        if document is not None:
            return parse_subscription_node_links(decoded)
        uris = _try_uri_list(decoded)
    if uris is None:
        return []

    candidates = []
    for index, uri in enumerate(uris, 1):
        name = _share_uri_name(uri, index)
        try:
            parsed = parse_share_uri(uri)
            if uri.lower().startswith("vless://"):
                name = parsed.fragment or name
            candidates.append(NodeLinkCandidate(name, parsed))
        except NodeParseError as exc:
            candidates.append(
                NodeLinkCandidate(
                    name,
                    None,
                    exc.message,
                    _node_link_failure_code(exc.code),
                )
            )
        except Exception:  # noqa: BLE001 - share links are untrusted
            candidates.append(
                NodeLinkCandidate(
                    name,
                    None,
                    "Node link is malformed.",
                    "INVALID_INPUT",
                )
            )
    return candidates


def _share_uri_name(uri: str, index: int) -> str:
    try:
        parts = urlsplit(uri)
        if parts.fragment:
            return unquote(parts.fragment) or f"node-{index}"
        vmess_name = vmess_profile_name(uri)
        if vmess_name:
            return vmess_name
    except ValueError:
        pass
    return f"node-{index}"


def _vless_nodes_from_mapping(document: dict[str, Any]) -> list[tuple[str, ParsedNode]]:
    proxies = document.get("proxies")
    if proxies is None and isinstance(document.get("data"), dict):
        proxies = document["data"].get("proxies")
    if not isinstance(proxies, list):
        # parse_subscription has already rejected this case. Keep the guard so
        # direct future callers cannot silently turn malformed input into empty.
        raise SubscriptionParseError(
            "SUBSCRIPTION_PARSE", "The subscription document has no proxies list."
        )

    nodes: list[tuple[str, ParsedNode]] = []
    for index, proxy in enumerate(proxies, 1):
        if not isinstance(proxy, dict) or _label(proxy.get("type")) != "vless":
            continue
        uri = _vless_uri_from_mapping(proxy)
        try:
            parsed = parse_vless_uri(uri)
        except NodeParseError as exc:
            raise SubscriptionParseError(exc.code, exc.message) from None
        raw_name = proxy.get("name")
        name = raw_name.strip() if isinstance(raw_name, str) else ""
        nodes.append((name or parsed.fragment or f"node-{index}", parsed))
    return nodes


def _vless_uri_from_mapping(proxy: dict[str, Any]) -> str:
    """Convert a Mihomo VLESS proxy mapping to the share-link vocabulary."""
    server = proxy.get("server")
    port = proxy.get("port")
    identity = proxy.get("uuid") or proxy.get("id")
    if (
        not isinstance(server, str)
        or not server
        or not isinstance(port, int)
        or isinstance(port, bool)
        or not isinstance(identity, str)
    ):
        raise SubscriptionParseError(
            "SUBSCRIPTION_PARSE", "A VLESS proxy entry is incomplete."
        )

    tls = proxy.get("tls")
    tls_options = tls if isinstance(tls, dict) else {}
    reality = proxy.get("reality-opts")
    reality_options = reality if isinstance(reality, dict) else {}
    if "reality-opts" in proxy:
        security = "reality"
    elif tls is True or (isinstance(tls, dict) and tls.get("enabled", True) is True):
        security = "tls"
    else:
        raise SubscriptionParseError(
            "SUBSCRIPTION_PARSE", "A VLESS proxy entry has unsupported security."
        )

    sni = (
        proxy.get("servername")
        or proxy.get("sni")
        or tls_options.get("server-name")
        or tls_options.get("server_name")
    )
    if not isinstance(sni, str) or not sni:
        raise SubscriptionParseError(
            "SUBSCRIPTION_PARSE", "A VLESS proxy entry has no server name."
        )

    network = proxy.get("network") or "tcp"
    if not isinstance(network, str):
        raise SubscriptionParseError(
            "SUBSCRIPTION_PARSE", "A VLESS proxy entry has an unsupported transport."
        )
    params: dict[str, str] = {"security": security, "type": network, "sni": sni}
    flow = proxy.get("flow")
    if isinstance(flow, str) and flow:
        params["flow"] = flow

    fingerprint = proxy.get("client-fingerprint") or proxy.get("fp")
    if isinstance(fingerprint, str) and fingerprint:
        params["fp"] = fingerprint
    alpn = proxy.get("alpn") or tls_options.get("alpn")
    if isinstance(alpn, list) and all(isinstance(item, str) for item in alpn):
        if alpn:
            params["alpn"] = ",".join(alpn)
    elif isinstance(alpn, str) and alpn:
        params["alpn"] = alpn
    if proxy.get("skip-cert-verify") is True or tls_options.get("insecure") is True:
        params["allowInsecure"] = "true"

    if security == "reality":
        for key, source_key in (
            ("pbk", "public-key"),
            ("sid", "short-id"),
            ("spx", "spider-x"),
            ("support-x25519mlkem768", "support-x25519mlkem768"),
        ):
            value = reality_options.get(source_key)
            if isinstance(value, bool):
                value = str(value).lower()
            if isinstance(value, str) and (value or key == "sid"):
                params[key] = value

    if network == "ws":
        options = proxy.get("ws-opts")
        options = options if isinstance(options, dict) else {}
        path = options.get("path")
        headers = options.get("headers")
        headers = headers if isinstance(headers, dict) else {}
        host_header = headers.get("Host") or headers.get("host")
        if isinstance(path, str) and path:
            params["path"] = path
        if isinstance(host_header, str) and host_header:
            params["host"] = host_header
    elif network == "grpc":
        options = proxy.get("grpc-opts")
        options = options if isinstance(options, dict) else {}
        service_name = (
            options.get("grpc-service-name")
            or options.get("service-name")
            or options.get("serviceName")
        )
        if isinstance(service_name, str) and service_name:
            params["serviceName"] = service_name

    authority = f"[{server}]" if ":" in server and not server.startswith("[") else server
    fragment = proxy.get("name")
    suffix = f"#{quote(fragment, safe='')}" if isinstance(fragment, str) and fragment else ""
    return f"vless://{identity}@{authority}:{port}?{urlencode(params)}{suffix}"


def _try_uri_list(text: str) -> list[str] | None:
    lines = [line.strip() for line in text.splitlines() if line.strip()]
    if not lines:
        return None
    if not all("://" in line for line in lines):
        return None
    return lines


def _nodes_from_uris(uris: list[str]) -> list[dict[str, Any]]:
    nodes: list[dict[str, Any]] = []
    for index, uri in enumerate(uris, 1):
        nodes.append(_preview_from_uri(uri, index))
    if not nodes:
        raise SubscriptionParseError(
            "SUBSCRIPTION_EMPTY", "The subscription contained no usable nodes."
        )
    return nodes


def _preview_from_uri(uri: str, index: int) -> dict[str, Any]:
    scheme = uri.split("://", 1)[0].lower()
    if scheme == "vless":
        try:
            parsed = parse_vless_uri(uri)
        except NodeParseError:
            # A URI-list container stays usable when one VLESS entry cannot be
            # represented. The node-link parser records its safe per-node error.
            pass
        else:
            return {
                "name": _clip(parsed.fragment or f"node-{index}"),
                "type": "vless",
                "masked_endpoint": masked_endpoint(parsed.host, parsed.port),
            }
    # Other protocols and unrepresentable VLESS entries share only safe
    # display metadata here; compatibility is checked per node at export time.
    split = None
    try:
        split = urlsplit(uri)
        host = split.hostname or ""
        port = split.port
    except ValueError:
        host, port = "", None
    name = (
        unquote(split.fragment)
        if split is not None and split.fragment
        else f"node-{index}"
    )
    return {
        "name": _clip(name),
        "type": _label(scheme),
        "masked_endpoint": (
            masked_endpoint(host, port) if host and port else "***:***"
        ),
    }


def _try_base64(text: str) -> str | None:
    compact = "".join(text.split())
    if not compact:
        return None
    padded = compact + "=" * (-len(compact) % 4)
    for decoder in (base64.b64decode, base64.urlsafe_b64decode):
        try:
            raw = decoder(padded)
            decoded = raw.decode("utf-8")
        except (binascii.Error, ValueError, UnicodeDecodeError):
            continue
        if "://" in decoded:
            return decoded
    return None


def _label(value: Any) -> str:
    if not isinstance(value, str) or not value.strip():
        return "unknown"
    # SafeId vocabulary for the preview ``type`` field.
    cleaned = "".join(ch for ch in value.strip().lower() if ch.isalnum() or ch in "-_")
    return cleaned[:24] or "unknown"


def _clip(name: str) -> str:
    # Preview names must stay byte-identical to what the provider will expose,
    # otherwise an exclusion filter would miss. 512 leaves ample headroom.
    return name if len(name) <= 512 else name[:512]

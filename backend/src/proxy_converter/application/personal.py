"""Personal exception service: persistence, CRUD, ordering and conflicts.

Storage shape (``state["personal_rules"]``)::

    {
      "revision": 1,
      "items": [
        {"id": "p…", "type": "domain_suffix", "value": …,
         "target": "DIRECT", "note": "", "enabled": true,
         "source": "builtin"|"user", "revision": 1,
         "created_at": …, "updated_at": …}
      ]
    }

Every mutation bumps both the item revision and the book revision, exactly like
``SourceService``.  The table is read/written by the panel directly and is
composed into generation snapshots (``core.personal.compose_personal``), so it
is never part of the policy draft.
"""

from __future__ import annotations

import secrets
from typing import Any

from ..core.personal import (
    DEFAULT_PERSONAL_RULES,
    PERSONAL_RULE_TYPES,
    conflicts_for,
    has_blocking_conflict,
    target_fallbacks_for,
)
from ..shared.errors import ApiError, ErrorCode
from ..storage.workspace import Workspace
from .common import diag as _diag, not_found as _not_found, now as _now
from .common import revision_conflict

def _revision_conflict() -> ApiError:
    return revision_conflict("expected_revision does not match the current revision.")


def _empty_book() -> dict[str, Any]:
    return {"revision": 1, "items": []}


def book_of(state: dict[str, Any]) -> dict[str, Any]:
    """Return the personal rule book for a schema-2 workspace."""
    book = state.get("personal_rules")
    if not isinstance(book, dict):
        book = _empty_book()
        state["personal_rules"] = book
    return book


def _view(item: dict[str, Any]) -> dict[str, Any]:
    return {
        "id": item["id"],
        "type": item["type"],
        "value": item["value"],
        "target": item["target"],
        "note": item.get("note", ""),
        "enabled": bool(item.get("enabled", True)),
        "source": item.get("source", "user"),
        "revision": item["revision"],
        "created_at": item["created_at"],
        "updated_at": item["updated_at"],
    }


def _document_of(state: dict[str, Any]) -> dict[str, Any]:
    policy = state.get("policy") or {}
    document = policy.get("document") if isinstance(policy, dict) else None
    return document if isinstance(document, dict) else {}


def _invalid(message: str, field: str | None = None) -> ApiError:
    return ApiError(
        422,
        ErrorCode.INVALID_INPUT,
        message,
        [_diag("INVALID_INPUT", message, field=field)],
    )


def _validate_fields(
    rule_type: str, value: str, target: str, note: str
) -> None:
    if rule_type not in PERSONAL_RULE_TYPES:
        raise _invalid("Unsupported personal rule type.", "type")
    if not value or not value.strip():
        raise _invalid("Personal rule value must not be empty.", "value")
    if any(character.isspace() for character in value):
        raise _invalid("Personal rule value must not contain whitespace.", "value")
    if not target or not target.strip():
        raise _invalid("Personal rule target must not be empty.", "target")
    if any(character.isspace() for character in target):
        raise _invalid("Personal rule target must not contain whitespace.", "target")
    if len(note) > 256:
        raise _invalid("Personal rule note is too long.", "note")


class PersonalRuleService:
    def __init__(self, workspace: Workspace) -> None:
        self._ws = workspace
        if "personal_rules" not in workspace.state:
            self._import_defaults()

    def _import_defaults(self) -> None:
        with self._ws.transaction() as state:
            if isinstance(state.get("personal_rules"), dict):
                return
            now = _now()
            items: list[dict[str, Any]] = []
            taken: set[str] = set()
            for spec in DEFAULT_PERSONAL_RULES:
                item_id = self._allocate_id(taken)
                taken.add(item_id)
                items.append(
                    {
                        "id": item_id,
                        "type": spec["type"],
                        "value": spec["value"],
                        "target": spec["target"],
                        "note": spec.get("note", ""),
                        "enabled": bool(spec.get("enabled", True)),
                        "source": spec.get("source", "builtin"),
                        "revision": 1,
                        "created_at": now,
                        "updated_at": now,
                    }
                )
            state["personal_rules"] = {
                "revision": 1,
                "items": items,
            }

    @staticmethod
    def _allocate_id(taken: set[str]) -> str:
        for _ in range(64):
            candidate = "p" + secrets.token_hex(8)
            if candidate not in taken:
                return candidate
        raise ApiError(
            500,
            ErrorCode.INTERNAL_ERROR,
            "A personal rule id could not be allocated.",
        )

    # -- reads -------------------------------------------------------------

    def list_rules(self) -> dict[str, Any]:
        state = self._ws.state
        book = book_of(state)
        items = [_view(item) for item in book["items"]]
        document = _document_of(state)
        return {
            "revision": book["revision"],
            "items": items,
            "conflicts": conflicts_for(document, book["items"])
            + target_fallbacks_for(document, book["items"]),
        }

    # -- writes ------------------------------------------------------------

    def create_rule(self, body) -> dict[str, Any]:
        _validate_fields(body.type, body.value, body.target, body.note or "")
        with self._ws.transaction() as state:
            book = book_of(state)
            now = _now()
            item = {
                "id": self._allocate_id({entry["id"] for entry in book["items"]}),
                "type": body.type,
                "value": body.value,
                "target": body.target,
                "note": body.note or "",
                "enabled": True if body.enabled is None else bool(body.enabled),
                "source": "user",
                "revision": 1,
                "created_at": now,
                "updated_at": now,
            }
            book["items"].append(item)
            self._reject_blocking_conflicts(state, book)
            book["revision"] += 1
            return _view(item)

    def update_rule(self, rule_id: str, body) -> dict[str, Any]:
        with self._ws.transaction() as state:
            book = book_of(state)
            item = self._require(book, rule_id)
            if item["revision"] != body.expected_revision:
                raise _revision_conflict()
            changes = body.model_dump(exclude_unset=True, exclude={"expected_revision"})
            if not changes:
                raise _invalid("At least one field must be provided.")
            candidate = {**item, **changes}
            _validate_fields(
                candidate["type"],
                candidate["value"],
                candidate["target"],
                candidate.get("note") or "",
            )
            replaced = dict(item)
            replaced.update(candidate)
            replaced["revision"] = item["revision"] + 1
            replaced["updated_at"] = _now()
            index = book["items"].index(item)
            book["items"][index] = replaced
            self._reject_blocking_conflicts(state, book)
            book["revision"] += 1
            return _view(replaced)

    def delete_rule(self, rule_id: str, expected_revision: int) -> None:
        with self._ws.transaction() as state:
            book = book_of(state)
            item = self._require(book, rule_id)
            if item["revision"] != expected_revision:
                raise _revision_conflict()
            book["items"].remove(item)
            book["revision"] += 1

    def reorder(self, body) -> dict[str, Any]:
        with self._ws.transaction() as state:
            book = book_of(state)
            if book["revision"] != body.expected_revision:
                raise _revision_conflict()
            current = [item["id"] for item in book["items"]]
            if sorted(body.ids) != sorted(current) or len(set(body.ids)) != len(
                body.ids
            ):
                raise _invalid(
                    "ids must be a full permutation of the current personal rules."
                )
            by_id = {item["id"]: item for item in book["items"]}
            book["items"] = [by_id[rule_id] for rule_id in body.ids]
            book["revision"] += 1
            return {
                "revision": book["revision"],
                "items": [_view(item) for item in book["items"]],
            }

    # -- helpers -----------------------------------------------------------

    @staticmethod
    def _require(book: dict[str, Any], rule_id: str) -> dict[str, Any]:
        for item in book["items"]:
            if item["id"] == rule_id:
                return item
        raise _not_found()

    @staticmethod
    def _reject_blocking_conflicts(state: dict[str, Any], book: dict[str, Any]) -> None:
        document = _document_of(state)
        diagnostics = conflicts_for(document, book["items"]) + target_fallbacks_for(
            document, book["items"]
        )
        if has_blocking_conflict(diagnostics):
            raise ApiError(
                422,
                ErrorCode.INVALID_INPUT,
                "The personal rule set has a blocking conflict and was not saved.",
                diagnostics,
            )

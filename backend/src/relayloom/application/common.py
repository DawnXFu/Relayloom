"""Helpers shared by the application services (L3).

One implementation for the pieces every service used to hand-roll with
subtly divergent semantics: UTC timestamps, the contract error factories,
diagnostic dicts, offset-cursor pagination, and the Idempotency-Key ledger
flow (same key + same request replays, same key + different request
conflicts).
"""

from __future__ import annotations

import hashlib
import json
from datetime import datetime, timezone
from typing import Any, Callable

from ..shared.errors import ApiError, ErrorCode


def now() -> str:
    return datetime.now(timezone.utc).isoformat()


def not_found() -> ApiError:
    return ApiError(404, ErrorCode.NOT_FOUND, "Resource not found.", [])


def revision_conflict(message: str) -> ApiError:
    return ApiError(409, ErrorCode.REVISION_CONFLICT, message, [])


def diag(
    code: str,
    message: str,
    *,
    target: str | None = None,
    node_id: str | None = None,
    field: str | None = None,
    line: int | None = None,
    severity: str = "error",
) -> dict[str, Any]:
    """One contract-shaped diagnostic (never carries raw input)."""
    d: dict[str, Any] = {"code": code, "message": message, "severity": severity}
    if target is not None:
        d["target"] = target
    if node_id is not None:
        d["node_id"] = node_id
    if field is not None:
        d["field"] = field
    if line is not None:
        d["line"] = line
    return d


def request_fingerprint(payload: Any) -> str:
    """Stable hash of a request document for the idempotency ledger."""
    return hashlib.sha256(
        json.dumps(payload, sort_keys=True).encode()
    ).hexdigest()


def ledger_lookup(
    ledger: dict[str, Any], key: str, request_hash: str
) -> dict[str, Any]:
    """Return the stored ledger entry or {} for a fresh key.

    A stored entry whose request_hash differs is a contract 409
    IDEMPOTENCY_CONFLICT; callers then either replay the recorded result or
    raise NOT_FOUND when the referenced record is gone.
    """
    entry = ledger.get(key)
    if entry is None:
        return {}
    if entry["request_hash"] != request_hash:
        raise ApiError(
            409,
            ErrorCode.IDEMPOTENCY_CONFLICT,
            "Idempotency-Key was already used with a different request.",
            [],
        )
    return entry


def cursor_page(
    items: list[Any],
    cursor: str | None,
    limit: int,
    view: Callable[[Any], Any] = lambda item: item,
) -> dict[str, Any]:
    """Offset-cursor pagination shared by list endpoints.

    ``cursor`` is an opaque offset token; an unparseable cursor is a
    contract 422, not a silent reset to page one.
    """
    offset = 0
    if cursor:
        try:
            offset = int(cursor)
        except ValueError:
            raise ApiError(
                422, ErrorCode.INVALID_INPUT, "Invalid cursor.", []
            ) from None
    page = items[offset : offset + limit]
    return {
        "items": [view(item) for item in page],
        "next_cursor": (
            str(offset + limit) if offset + limit < len(items) else None
        ),
    }

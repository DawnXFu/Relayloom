"""Redacted error surface.

Error codes are the stable contract vocabulary. Messages and diagnostics must
never contain credentials, raw node URIs, absolute paths or backend internals.
"""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any


class ErrorCode:
    """Contract error-code vocabulary (see contracts/openapi.yaml)."""

    SESSION_REQUIRED = "SESSION_REQUIRED"
    REQUEST_FORBIDDEN = "REQUEST_FORBIDDEN"
    NOT_FOUND = "NOT_FOUND"
    REVISION_CONFLICT = "REVISION_CONFLICT"
    GENERATOR_BUSY = "GENERATOR_BUSY"
    STALE_INPUT = "STALE_INPUT"
    COMMIT_IN_PROGRESS = "COMMIT_IN_PROGRESS"
    IDEMPOTENCY_CONFLICT = "IDEMPOTENCY_CONFLICT"
    INVALID_INPUT = "INVALID_INPUT"
    UNSUPPORTED_NODE = "UNSUPPORTED_NODE"
    POLICY_INVALID = "POLICY_INVALID"
    TARGET_UNSUPPORTED = "TARGET_UNSUPPORTED"
    CONFIG_IN_USE = "CONFIG_IN_USE"
    # A saved configuration still references this source (I01 deletion guard).
    # CONFIG_IN_USE keeps its meaning — the configuration itself is referenced
    # by a version — so the two directions stay distinguishable in the desktop
    # delete flows and in logs.
    SOURCE_IN_USE = "SOURCE_IN_USE"
    RETRY_CONFLICT = "RETRY_CONFLICT"
    VERSION_BUILDING = "VERSION_BUILDING"
    ARTIFACT_CORRUPT = "ARTIFACT_CORRUPT"
    LOCAL_IO_FAILED = "LOCAL_IO_FAILED"
    INTERNAL_ERROR = "INTERNAL_ERROR"
    # Contract vocabulary only: every business operation still declares a 501
    # NOT_IMPLEMENTED response, but all operations are implemented since #6.
    NOT_IMPLEMENTED = "NOT_IMPLEMENTED"
    # --- desktop experiment vocabulary (ticket #15, proposal-grade) -----
    # Not part of the reviewed business contract: these codes only ever
    # appear on the additive desktop surface or when the runtime token is
    # configured (default off). Kept distinct from SESSION_REQUIRED so a
    # cross-application adoption attempt is distinguishable from a missing
    # browser session in logs and in the launcher's failure state.
    RUNTIME_TOKEN_REQUIRED = "RUNTIME_TOKEN_REQUIRED"
    # The exit gate refused a new task because shutdown was already accepted.
    APP_CLOSING = "APP_CLOSING"
    # A shutdown was requested but this deployment has no shutdown hook, so
    # accepting it would flip the gate closed with nothing left to stop the
    # process. Returned instead of half-closing (proposal-grade, 503).
    SHUTDOWN_UNAVAILABLE = "SHUTDOWN_UNAVAILABLE"


@dataclass
class ApiError(Exception):
    """Exception mapped to the contract ErrorResponse envelope."""

    status: int
    code: str
    message: str
    details: list[dict[str, Any]] = field(default_factory=list)



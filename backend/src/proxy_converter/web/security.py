"""Local-access gate enforced by middleware before any body parsing.

Skeleton-stage behavior (see docs/design/startup-preflight.md for the startup gate):

- OPTIONS preflights are handled by CORSMiddleware and never reach the gate.
- /api/v1/health is public (but still host-checked by middleware) and
  carries no identity claim: identity proof is /desktop/v1/handshake.
- Every other /api/v1 path may carry an Origin header; a present header must
  exactly match the configured frontend origin, anything else is 403
  REQUEST_FORBIDDEN. A missing Origin is allowed: browsers omit it on
  same-origin GETs (the default same-origin proxy topology), while
  session+CSRF still gate anything state-changing or sensitive.
- /api/v1/session stops after the Origin check (it bootstraps sessions).
- All other business paths require a valid pc_session cookie;
  401 SESSION_REQUIRED otherwise.
- State-changing methods additionally require X-CSRF-Token matching the
  session token; 403 REQUEST_FORBIDDEN otherwise.
- Idempotency-Key stays a route-level dependency on POST /generations and
  POST /releases/{id}/restore; a missing or non-UUID key is 422 INVALID_INPUT.

Desktop experiment addition (ticket #15): when ``Settings.runtime_token``
is set, every /api/v1/* request except /api/v1/health and every
/desktop/v1/* request must additionally carry ``Authorization: Bearer
<token>``, otherwise 401 RUNTIME_TOKEN_REQUIRED. The token check runs
*before* the session/CSRF gate so a request with neither credential fails
on the credential that is always required, and it runs before the body is
read so an unauthenticated caller cannot spend the backend's body-size
budget.

``/desktop/v1/*`` is stricter than ``/api/v1/*`` in two ways:

- the token is mandatory *and* a missing configured token is refused
  rather than ignored. The reviewed deployment does not mount the prefix
  at all (404); the refusal only fires if a future caller mounts that
  surface without configuring a token, so it can never be re-opened by
  omission;
- Origin is required even though the launcher is not a browser: main
  sends ``Origin: <PC_ALLOWED_ORIGIN>`` (default ``app://desktop``) on
  every backend request, so an absent or foreign Origin is 403
  REQUEST_FORBIDDEN.
"""

from __future__ import annotations

import hmac
import uuid

from fastapi import Request

from ..shared.errors import ApiError, ErrorCode
from .session import SESSION_COOKIE, LocalSession, SessionStore
from .settings import Settings

_WRITE_METHODS = frozenset({"POST", "PUT", "PATCH", "DELETE"})

_DESKTOP_PREFIX = "/desktop/v1/"
_API_PREFIX = "/api/v1/"
_HEALTH_PATH = "/api/v1/health"


def _desktop_surface_mounted(request: Request) -> bool:
    """Whether this app instance actually serves the desktop prefix.

    ``routes.mount`` records the decision on ``app.state``; a deployment
    without a runtime token never mounts the surface, which is why a
    request to the prefix legitimately falls through to a 404 there.
    """
    return bool(getattr(request.app.state, "desktop_surface_mounted", False))


def require_runtime_token(request: Request, settings: Settings) -> None:
    """Desktop experiment gate: runtime bearer token, fail closed.

    Default deployment: no token is configured, so ``routes.mount`` serves no
    desktop surface and ``/api/v1/*`` behaves exactly as the reviewed gate
    expects.

    A *missing* configured token is never a no-op for the desktop prefix: if
    the surface is mounted without one, every request to it is 401
    RUNTIME_TOKEN_REQUIRED, so a future caller cannot re-open the exit gate by
    omitting the configuration.

    OPTIONS preflights are skipped (a browser cannot attach Authorization to a
    preflight). ``/api/v1/health`` stays public by design.
    """
    if request.method == "OPTIONS":
        return
    path = request.url.path
    desktop = path.startswith(_DESKTOP_PREFIX)
    if not desktop and (not path.startswith(_API_PREFIX) or path == _HEALTH_PATH):
        return

    token = settings.runtime_token
    if token is None:
        if desktop and _desktop_surface_mounted(request):
            raise ApiError(
                status=401,
                code=ErrorCode.RUNTIME_TOKEN_REQUIRED,
                message=(
                    "This surface requires a configured runtime token; none "
                    "is configured for this deployment."
                ),
            )
        return

    header = request.headers.get("authorization") or ""
    scheme, _, value = header.partition(" ")
    # Bytes comparison: hmac.compare_digest on ``str`` raises TypeError for a
    # non-ASCII value, which would surface as 500 instead of a clean 401. A
    # bare or empty value compares unequal and is rejected.
    if scheme.lower() != "bearer" or not hmac.compare_digest(
        value.strip().encode("utf-8"), token.encode("utf-8")
    ):
        raise ApiError(
            status=401,
            code=ErrorCode.RUNTIME_TOKEN_REQUIRED,
            message="A valid runtime bearer token is required.",
        )


def gate_request(
    request: Request, settings: Settings, store: SessionStore
) -> LocalSession | None:
    """Enforce the local-access gate. Returns the session when one applies.

    Raises ApiError on every rejection; the middleware converts it to the
    ErrorResponse envelope. Runs before routing and before body parsing, so
    session/CSRF failures always win over 422 validation errors.
    """
    if request.method == "OPTIONS":
        return None
    path = request.url.path
    desktop = path.startswith(_DESKTOP_PREFIX)
    if not desktop and (not path.startswith(_API_PREFIX) or path == _HEALTH_PATH):
        return None
    if desktop:
        if not _desktop_surface_mounted(request):
            # This deployment serves no desktop surface at all: fall
            # through to routing, which answers 404 for the prefix.
            return None
        # The desktop prefix is only ever called by the launcher's main
        # process, which always sends the configured origin: absent is
        # rejected here, unlike /api/v1 where a same-origin browser GET
        # legitimately omits it.
        if request.headers.get("origin") != settings.allowed_origin:
            raise ApiError(
                status=403,
                code=ErrorCode.REQUEST_FORBIDDEN,
                message=(
                    "The desktop surface requires the configured frontend "
                    "origin."
                ),
            )
        return None
    origin = request.headers.get("origin")
    if origin is not None and origin != settings.allowed_origin:
        raise ApiError(
            status=403,
            code=ErrorCode.REQUEST_FORBIDDEN,
            message="Request origin is not the allowed frontend origin.",
        )
    if path == "/api/v1/session":
        return None
    session = store.get(request.cookies.get(SESSION_COOKIE))
    if session is None:
        raise ApiError(
            status=401,
            code=ErrorCode.SESSION_REQUIRED,
            message="A valid local session is required.",
        )
    if request.method in _WRITE_METHODS:
        token = request.headers.get("x-csrf-token")
        if token is None or token != session.csrf_token:
            raise ApiError(
                status=403,
                code=ErrorCode.REQUEST_FORBIDDEN,
                message="A valid X-CSRF-Token header is required for state-changing requests.",
            )
    return session


def require_idempotency_key(request: Request) -> str:
    """Route dependency: parse the required Idempotency-Key header (UUID)."""
    raw = request.headers.get("idempotency-key")
    if raw is None:
        raise ApiError(
            status=422,
            code=ErrorCode.INVALID_INPUT,
            message="Idempotency-Key header is required for this operation.",
        )
    try:
        uuid.UUID(raw)
    except ValueError:
        raise ApiError(
            status=422,
            code=ErrorCode.INVALID_INPUT,
            message="Idempotency-Key header must be a UUID.",
        ) from None
    return raw

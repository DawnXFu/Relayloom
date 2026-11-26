"""FastAPI application factory.

The app mounts every path/operation declared in contracts/openapi.yaml.
The served OpenAPI document is the contract file itself, so the runtime
surface cannot drift from the reviewed contract.
"""

from __future__ import annotations

import hashlib
import uuid
from contextlib import asynccontextmanager
from pathlib import Path
from typing import Any

import yaml
from fastapi import FastAPI, Request
from fastapi.exceptions import RequestValidationError
from fastapi.middleware.cors import CORSMiddleware
from fastapi.responses import JSONResponse
from starlette.exceptions import HTTPException as StarletteHTTPException

from .. import __version__
from ..application.exit_gate import ExitGate
from ..shared.errors import ApiError, ErrorCode
from .schemas import ErrorResponse
from .security import gate_request, require_runtime_token
from .session import SESSION_COOKIE, SessionStore
from .settings import Settings

_DEFAULT_CONTRACT = (
    Path(__file__).resolve().parents[4] / "contracts" / "openapi.yaml"
)


def _load_contract(path: Path) -> dict[str, Any]:
    with open(path, encoding="utf-8") as f:
        return yaml.safe_load(f)


def error_body(
    request: Request, status: int, code: str, message: str, details: list | None = None
) -> JSONResponse:
    request_id = getattr(request.state, "request_id", None) or "unknown"
    body = ErrorResponse(
        error={"code": code, "message": message, "details": details or []},
        request_id=request_id,
    )
    return JSONResponse(
        status_code=status,
        content=body.model_dump(mode="json"),
        headers={"Cache-Control": "no-store"},
    )


def data_envelope(request: Request, data: Any) -> dict[str, Any]:
    """Success envelope {data, request_id}."""
    request_id = getattr(request.state, "request_id", None) or "unknown"
    if hasattr(data, "model_dump"):
        data = data.model_dump(mode="json")
    return {"data": data, "request_id": request_id}


async def _exceeds_body_limit(request: Request, limit: int) -> bool:
    """Measure the real body when Content-Length is missing or malformed.

    Streams chunks and stops at limit+1 bytes, so a chunked upload cannot
    bypass the size ceiling and a forged header cannot smuggle a larger body.
    Within the limit the buffered bytes are stored on ``request._body``, which
    starlette's BaseHTTPMiddleware replays to the downstream app — the endpoint
    still sees the full body.
    """
    buffered = bytearray()
    async for chunk in request.stream():
        buffered += chunk
        if len(buffered) > limit:
            return True
    request._body = bytes(buffered)
    return False


def create_app(settings: Settings | None = None) -> FastAPI:
    settings = settings or Settings.from_env()
    contract_path = Path(settings.contract_path or _DEFAULT_CONTRACT)
    contract = _load_contract(contract_path)
    # Digest of the reviewed contract file, so the launcher can prove that the
    # process it started serves the contract that shipped with it.
    contract_sha256 = hashlib.sha256(contract_path.read_bytes()).hexdigest()

    from ..application.configs import ConfigService
    from ..application.generation import GenerationService
    from ..application.personal import PersonalRuleService
    from ..application.policy import PolicyService
    from ..application.sources import SourceService
    from ..application.versions import VersionService
    from ..storage.workspace import Workspace
    from ..storage.workspace import preflight as preflight_workspace

    # The preflight gate runs before Workspace is constructed, so an unsafe
    # run directory is refused while state.json, the master key and the
    # published releases are all still untouched.
    preflight_workspace(Path(settings.resolved_run_dir))
    workspace = Workspace(Path(settings.resolved_run_dir))

    @asynccontextmanager
    async def _lifespan(app_: FastAPI):
        yield
        workspace.close()

    app = FastAPI(title="proxy-converter-stack backend", docs_url=None, redoc_url=None,
                  lifespan=_lifespan)
    app.state.settings = settings
    app.state.sessions = SessionStore()
    app.state.contract = contract
    app.state.contract_sha256 = contract_sha256
    app.state.version = __version__
    app.state.workspace = workspace
    # One exit gate shared by GenerationService.create and /desktop/v1/shutdown
    # (ticket #15): quit-vs-new-task admission is decided under a single lock.
    app.state.exit_gate = ExitGate()
    # Wired by the desktop launcher to stop the server once shutdown is
    # accepted; None (tests, plain http deployments) means "state only".
    app.state.request_shutdown = None
    app.state.policies = PolicyService(workspace)
    app.state.sources = SourceService(workspace)
    app.state.configs = ConfigService(workspace)
    # The personal exception table imports its builtin set on first start
    # (backing up state.json first); it is read/written by the panel directly.
    app.state.personal_rules = PersonalRuleService(workspace)
    app.state.generation = GenerationService(
        workspace,
        app.state.exit_gate,
        source_fetch=app.state.sources.fetch_text,
    )
    app.state.versions = VersionService(workspace)
    app.add_middleware(
        CORSMiddleware,
        allow_origins=[settings.allowed_origin],
        allow_credentials=True,
        allow_methods=["GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"],
        allow_headers=["Content-Type", "X-CSRF-Token", "Idempotency-Key"],
        expose_headers=["Content-Disposition"],
        max_age=600,
    )

    @app.middleware("http")
    async def request_guards(request: Request, call_next):  # noqa: ANN001
        """Host restriction, request id, body-size ceiling and the
        Origin/session/CSRF gate — all before routing and body parsing."""
        request.state.request_id = uuid.uuid4().hex
        host = request.headers.get("host", "")
        hostname = host.rsplit(":", 1)[0] if ":" in host else host
        if request.method != "OPTIONS" and hostname not in settings.allowed_hosts:
            return error_body(
                request,
                403,
                ErrorCode.REQUEST_FORBIDDEN,
                "Requests are only accepted from the loopback host.",
            )

        # Desktop experiment gate (default off): checked before any body is
        # measured, so an unauthenticated caller cannot spend the request
        # budget, and before the session gate so a request with neither
        # credential fails on the one that is always required.
        try:
            require_runtime_token(request, settings)
        except ApiError as exc:
            return error_body(request, exc.status, exc.code, exc.message, exc.details)

        content_length = request.headers.get("content-length")
        over_limit = False
        if content_length is not None:
            try:
                over_limit = int(content_length) > settings.max_request_bytes
            except ValueError:
                # A malformed Content-Length is untrustworthy: measure the
                # actual bytes below instead of silently trusting or dropping.
                over_limit = await _exceeds_body_limit(
                    request, settings.max_request_bytes
                )
        elif request.method in {"POST", "PUT", "PATCH", "DELETE"}:
            # No declared length (e.g. chunked transfer-encoding): measure the
            # actual streamed bytes so the cap cannot be bypassed.
            over_limit = await _exceeds_body_limit(
                request, settings.max_request_bytes
            )
        if over_limit:
            return error_body(
                request,
                422,
                ErrorCode.INVALID_INPUT,
                "Request body exceeds the configured size limit.",
            )
        try:
            request.state.session = gate_request(
                request, settings, app.state.sessions
            )
        except ApiError as exc:
            return error_body(request, exc.status, exc.code, exc.message, exc.details)
        response = await call_next(request)
        # API bodies may carry session tokens, drafts or generated
        # credentials: nothing under /api/v1 may be stored in a long-term
        # browser cache (architecture §9; downloads already pin no-store).
        if request.url.path.startswith(("/api/v1/", "/desktop/v1/")):
            response.headers.setdefault("Cache-Control", "no-store")
        return response

    @app.exception_handler(ApiError)
    async def api_error_handler(request: Request, exc: ApiError) -> JSONResponse:
        return error_body(request, exc.status, exc.code, exc.message, exc.details)

    @app.exception_handler(StarletteHTTPException)
    async def route_error_handler(request: Request, exc: StarletteHTTPException) -> JSONResponse:
        status = exc.status_code
        # A removed static action can otherwise partially match the dynamic
        # source-id route and be reported as 405 despite having no operation.
        if status == 405 and request.url.path == "/api/v1/sources/migrate":
            status = 404
        if status == 404:
            return error_body(request, 404, ErrorCode.NOT_FOUND, "Resource not found.")
        return error_body(request, status, "METHOD_NOT_ALLOWED", "Method not allowed.")

    @app.exception_handler(RequestValidationError)
    async def validation_error_handler(
        request: Request, exc: RequestValidationError
    ) -> JSONResponse:
        # Pydantic/FastAPI default errors may echo submitted input values;
        # re-emit only redacted fields per the contract.
        details = [
            {
                "code": ErrorCode.INVALID_INPUT,
                "message": str(err.get("msg", "invalid field"))[:256],
                "field": ".".join(str(p) for p in err.get("loc", ()) if p != "body")[:80]
                or "body",
                "severity": "error",
            }
            for err in exc.errors()
        ]
        return error_body(request, 422, ErrorCode.INVALID_INPUT, "Invalid input.", details)

    @app.exception_handler(Exception)
    async def unhandled_error_handler(request: Request, exc: Exception) -> JSONResponse:
        return error_body(
            request,
            500,
            ErrorCode.INTERNAL_ERROR,
            "An internal error occurred.",
        )

    # The served OpenAPI document is the reviewed contract verbatim.
    def _openapi() -> dict[str, Any]:
        return app.state.contract

    app.openapi = _openapi  # type: ignore[method-assign]

    from . import routes  # noqa: E402

    routes.mount(app)
    return app


__all__ = ["create_app", "SESSION_COOKIE", "data_envelope", "error_body"]

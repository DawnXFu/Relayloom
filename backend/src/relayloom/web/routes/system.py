"""System endpoints: health and session handshake."""

from __future__ import annotations

from fastapi import APIRouter, Request, Response

from ...shared.capabilities import capabilities_document
from ..app import data_envelope
from ..schemas import Health, Session
from ..session import SESSION_COOKIE

router = APIRouter()


@router.get("/health", operation_id="getHealth")
async def get_health(request: Request) -> dict:
    generation = getattr(request.app.state, "generation", None)
    body = Health(
        status="ready",
        version=request.app.state.version,
        active_generation=(
            generation.active_task_id() if generation is not None else None
        ),
    )
    return data_envelope(request, body)

@router.get("/session", operation_id="getSession")
async def get_session(request: Request, response: Response) -> dict:
    # The middleware gate already verified the exact allowed frontend Origin.
    store = request.app.state.sessions
    session = store.get_or_create(request.cookies.get(SESSION_COOKIE))
    response.set_cookie(
        SESSION_COOKIE,
        session.session_id,
        httponly=True,
        samesite="strict",
        secure=False,
        path="/api/v1",
    )
    body = Session(csrf_token=session.csrf_token, **capabilities_document())
    return data_envelope(request, body)

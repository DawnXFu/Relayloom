"""Desktop-only lifecycle surface (ticket #15 experiment, proposal-grade).

**Not** part of ``contracts/openapi.yaml``. These operations exist so the
Electron launcher can prove which process it owns and can coordinate a safe
quit; they live under a separate ``/desktop/v1`` prefix precisely so the
reviewed business contract cannot drift from the implementation. The interface
they implement is proposed to the #16 review gate and is not approved.

Every endpoint here requires the runtime bearer token (see
``web/security.require_runtime_token``) *and* the configured origin (see
``web/security.gate_request``) — there is no public endpoint on this prefix,
so a local process without the token cannot read the instance identity or
stop the service. The router itself is mounted only when a runtime token is
configured (``web/routes/__init__.mount``), so the reviewed default
deployment answers 404 on this prefix instead of serving an unauthenticated
exit gate.
"""

from __future__ import annotations

import os

from fastapi import APIRouter, Request

from ..app import data_envelope
from ...shared.errors import ApiError, ErrorCode

router = APIRouter()


@router.get("/handshake", operation_id="desktopHandshake")
async def handshake(request: Request) -> dict:
    """Identity of *this* process.

    The launcher compares ``instance_id`` against the value it generated and
    ``pid`` against the child it spawned; a mismatch means the port belongs to
    a foreign service and the launcher must refuse to adopt it.
    ``contract_sha256`` lets it verify the contract digest it shipped with.
    """
    app = request.app
    return data_envelope(
        request,
        {
            "instance_id": app.state.settings.instance_id,
            "pid": os.getpid(),
            "version": app.state.version,
            "contract_sha256": app.state.contract_sha256,
        },
    )


@router.get("/state", operation_id="desktopState")
async def state(request: Request) -> dict:
    """One consistent view of the exit gate: accepting tasks / active task."""
    return data_envelope(request, request.app.state.exit_gate.snapshot())


@router.post("/shutdown", operation_id="desktopShutdown", status_code=202)
async def shutdown(request: Request) -> dict:
    """Atomic idle check + close, then ask the host process to stop.

    - no shutdown hook installed (``app.state.request_shutdown`` is None, as in
      a plain HTTP deployment) → 503 ``SHUTDOWN_UNAVAILABLE``, and *nothing*
      changes: flipping the gate closed with no hook would brick admission for
      the lifetime of the process;
    - a task is queued/running → 409 ``GENERATOR_BUSY``, nothing changes, the
      window stays operable;
    - otherwise the gate flips closed (no new task can be admitted) and the
      hook — wired by the launcher to uvicorn's ``should_exit`` — is invoked.

    Repeating the call while already closing is idempotent (202).
    """
    hook = getattr(request.app.state, "request_shutdown", None)
    if hook is None:
        raise ApiError(
            status=503,
            code=ErrorCode.SHUTDOWN_UNAVAILABLE,
            message=(
                "This deployment has no shutdown hook; the process cannot "
                "stop itself."
            ),
        )
    gate = request.app.state.exit_gate
    accepted, active_task_id = gate.close_decision()
    if not accepted:
        raise ApiError(
            status=409,
            code=ErrorCode.GENERATOR_BUSY,
            message="A generation task is active; finish or cancel it first.",
            details=[
                {
                    "code": ErrorCode.GENERATOR_BUSY,
                    "message": "A generation task is active.",
                    "severity": "error",
                }
            ],
        )
    hook()
    return data_envelope(request, {"closing": True})


__all__ = ["router"]

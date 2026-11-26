"""Generation task endpoints (issue #6)."""

from __future__ import annotations

from typing import Annotated

from fastapi import APIRouter, Depends, Path, Request, Response

from ..app import data_envelope
from ..schemas import (
    CursorQuery,
    GenerationRequest,
    GenerationTask,
    LimitQuery,
    SafeId,
    TaskList,
)
from ..security import require_idempotency_key

router = APIRouter()

TaskId = Annotated[SafeId, Path()]


def _service(request: Request):
    return request.app.state.generation


@router.post("/generations", operation_id="createGeneration")
async def create_generation(
    request: Request,
    response: Response,
    body: GenerationRequest,
    idempotency_key: str = Depends(require_idempotency_key),
) -> dict:
    task, status = _service(request).create(body, idempotency_key)
    response.status_code = status
    return data_envelope(request, GenerationTask(**task))


@router.get("/generations", operation_id="listGenerations")
async def list_generations(
    request: Request,
    cursor: CursorQuery = None,
    limit: LimitQuery = 20,
) -> dict:
    body = _service(request).list_tasks(cursor, limit)
    return data_envelope(
        request,
        TaskList(
            items=[GenerationTask(**t) for t in body["items"]],
            next_cursor=body["next_cursor"],
        ),
    )


@router.get("/generations/{task_id}", operation_id="getGeneration")
async def get_generation(request: Request, task_id: TaskId) -> dict:
    return data_envelope(
        request, GenerationTask(**_service(request).get_task(task_id))
    )


@router.post(
    "/generations/{task_id}/cancel", operation_id="cancelGeneration", status_code=202
)
async def cancel_generation(request: Request, task_id: TaskId) -> dict:
    return data_envelope(
        request, GenerationTask(**_service(request).cancel(task_id))
    )

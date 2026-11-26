"""Source endpoints (issue #31) — subscriptions and inline node sources.

All handlers return contract DTOs; subscription URLs are only ever exposed in
masked form. Refresh never hard-fails on upstream errors: it returns 200 with
``preview.error`` and keeps the previous preview nodes.
"""

from __future__ import annotations

from typing import Annotated

from fastapi import APIRouter, Path, Query, Request, Response

from ..app import data_envelope
from ..schemas import (
    CreateSource,
    PatchSource,
    SafeId,
    Source,
    SourceList,
)

router = APIRouter()

SourceId = Annotated[SafeId, Path()]


def _service(request: Request):
    return request.app.state.sources


@router.get("/sources", operation_id="listSources")
async def list_sources(request: Request) -> dict:
    return data_envelope(request, SourceList(**_service(request).list_sources()))


@router.post("/sources", operation_id="createSource", status_code=201)
async def create_source(request: Request, body: CreateSource) -> dict:
    return data_envelope(request, Source(**_service(request).create_source(body)))


@router.get("/sources/{source_id}", operation_id="getSource")
async def get_source(request: Request, source_id: SourceId) -> dict:
    return data_envelope(request, Source(**_service(request).get_source(source_id)))


@router.patch("/sources/{source_id}", operation_id="updateSource")
async def update_source(
    request: Request, source_id: SourceId, body: PatchSource
) -> dict:
    return data_envelope(
        request, Source(**_service(request).update_source(source_id, body))
    )


@router.delete("/sources/{source_id}", operation_id="deleteSource", status_code=204)
async def delete_source(
    request: Request,
    source_id: SourceId,
    expected_revision: Annotated[int, Query(ge=1)],
) -> Response:
    _service(request).delete_source(source_id, expected_revision)
    return Response(status_code=204)


@router.post("/sources/{source_id}/refresh", operation_id="refreshSource")
async def refresh_source(request: Request, source_id: SourceId) -> dict:
    return data_envelope(
        request, Source(**_service(request).refresh_source(source_id))
    )

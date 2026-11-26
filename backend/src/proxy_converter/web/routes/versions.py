"""Version listing and controlled artifact downloads."""

from __future__ import annotations

from typing import Annotated

from fastapi import APIRouter, Depends, Path, Query, Request, Response
from fastapi.responses import Response as BinaryResponse

from ..app import data_envelope
from ..schemas import CursorQuery, LimitQuery, SafeId, Version, VersionList
from ..downloads import file_response

router = APIRouter()
VersionId = Annotated[SafeId, Path()]
ArtifactId = Annotated[SafeId, Path()]


def _service(request: Request):
    return request.app.state.versions


@router.get("/versions", operation_id="listVersions")
async def list_versions(
    request: Request,
    cursor: CursorQuery = None,
    limit: LimitQuery = 20,
    config_id: Annotated[SafeId | None, Query()] = None,
) -> dict:
    result = _service(request).list_versions(cursor, limit, config_id)
    return data_envelope(
        request,
        VersionList(
            items=[Version(**version) for version in result["items"]],
            next_cursor=result["next_cursor"],
        ),
    )


@router.get("/versions/{version_id}", operation_id="getVersion")
async def get_version(request: Request, version_id: VersionId) -> dict:
    return data_envelope(request, Version(**_service(request).get_version(version_id)))


@router.delete("/versions/{version_id}", operation_id="deleteVersion", status_code=204)
async def delete_version(request: Request, version_id: VersionId) -> Response:
    _service(request).delete_version(version_id)
    return Response(status_code=204)


@router.get(
    "/versions/{version_id}/artifacts/{artifact_id}",
    operation_id="downloadVersionArtifact",
)
async def download_version_artifact(
    request: Request, version_id: VersionId, artifact_id: ArtifactId
) -> BinaryResponse:
    payload = _service(request).artifact_payload(version_id, artifact_id)
    return file_response(
        payload["data"], payload["media_type"], payload["filename"],
        inline=payload["inline"],
    )


@router.get("/versions/{version_id}/bundle", operation_id="downloadVersionBundle")
async def download_version_bundle(
    request: Request, version_id: VersionId
) -> BinaryResponse:
    payload, filename = _service(request).bundle_payload(version_id)
    return file_response(payload, "application/zip", filename)

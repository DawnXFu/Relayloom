"""Policy endpoints — implemented (issue #5).

The single shared policy: read / validate / save with optimistic revision;
every save keeps the previous document in an immutable version history.
"""

from __future__ import annotations

from typing import Annotated

from fastapi import APIRouter, Path, Request, Response

from ..app import data_envelope
from ..schemas import (
    CurrentPolicy,
    PolicyDocument,
    PolicyVersion,
    PolicyVersionList,
    SavePolicy,
    ValidationReport,
)

router = APIRouter()


def _service(request: Request):
    return request.app.state.policies


@router.get("/policies/current", operation_id="getCurrentPolicy")
async def get_current_policy(request: Request) -> dict:
    return data_envelope(
        request, CurrentPolicy(**_service(request).get_current())
    )


@router.put("/policies/current", operation_id="savePolicy")
async def save_policy(request: Request, body: SavePolicy) -> dict:
    return data_envelope(
        request, CurrentPolicy(**_service(request).save(body))
    )


@router.post("/policies/validate", operation_id="validatePolicy")
async def validate_policy(request: Request, body: PolicyDocument) -> dict:
    return data_envelope(
        request, ValidationReport(**_service(request).validate(body))
    )


@router.get("/policies/versions", operation_id="listPolicyVersions")
async def list_policy_versions(request: Request) -> dict:
    return data_envelope(
        request, PolicyVersionList(**_service(request).list_versions())
    )


@router.get("/policies/versions/{revision}", operation_id="getPolicyVersion")
async def get_policy_version(
    request: Request, revision: Annotated[int, Path(ge=1)]
) -> dict:
    return data_envelope(
        request, PolicyVersion(**_service(request).get_version(revision))
    )


@router.delete(
    "/policies/versions/{revision}",
    operation_id="deletePolicyVersion",
    status_code=204,
)
async def delete_policy_version(
    request: Request, revision: Annotated[int, Path(ge=1)]
) -> Response:
    _service(request).delete_version(revision)
    return Response(status_code=204)

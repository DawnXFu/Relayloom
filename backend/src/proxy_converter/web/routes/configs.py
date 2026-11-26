"""Saved configuration endpoints (issue #40)."""

from __future__ import annotations

from typing import Annotated

from fastapi import APIRouter, Path, Request, Response

from ..app import data_envelope
from ..schemas import Config, ConfigList, ConfigSourceRef, CreateConfig, PatchConfig, SafeId

router = APIRouter()
ConfigId = Annotated[SafeId, Path()]


def _service(request: Request):
    return request.app.state.configs


@router.get("/configs", operation_id="listConfigs")
async def list_configs(request: Request) -> dict:
    return data_envelope(request, ConfigList(**_service(request).list_configs()))


@router.post("/configs", operation_id="createConfig", status_code=201)
async def create_config(request: Request, body: CreateConfig) -> dict:
    return data_envelope(request, Config(**_service(request).create_config(body)))


@router.get("/configs/{config_id}", operation_id="getConfig")
async def get_config(request: Request, config_id: ConfigId) -> dict:
    return data_envelope(request, Config(**_service(request).get_config(config_id)))


@router.patch("/configs/{config_id}", operation_id="updateConfig")
async def update_config(request: Request, config_id: ConfigId, body: PatchConfig) -> dict:
    return data_envelope(
        request, Config(**_service(request).update_config(config_id, body))
    )


@router.delete("/configs/{config_id}", operation_id="deleteConfig", status_code=204)
async def delete_config(request: Request, config_id: ConfigId) -> Response:
    _service(request).delete_config(config_id)
    return Response(status_code=204)

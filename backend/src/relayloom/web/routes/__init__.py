"""Route modules mounted on the FastAPI app."""

from __future__ import annotations

from fastapi import FastAPI

from . import (
    configs,
    desktop,
    generations,
    personal_rules,
    policies,
    sources,
    system,
    versions,
)


def mount(app: FastAPI) -> None:
    app.include_router(system.router, prefix="/api/v1")
    app.include_router(configs.router, prefix="/api/v1")
    app.include_router(sources.router, prefix="/api/v1")
    app.include_router(personal_rules.router, prefix="/api/v1")
    app.include_router(policies.router, prefix="/api/v1")
    app.include_router(generations.router, prefix="/api/v1")
    app.include_router(versions.router, prefix="/api/v1")
    # Desktop-only lifecycle surface (ticket #15 experiment; proposal-grade,
    # deliberately outside contracts/openapi.yaml). Mounted *only* when the
    # deployment configures a runtime token: the reviewed default deployment
    # must not serve the prefix at all (404), so an unauthenticated local
    # process cannot reach the exit gate by asking politely. The decision is
    # recorded on app.state so web.security refuses (401) rather than waving
    # through, should a future caller mount this surface without a token.
    mounted = bool(app.state.settings.runtime_token)
    app.state.desktop_surface_mounted = mounted
    if mounted:
        app.include_router(desktop.router, prefix="/desktop/v1")

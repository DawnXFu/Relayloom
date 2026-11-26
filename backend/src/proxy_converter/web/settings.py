"""Runtime settings, read from environment once at app creation.

Defaults match the architecture candidate ports; all values are configurable
on startup. Only loopback binding is supported.
"""

from __future__ import annotations

import os
from dataclasses import dataclass
from pathlib import Path


@dataclass(frozen=True)
class Settings:
    allowed_origin: str = "http://127.0.0.1:17681"
    allowed_hosts: tuple[str, ...] = ("127.0.0.1",)
    contract_path: str | None = None
    max_request_bytes: int = 4_194_304
    # Controlled datastore root. Default: backend/runtime under the repo —
    # resolved relative to this file so the backend can run from any cwd.
    run_dir: str | None = None
    # Desktop experiment additions (ticket #15). Both default to None, so an
    # existing deployment keeps the reviewed session/CSRF gate unchanged.
    # ``runtime_token`` is generated per launch by the owning desktop process
    # (PC_RUNTIME_TOKEN) and is required on every /api/v1/* request except
    # /api/v1/health and on every /desktop/v1/* request.
    runtime_token: str | None = None
    # Identity of the instance the launcher started (PC_INSTANCE_ID); echoed by
    # /desktop/v1/handshake so the launcher can verify it talks to the process
    # it owns instead of a foreign service on the port. Deliberately *not* on
    # /api/v1/health: that endpoint is part of the reviewed contract, which
    # declares no identity field.
    instance_id: str | None = None

    def __post_init__(self) -> None:
        # An empty or whitespace-only PC_RUNTIME_TOKEN is *unset*, not "a token
        # nobody can guess": treating "" as configured served the desktop
        # surface while accepting a bare `Authorization: Bearer` header with an
        # empty value. Normalized once here (strip, empty → None) so router
        # mounting, the middleware and the handshake all see the same value.
        if self.runtime_token is not None:
            object.__setattr__(self, "runtime_token", self.runtime_token.strip() or None)

    @property
    def resolved_run_dir(self) -> str:
        if self.run_dir:
            return self.run_dir
        return str(Path(__file__).resolve().parents[3] / "runtime")

    @staticmethod
    def from_env() -> "Settings":
        hosts = os.environ.get("PC_ALLOWED_HOSTS", "127.0.0.1")
        return Settings(
            allowed_origin=os.environ.get("PC_ALLOWED_ORIGIN", "http://127.0.0.1:17681"),
            allowed_hosts=tuple(h.strip() for h in hosts.split(",") if h.strip()),
            contract_path=os.environ.get("PC_CONTRACT_PATH"),
            max_request_bytes=int(os.environ.get("PC_MAX_REQUEST_BYTES", "4194304")),
            run_dir=os.environ.get("PC_RUN_DIR"),
            runtime_token=os.environ.get("PC_RUNTIME_TOKEN"),
            instance_id=os.environ.get("PC_INSTANCE_ID"),
        )

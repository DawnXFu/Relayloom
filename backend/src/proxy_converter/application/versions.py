"""Config-bound immutable versions and integrity-checked downloads."""

from __future__ import annotations

import hashlib
import io
import zipfile
from copy import deepcopy
from pathlib import Path

from ..shared.errors import ApiError, ErrorCode
from ..storage import releases as release_fs
from ..storage.workspace import Workspace
from .common import cursor_page, not_found as _not_found


class VersionService:
    def __init__(self, ws: Workspace) -> None:
        self._ws = ws

    def _version(self, state: dict, version_id: str) -> dict:
        version = state.get("versions", {}).get(version_id)
        if version is None:
            raise _not_found()
        return version

    @staticmethod
    def _view(version: dict) -> dict:
        result = deepcopy(version)
        for artifact in result.get("artifacts", []):
            artifact.pop("_path", None)
        return result

    def list_versions(
        self, cursor: str | None, limit: int, config_id: str | None = None
    ) -> dict:
        items = [
            version
            for version in self._ws.state.get("versions", {}).values()
            if config_id is None or version.get("config_id") == config_id
        ]
        items.sort(key=lambda version: version["created_at"], reverse=True)
        return cursor_page(items, cursor, limit, self._view)

    def get_version(self, version_id: str) -> dict:
        return self._view(self._version(self._ws.state, version_id))

    def delete_version(self, version_id: str) -> None:
        with self._ws.transaction() as state:
            version = self._version(state, version_id)
            task = state.get("tasks", {}).get(version.get("task_id"))
            if task and task.get("state") in ("queued", "running"):
                raise ApiError(
                    409,
                    ErrorCode.REVISION_CONFLICT,
                    "A version cannot be deleted while its task is active.",
                    [],
                )
            del state["versions"][version_id]
            if task and task.get("version_id") == version_id:
                task["version_id"] = None
                for run in task.get("targets", []):
                    run["artifact_ids"] = []
        release_fs.remove_release_dir(self._ws.run_dir, version_id)

    def _artifact(self, version: dict, artifact_id: str) -> dict:
        for artifact in version.get("artifacts", []):
            if artifact["id"] == artifact_id:
                return artifact
        raise _not_found()

    def _resolve(self, version_id: str, relative_path: str) -> Path:
        try:
            return release_fs.resolve_artifact(
                self._ws.run_dir, version_id, relative_path
            )
        except ValueError:
            raise ApiError(
                422,
                ErrorCode.ARTIFACT_CORRUPT,
                "The artifact index entry is invalid.",
                [],
            ) from None

    def _read_artifact(self, version_id: str, artifact: dict) -> bytes:
        path = self._resolve(version_id, artifact["_path"])
        try:
            data = path.read_bytes()
        except OSError:
            raise ApiError(
                422,
                ErrorCode.ARTIFACT_CORRUPT,
                "The artifact is missing on disk.",
                [],
            ) from None
        if hashlib.sha256(data).hexdigest() != artifact["sha256"]:
            raise ApiError(
                422,
                ErrorCode.ARTIFACT_CORRUPT,
                "The artifact failed its integrity check.",
                [],
            )
        return data

    def artifact_payload(self, version_id: str, artifact_id: str) -> dict:
        version = self._version(self._ws.state, version_id)
        artifact = self._artifact(version, artifact_id)
        return {
            "data": self._read_artifact(version_id, artifact),
            "media_type": artifact["media_type"],
            "filename": artifact["filename"],
            "inline": False,
        }

    def bundle_payload(self, version_id: str) -> tuple[bytes, str]:
        version = self._version(self._ws.state, version_id)
        if version.get("state") == "building":
            raise ApiError(
                409,
                ErrorCode.VERSION_BUILDING,
                "The version bundle is unavailable while generation is still running.",
                [],
            )
        if version.get("state") != "complete":
            raise ApiError(
                409,
                ErrorCode.REVISION_CONFLICT,
                "A bundle is available only for a complete version.",
                [],
            )
        buffer = io.BytesIO()
        with zipfile.ZipFile(buffer, "w", zipfile.ZIP_DEFLATED) as archive:
            for artifact in version.get("artifacts", []):
                archive.writestr(
                    release_fs.zip_info(artifact["_path"]),
                    self._read_artifact(version_id, artifact),
                )
        return buffer.getvalue(), f"version-{version_id}.zip"

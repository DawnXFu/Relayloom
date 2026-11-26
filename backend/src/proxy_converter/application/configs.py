"""Saved, ordered generation configurations (issue #40)."""

from __future__ import annotations

import secrets
from typing import Any

from ..core.regions import normalize_regions
from ..shared.errors import ApiError, ErrorCode
from ..storage.workspace import Workspace
from .common import diag, not_found, now, revision_conflict
from .sources import book_of


class ConfigService:
    """Persist configuration references and validate their pinned inputs."""

    def __init__(self, ws: Workspace) -> None:
        self._ws = ws

    def list_configs(self) -> dict[str, Any]:
        state = self._ws.state
        configs = state.get("configs", {})
        items = [self._view(item, state) for item in configs.values()]
        items.sort(key=lambda item: (item["updated_at"], item["id"]), reverse=True)
        return {"items": items}

    def get_config(self, config_id: str) -> dict[str, Any]:
        state = self._ws.state
        return self._view(self._require(state, config_id), state)

    def create_config(self, body) -> dict[str, Any]:
        with self._ws.transaction() as state:
            configs = state.setdefault("configs", {})
            config_id = self._allocate_id(configs)
            stamp = now()
            record = {
                "id": config_id,
                "name": body.name,
                "revision": 1,
                "policy_revision": body.policy_revision,
                "sources": self._validate_sources(
                    state, [item.model_dump(exclude_unset=True) for item in body.sources]
                ),
                "created_at": stamp,
                "updated_at": stamp,
            }
            self._validate_policy_revision(state, record["policy_revision"])
            configs[config_id] = record
            return self._view(record, state)

    def update_config(self, config_id: str, body) -> dict[str, Any]:
        with self._ws.transaction() as state:
            record = self._require(state, config_id)
            if record["revision"] != body.expected_revision:
                raise revision_conflict(
                    "expected_revision does not match the current configuration revision."
                )

            next_name = body.name if body.name is not None else record["name"]
            next_policy_revision = (
                body.policy_revision
                if body.policy_revision is not None
                else record["policy_revision"]
            )
            if body.sources is None:
                next_sources = [dict(item) for item in record["sources"]]
            else:
                next_sources = self._validate_sources(
                    state, [item.model_dump(exclude_unset=True) for item in body.sources]
                )
            self._validate_policy_revision(state, next_policy_revision)

            changed = (
                next_name != record["name"]
                or next_policy_revision != record["policy_revision"]
                or next_sources != record["sources"]
            )
            if changed:
                record["name"] = next_name
                record["policy_revision"] = next_policy_revision
                record["sources"] = next_sources
                record["revision"] += 1
                record["updated_at"] = now()
            return self._view(record, state)

    def delete_config(self, config_id: str) -> None:
        with self._ws.transaction() as state:
            record = self._require(state, config_id)
            versions = state.get("versions", {}).values()
            if any(version.get("config_id") == config_id for version in versions):
                raise ApiError(
                    409,
                    ErrorCode.CONFIG_IN_USE,
                    "A configuration with generated versions cannot be deleted.",
                    [],
                )
            state.setdefault("configs", {}).pop(record["id"])

    @staticmethod
    def _require(state: dict[str, Any], config_id: str) -> dict[str, Any]:
        record = state.get("configs", {}).get(config_id)
        if record is None:
            raise not_found()
        return record

    @staticmethod
    def _allocate_id(configs: dict[str, Any]) -> str:
        for _ in range(64):
            candidate = "c" + secrets.token_hex(8)
            if candidate not in configs:
                return candidate
        raise ApiError(500, ErrorCode.INTERNAL_ERROR, "Could not allocate a config id.", [])

    @staticmethod
    def _validate_policy_revision(state: dict[str, Any], revision: int) -> None:
        policy = state.get("policy") or {}
        if any(item.get("revision") == revision for item in policy.get("versions", [])):
            return
        raise ApiError(
            422,
            ErrorCode.INVALID_INPUT,
            "The selected policy revision does not exist.",
            [diag("INVALID_INPUT", "Unknown policy revision.", field="policy_revision")],
        )

    @staticmethod
    def _validate_sources(
        state: dict[str, Any], sources: list[dict[str, Any]]
    ) -> list[dict[str, Any]]:
        if len(sources) > 64:
            raise ApiError(
                422,
                ErrorCode.INVALID_INPUT,
                "A configuration may reference at most 64 sources.",
                [diag("INVALID_INPUT", "Too many sources.", field="sources")],
            )
        source_items = {item["id"]: item for item in book_of(state)["items"]}
        result: list[dict[str, Any]] = []
        seen: set[str] = set()
        errors: list[dict[str, Any]] = []
        for index, raw in enumerate(sources):
            source_id = raw["source_id"]
            prefix = f"sources[{index}]"
            if source_id in seen:
                errors.append(
                    diag("INVALID_INPUT", "Duplicate source reference.", field=f"{prefix}.source_id")
                )
                continue
            seen.add(source_id)
            if source_id not in source_items:
                errors.append(
                    diag("INVALID_INPUT", "Unknown source reference.", field=f"{prefix}.source_id")
                )
                continue
            ref: dict[str, Any] = {"source_id": source_id}
            if "regions" in raw:
                try:
                    ref["regions"] = normalize_regions(raw["regions"])
                except ValueError as exc:
                    errors.append(
                        diag(
                            "REGION_UNKNOWN",
                            f"Unknown region code: {exc}.",
                            field=f"{prefix}.regions",
                        )
                    )
                    continue
            if "excluded" in raw:
                ref["excluded"] = list(dict.fromkeys(raw["excluded"]))
            result.append(ref)
        if errors:
            raise ApiError(
                422,
                ErrorCode.INVALID_INPUT,
                "Configuration sources are invalid.",
                errors,
            )
        return result

    def _view(self, item: dict[str, Any], state: dict[str, Any]) -> dict[str, Any]:
        versions = [
            version
            for version in state.get("versions", {}).values()
            if version.get("config_id") == item["id"]
        ]
        versions.sort(key=lambda version: (version.get("created_at", ""), version["id"]))
        return {
            "id": item["id"],
            "name": item["name"],
            "revision": item["revision"],
            "policy_revision": item["policy_revision"],
            "sources": [dict(source) for source in item["sources"]],
            "created_at": item["created_at"],
            "updated_at": item["updated_at"],
            "version_count": len(versions),
            "last_version_id": versions[-1]["id"] if versions else None,
        }

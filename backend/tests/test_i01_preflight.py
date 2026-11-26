"""Startup preflight: refuse unsafe run directories without touching them.

Each test pins one column of the audit table in
docs/design/startup-preflight.md: a missing state file, a missing or
mismatched master key, a corrupt snapshot, a foreign schema, and the recovery
sweep.
"""
from __future__ import annotations

import json

import pytest

from proxy_converter.application.exit_gate import ExitGate
from proxy_converter.application.generation import GenerationService
from proxy_converter.storage.secrets_store import SecretBox
from proxy_converter.storage.workspace import (
    CorruptStateError,
    SecretKeyUnavailableError,
    StateMissingError,
    StateSchemaUnsupported,
    Workspace,
    preflight,
)

SEALED = "sealed_uri"


def _seal(run_dir, plaintext: str = "vless://secret@example.invalid:443") -> str:
    box = SecretBox(run_dir / "private" / "master.key")
    return box.seal(plaintext)


def _write_state(run_dir, token: str, **extra) -> None:
    state = {"schema": 2, "source_book": {"revision": 1, "items": [{SEALED: token}]}}
    state.update(extra)
    (run_dir / "state.json").write_text(json.dumps(state), encoding="utf-8")


def _release(run_dir) -> None:
    (run_dir / "releases" / "v1" / "mihomo" / "shared").mkdir(parents=True)
    (run_dir / "releases" / "v1" / "mihomo" / "shared" / "config.yaml").write_text("x", encoding="utf-8")


def test_fresh_directory_opens(tmp_path) -> None:
    ws = Workspace(tmp_path)
    try:
        assert ws.state["schema"] == 2
        assert ws.secrets is not None
    finally:
        ws.close()


def test_missing_state_with_releases_refuses_and_deletes_nothing(tmp_path) -> None:
    _release(tmp_path)
    with pytest.raises(StateMissingError):
        preflight(tmp_path)
    with pytest.raises(StateMissingError):
        Workspace(tmp_path)
    assert (tmp_path / "releases" / "v1" / "mihomo" / "shared" / "config.yaml").exists()
    assert not (tmp_path / "state.json").exists()
    assert not (tmp_path / "private" / "master.key").exists()


def test_missing_state_with_key_only_refuses(tmp_path) -> None:
    (tmp_path / "private").mkdir()
    (tmp_path / "private" / "master.key").write_text("00" * 32, encoding="ascii")
    with pytest.raises(StateMissingError):
        Workspace(tmp_path)


def test_corrupt_state_quarantines_and_keeps_releases(tmp_path) -> None:
    _release(tmp_path)
    (tmp_path / "state.json").write_text("{not json", encoding="utf-8")
    with pytest.raises(CorruptStateError):
        Workspace(tmp_path)
    assert list(tmp_path.glob("state.json.corrupt-*"))
    assert (tmp_path / "releases" / "v1").is_dir()


def test_sealed_state_without_key_refuses_and_creates_no_key(tmp_path) -> None:
    token = _seal(tmp_path)
    (tmp_path / "private" / "master.key").unlink()
    _write_state(tmp_path, token)
    with pytest.raises(SecretKeyUnavailableError):
        preflight(tmp_path)
    with pytest.raises(SecretKeyUnavailableError):
        Workspace(tmp_path)
    assert not (tmp_path / "private" / "master.key").exists()


def test_sealed_state_with_wrong_key_refuses(tmp_path) -> None:
    token = _seal(tmp_path)
    (tmp_path / "private" / "master.key").write_text("ab" * 32, encoding="ascii")
    _write_state(tmp_path, token)
    with pytest.raises(SecretKeyUnavailableError):
        Workspace(tmp_path)


def test_sealed_state_with_matching_key_opens(tmp_path) -> None:
    token = _seal(tmp_path)
    _write_state(tmp_path, token)
    ws = Workspace(tmp_path)
    try:
        assert ws.secrets.open(token).startswith("vless://")
    finally:
        ws.close()


def test_foreign_schema_is_refused_untouched(tmp_path) -> None:
    token = _seal(tmp_path)
    state = {"schema": 1, "source_book": {"revision": 1, "items": [{SEALED: token}]}}
    path = tmp_path / "state.json"
    path.write_text(json.dumps(state), encoding="utf-8")
    before = path.read_bytes()
    with pytest.raises(StateSchemaUnsupported):
        Workspace(tmp_path)
    assert path.read_bytes() == before
    assert not (tmp_path / "state.json.pre-versions-backup").exists()


def test_preflight_never_writes(tmp_path) -> None:
    _release(tmp_path)
    before = sorted(p.name for p in tmp_path.rglob("*"))
    with pytest.raises(StateMissingError):
        preflight(tmp_path)
    assert sorted(p.name for p in tmp_path.rglob("*")) == before


def test_sweep_is_skipped_when_index_is_empty(tmp_path) -> None:
    ws = Workspace(tmp_path)
    try:
        _release(tmp_path)
        GenerationService(ws, ExitGate(), source_fetch=lambda url: "")
        assert (tmp_path / "releases" / "v1" / "mihomo" / "shared" / "config.yaml").exists()
    finally:
        ws.close()


def test_sweep_still_runs_when_index_has_versions(tmp_path) -> None:
    ws = Workspace(tmp_path)
    try:
        with ws.transaction() as state:
            state["versions"]["vkeep"] = {"id": "vkeep", "artifacts": []}
        (tmp_path / "releases" / "vkeep").mkdir(parents=True)
        _release(tmp_path)
        GenerationService(ws, ExitGate(), source_fetch=lambda url: "")
        assert (tmp_path / "releases" / "vkeep").is_dir()
        assert not (tmp_path / "releases" / "v1").exists()
    finally:
        ws.close()

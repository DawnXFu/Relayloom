"""Immutable configuration-version filesystem layout under the run directory.

    runtime/
      staging/<task_id>/...        # unpublished output
      releases/<version_id>/<target_id>/...  # indexed, published output

Staging is integrity-checked before a same-volume rename. An unindexed
version directory left by a crash is swept after state recovery on startup.
The historical directory name ``releases`` is a storage path, not a public
release-management API.
"""

from __future__ import annotations

import hashlib
import shutil
import zipfile
from pathlib import Path
from typing import Iterable

STAGING_DIR = "staging"
RELEASES_DIR = "releases"


def zip_info(name: str) -> zipfile.ZipInfo:
    """Use a fixed timestamp so repeated version downloads match byte-for-byte."""
    info = zipfile.ZipInfo(name, date_time=(1980, 1, 1, 0, 0, 0))
    info.compress_type = zipfile.ZIP_DEFLATED
    info.external_attr = 0o644 << 16
    return info


def staging_dir(run_dir: Path, task_id: str) -> Path:
    return run_dir / STAGING_DIR / task_id


def release_dir(run_dir: Path, release_id: str) -> Path:
    return run_dir / RELEASES_DIR / release_id


def target_dir(run_dir: Path, version_id: str, target_id: str) -> Path:
    return release_dir(run_dir, version_id) / target_id


def write_staged(staging: Path, rel_path: str, content: bytes) -> dict:
    """Write one artifact into the staging tree; return integrity metadata."""
    target = _resolve_within(staging, rel_path)
    target.parent.mkdir(parents=True, exist_ok=True)
    target.write_bytes(content)
    return {
        "path": rel_path,
        "size_bytes": len(content),
        "sha256": hashlib.sha256(content).hexdigest(),
    }


def verify_staged(staging: Path, files: Iterable[dict]) -> bool:
    """Integrity check: every declared file exists on disk with its sha256."""
    for entry in files:
        path = _resolve_within(staging, entry["path"])
        if not path.is_file():
            return False
        if hashlib.sha256(path.read_bytes()).hexdigest() != entry["sha256"]:
            return False
    return True


def commit_staging(staging: Path, target: Path) -> None:
    """Publish a verified staging tree as an immutable release directory.

    Same-volume rename is atomic; the target is created fresh so a release id
    can never collide with existing bytes. An already-published release is
    immutable: committing onto an existing target raises FileExistsError
    instead of destroying it.
    """
    target.parent.mkdir(parents=True, exist_ok=True)
    if target.exists():
        raise FileExistsError(
            f"release directory already exists and is immutable: {target}"
        )
    staging.rename(target)


def resolve_artifact(run_dir: Path, release_id: str, rel_path: str) -> Path:
    """Map an indexed artifact to a real path inside its release directory.

    The relative path comes from our own index, but containment is still
    enforced — no caller-controlled path segment can escape the batch.
    """
    base = release_dir(run_dir, release_id)
    return _resolve_within(base, rel_path)


def _resolve_within(base: Path, rel_path: str) -> Path:
    candidate = (base / rel_path).resolve()
    base_resolved = base.resolve()
    if candidate != base_resolved and base_resolved not in candidate.parents:
        raise ValueError("artifact path escapes its release directory")
    return candidate


def has_release_dirs(run_dir: Path) -> bool:
    """True when at least one published version directory exists on disk."""
    try:
        return any(
            child.is_dir() for child in (run_dir / RELEASES_DIR).iterdir()
        )
    except OSError:
        return False


def sweep_unreferenced(run_dir: Path, referenced_release_ids: set[str]) -> None:
    """Remove orphaned staging and version directories after state recovery.

    Best-effort: filesystem cleanup must not prevent startup on OSError."""
    try:
        staging_root = run_dir / STAGING_DIR
        if staging_root.is_dir():
            shutil.rmtree(staging_root)
        releases_root = run_dir / RELEASES_DIR
        if releases_root.is_dir():
            for child in releases_root.iterdir():
                if child.name not in referenced_release_ids:
                    shutil.rmtree(child, ignore_errors=True)
    except OSError:
        pass


def remove_release_dir(run_dir: Path, release_id: str) -> None:
    shutil.rmtree(release_dir(run_dir, release_id), ignore_errors=True)


def remove_target_dir(run_dir: Path, version_id: str, target_id: str) -> None:
    shutil.rmtree(target_dir(run_dir, version_id, target_id), ignore_errors=True)


def remove_staging_dir(run_dir: Path, task_id: str) -> None:
    shutil.rmtree(staging_dir(run_dir, task_id), ignore_errors=True)

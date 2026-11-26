"""Controlled datastore for the backend run directory.

Design (architecture §9–§10):

- one ``state.json`` document, written atomically (temp file + ``os.replace``);
- an **instance lock** (``instance.lock``) held for the process lifetime via an
  OS-level lock, so a second backend (or CLI) on the same run dir fails fast
  with a clean ``InstanceLockError`` — no partial writes, no traceback;
- a **short write lock** (``threading.Lock``) serializing all mutations so a
  mutation + atomic write is one critical section; reads are served from the
  in-memory snapshot and never block on the write lock;
- secrets inside ``state.json`` are only stored sealed by ``SecretBox``.
"""

from __future__ import annotations

import json
import os
import sys
import tempfile
import threading
from contextlib import contextmanager
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Iterator

from .secrets_store import SecretBox

_STATE_NAME = "state.json"
_LOCK_NAME = "instance.lock"

_EMPTY_STATE: dict[str, Any] = {
    "schema": 2,
    # Seeded by PolicyService at startup when null; the default document
    # lives in core.policy (business data kept out of storage).
    "policy": None,
    # Generation domain (issue #6): redacted task records and the
    # idempotency ledger. Plaintext inputs never land here — task snapshots
    # with sealed URIs stay in process memory only.
    "tasks": {},
    "task_seq": 0,
    "idempotency": {"generations": {}},
    # Issue #40 configurations are ordered source references, while versions
    # are immutable output snapshots created by configuration-bound tasks.
    "configs": {},
    "versions": {},
    # Sources contain subscriptions or inline nodes; previews are redacted.
    "source_book": {"revision": 1, "items": []},
}


class CorruptStateError(RuntimeError):
    """Raised when ``state.json`` cannot be parsed as a state document.

    The corrupt file is quarantined (renamed aside) and startup refuses: a
    silent reset would read as "no published versions" and the recovery
    sweep would delete every version directory on disk.
    """


class WorkspaceOpenError(RuntimeError):
    """Startup refused because the run directory is not in a safe state."""


class StateSchemaUnsupported(WorkspaceOpenError):
    """state.json carries a schema this build does not read.

    This product has no workspace upgrade path, so a schema other than 2 means
    the directory belongs to another product (or a future build); startup
    refuses without touching the file.
    """


class InstanceLockError(RuntimeError):
    """Raised when another process already holds this run directory."""


class StateMissingError(WorkspaceOpenError):
    """state.json is absent but the run directory still holds user payload.

    Starting would rebuild an empty index, and the recovery sweep would then
    delete every published release, so startup refuses instead.
    """


class SecretKeyUnavailableError(WorkspaceOpenError):
    """Sealed secrets exist but the master key is missing or does not match.

    Minting a fresh key would silently make the old ciphertext undecryptable,
    so the key is never generated over an existing sealed state.
    """


class Workspace:
    """Owns the run directory: state snapshot, locks, secret box."""

    def __init__(self, run_dir: Path) -> None:
        self.run_dir = run_dir
        self.run_dir.mkdir(parents=True, exist_ok=True)
        self._lock_handle = self._acquire_instance_lock()
        self._write_lock = threading.Lock()
        self._state: dict[str, Any] | None = None
        try:
            # Refuse an unsafe run directory before anything can be written.
            preflight(self.run_dir)
            self._state = self._load_state()
            (self.run_dir / "private").mkdir(exist_ok=True)
            self.secrets = _open_secret_box(self.run_dir, self._state)
        except BaseException:
            self.close()
            raise

    # ---- instance lock -----------------------------------------------------

    def _acquire_instance_lock(self):
        path = self.run_dir / _LOCK_NAME
        handle = open(path, "a+b")
        try:
            if sys.platform == "win32":
                import msvcrt

                handle.seek(0)
                # LK_NBLCK: fail immediately instead of blocking.
                msvcrt.locking(handle.fileno(), msvcrt.LK_NBLCK, 1)
            else:
                import fcntl

                fcntl.flock(handle.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
        except OSError as exc:
            handle.close()
            raise InstanceLockError(
                "Another backend instance already uses this run directory."
            ) from exc
        try:
            handle.seek(0)
            handle.truncate()
            handle.write(f"pid={os.getpid()}".encode("ascii"))
            handle.flush()
        except OSError:
            pass
        return handle

    def close(self) -> None:
        handle = getattr(self, "_lock_handle", None)
        if handle is not None:
            try:
                if sys.platform == "win32":
                    import msvcrt

                    handle.seek(0)
                    msvcrt.locking(handle.fileno(), msvcrt.LK_UNLCK, 1)
                else:
                    import fcntl

                    fcntl.flock(handle.fileno(), fcntl.LOCK_UN)
            except OSError:
                pass
            handle.close()
            self._lock_handle = None

    # ---- state -------------------------------------------------------------

    @property
    def state(self) -> dict[str, Any]:
        """Current snapshot; reads never wait on the write lock."""
        if self._state is None:
            raise RuntimeError("Workspace state has not been loaded yet.")
        return self._state

    @contextmanager
    def transaction(self) -> Iterator[dict[str, Any]]:
        """Persist one draft atomically under the short write lock."""
        with self._write_lock:
            if self._state is None:
                raise RuntimeError("Workspace state has not been loaded yet.")
            draft = json.loads(json.dumps(self._state))
            yield draft
            self._persist(draft)
            self._state = draft

    def _load_state(self) -> dict[str, Any]:
        path = self.run_dir / _STATE_NAME
        if not path.exists():
            if _has_payload(self.run_dir):
                raise StateMissingError(
                    "state.json is missing but this workspace still holds a "
                    "master key or published releases; refusing to start with "
                    "an empty index, which would delete those releases."
                )
            return json.loads(json.dumps(_EMPTY_STATE))
        try:
            with open(path, encoding="utf-8") as f:
                data = json.load(f)
        except (OSError, json.JSONDecodeError) as exc:
            raise self._quarantine(path, exc)
        if not isinstance(data, dict):
            raise self._quarantine(
                path, ValueError("state.json is not a JSON object")
            )
        if data.get("schema") != 2:
            raise StateSchemaUnsupported(
                "state.json does not use schema 2; this build reads no other "
                "schema and does not modify the file."
            )
        base = json.loads(json.dumps(_EMPTY_STATE))
        base.update(data)
        return base

    def _quarantine(self, path: Path, cause: BaseException) -> CorruptStateError:
        """Rename the unreadable state file aside and build the fatal error."""
        stamp = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ")
        quarantined = path.with_name(f"{path.name}.corrupt-{stamp}")
        try:
            path.rename(quarantined)
            where = f"quarantined to {quarantined.name}"
        except OSError:
            where = "left in place (rename failed)"
        return CorruptStateError(
            f"{path.name} is corrupt or unreadable ({where}); refusing to "
            "start with a reset state, which would wipe published releases. "
            "Restore a backup: deleting state.json does not reset the "
            "workspace, because the master key and published releases stay on "
            "disk and startup will refuse until state.json is restored."
        )

    def _persist(self, state: dict[str, Any]) -> None:
        path = self.run_dir / _STATE_NAME
        fd, tmp = tempfile.mkstemp(dir=str(self.run_dir), suffix=".tmp")
        try:
            with os.fdopen(fd, "w", encoding="utf-8", newline="\n") as f:
                json.dump(state, f, ensure_ascii=False, indent=1)
                f.write("\n")
                f.flush()
                os.fsync(f.fileno())
            os.replace(tmp, path)
        except BaseException:
            try:
                os.unlink(tmp)
            except OSError:
                pass
            raise

# ---- startup preflight --------------------------------------------------
#
# The loader below refuses unsafe run directories instead of "repairing" them.
# Everything here is read-only: a failing check must leave state.json and the
# master key exactly where they are so a backup can still be restored.


def _sealed_token(value: Any) -> str | None:
    """Return the first sealed ``v1.`` token found anywhere in ``value``."""
    stack = [value]
    seen = 0
    while stack:
        current = stack.pop()
        seen += 1
        if seen > 20000:
            return None
        if isinstance(current, str):
            if current.startswith("v1."):
                return current
        elif isinstance(current, dict):
            stack.extend(current.values())
        elif isinstance(current, (list, tuple)):
            stack.extend(current)
    return None


def _release_dir_count(run_dir: Path) -> int:
    try:
        return sum(1 for child in (run_dir / "releases").iterdir() if child.is_dir())
    except OSError:
        return 0


def _has_payload(run_dir: Path) -> bool:
    """True when the run directory holds anything a reset would destroy."""
    if (run_dir / "private" / "master.key").exists():
        return True
    if _release_dir_count(run_dir):
        return True
    if any(run_dir.glob("state.json.pre-*")):
        return True
    return any(run_dir.glob(".state-pre-versions*"))


def preflight(run_dir: Path) -> None:
    """Refuse to open an unsafe run directory, without writing anything.

    Checks order: a missing state file over remaining payload, then the master
    key against the sealed secrets the state holds. Every check runs before
    anything can be written, so a refused startup leaves the directory intact.
    """
    state_path = run_dir / _STATE_NAME
    if not state_path.exists():
        if _has_payload(run_dir):
            raise StateMissingError(
                "state.json is missing but this workspace still holds a master "
                "key or published releases; refusing to start with an empty "
                "index, which would delete those releases."
            )
        return
    try:
        data = json.loads(state_path.read_text(encoding="utf-8"))
    except (OSError, UnicodeDecodeError, json.JSONDecodeError):
        # Unreadable JSON is the loader's own corruption path: it quarantines
        # the file and refuses startup, which keeps the bytes recoverable.
        return
    if not isinstance(data, dict):
        return
    if data.get("schema") != 2:
        # Another schema carries no sealed token this build understands; the
        # loader refuses it with StateSchemaUnsupported.
        return
    sealed = _sealed_token(data)
    if sealed is None:
        return
    key_path = run_dir / "private" / "master.key"
    if not key_path.exists():
        raise SecretKeyUnavailableError(
            "state.json holds sealed secrets but private/master.key is missing; "
            "a new key would make them permanently unreadable, so startup "
            "refuses. Restore the master key from a backup."
        )
    try:
        SecretBox(key_path, create=False).open(sealed)
    except Exception as exc:  # missing, malformed or non-matching key
        raise SecretKeyUnavailableError(
            "state.json holds sealed secrets that private/master.key cannot "
            "decrypt; refusing to start rather than overwrite them with a new "
            "key. Restore the matching master key from a backup."
        ) from exc


def _open_secret_box(run_dir: Path, state: dict[str, Any]) -> SecretBox:
    """Open the secret box, never minting a key over sealed state."""
    key_path = run_dir / "private" / "master.key"
    sealed = _sealed_token(state)
    if sealed is None:
        return SecretBox(key_path)
    if not key_path.exists():
        raise SecretKeyUnavailableError(
            "state.json holds sealed secrets but private/master.key is missing; "
            "refusing to generate a replacement key."
        )
    box = SecretBox(key_path, create=False)
    try:
        box.open(sealed)
    except Exception as exc:
        raise SecretKeyUnavailableError(
            "private/master.key cannot decrypt the sealed secrets in "
            "state.json; refusing to start."
        ) from exc
    return box

"""Launcher for the desktop app's backend process.

Runs the real FastAPI app on loopback with a port chosen by the OS, then
reports the bound address on stdout as exactly one JSON line::

    {"event": "listening", "port": 51923, "pid": 1234, "instance_id": "..."}

so the Electron main process never has to guess or reserve a port. The
runtime bearer token and the instance identity come from the environment the
launcher is spawned with (``PC_RUNTIME_TOKEN`` / ``PC_INSTANCE_ID``); nothing
here writes them anywhere but into the app settings. This file also defaults
``PC_ALLOWED_ORIGIN`` to ``app://desktop`` — the value the Electron main process
sends on every request — because the desktop surface refuses an absent or
foreign Origin.

Directory defaults (spec §6): the business datastore lives in
``%LOCALAPPDATA%/ProxyConverterStack/data`` — never in the program directory and
never in the retired web/CLI ``runtime`` location, which this file never reads,
imports, moves or deletes. ``PC_RUN_DIR`` still wins when it is set, because the
main process passes the resolved product path explicitly.

If the datastore cannot be opened (another instance already holds the instance
lock on that data directory) this prints one structured error line and exits 2,
so the main process can show 「另一个实例正在使用数据目录」 instead of a
traceback tail.

How the process is frozen and packaged (PyInstaller, portable ZIP) is ticket
#18/#19 work; the launcher protocol itself (shutdown via the backend exit gate,
one listening line, instance identity) is what the desktop contract frozen in
docs/current/implementation-baseline.md requires.

Experiment-only seam: ``PC_EXPERIMENT_HOLD_MS`` (default 4000) installs a
``gate_rendering`` hook so a synthetic generation parks at the rendering stage
long enough for the self-check to exercise query / cancel / quit-refusal. It is
a test hook, not a production behaviour.
"""

from __future__ import annotations

import json
import os
import socket
import sys
import threading
import time
from pathlib import Path

_HERE = Path(__file__).resolve()
APP_ROOT = Path(sys.executable).resolve().parents[1] if getattr(sys, "frozen", False) else _HERE.parents[1]  # <app> (the program directory)
REPO_ROOT = _HERE.parents[2]  # repository root (development checkout)
BACKEND_SRC = REPO_ROOT / "backend" / "src"
PACKAGED_CONTRACT = APP_ROOT / "contracts" / "openapi.yaml"
DEFAULT_CONTRACT = (
    PACKAGED_CONTRACT if PACKAGED_CONTRACT.exists() else REPO_ROOT / "contracts" / "openapi.yaml"
)


def _bootstrap_path() -> None:
    """Import the real backend package, never the legacy root shadow."""
    if getattr(sys, "frozen", False):
        return
    src = str(BACKEND_SRC)
    if src not in sys.path:
        sys.path.insert(0, src)


def _default_run_dir() -> Path:
    """The product data directory (spec §6), with no seam applied."""
    base = os.environ.get("LOCALAPPDATA") or str(Path.home() / "AppData" / "Local")
    return Path(base) / "ProxyConverterStack" / "data"


def _listening_line(port: int, instance_id: str | None) -> str:
    return json.dumps(
        {
            "event": "listening",
            "port": port,
            "pid": os.getpid(),
            "instance_id": instance_id,
        }
    )


def _error_line(code: str, message: str) -> str:
    return json.dumps({"event": "error", "code": code, "message": message})


class _PerTaskHold:
    """A ``gate_<stage>`` hook that parks *each* waiting task for ``hold_s``.

    ``GenerationService._enter`` polls ``gate.is_set()`` until it returns true
    (see ``application/generation.py``), so this only has to answer that
    question: the first poll of a waiter opens a hold window, and the window is
    re-armed once it has elapsed, so a second task gets its own full window
    instead of inheriting an expired one.
    """

    def __init__(self, hold_s: float) -> None:
        self._hold_s = hold_s
        self._lock = threading.Lock()
        self._deadline: float | None = None

    def is_set(self) -> bool:
        with self._lock:
            now = time.monotonic()
            if self._deadline is None:
                self._deadline = now + self._hold_s
                return False
            if now < self._deadline:
                return False
            self._deadline = None
            return True


def _probe_lock(directory: str) -> int:
    import msvcrt
    root = Path(directory)
    root.mkdir(parents=True, exist_ok=True)
    with (root / "instance.lock").open("a+b") as handle:
        try:
            handle.seek(0)
            msvcrt.locking(handle.fileno(), msvcrt.LK_NBLCK, 1)
        except OSError:
            print("INSTANCE_LOCK_HELD", flush=True)
        else:
            handle.seek(0)
            msvcrt.locking(handle.fileno(), msvcrt.LK_UNLCK, 1)
            print("LOCK_FREE", flush=True)
    return 0


def main() -> int:
    if len(sys.argv) == 3 and sys.argv[1] == "--probe-lock":
        return _probe_lock(sys.argv[2])
    # The parent keeps stdin's write end open for our entire lifetime. Windows
    # closes it even after TerminateProcess; EOF therefore proves our owning
    # Electron process is gone. Exit immediately: no worker may keep writing
    # after the owner dies. OS teardown releases the workspace lock, and the
    # existing recovery transaction handles interrupted/committed tasks.
    if os.environ.get("PC_PARENT_PIPE") == "1":
        # A raw fd read holds no BufferedReader lock during interpreter shutdown.
        # A daemon blocked in sys.stdin.buffer.read otherwise makes a normal
        # CPython shutdown fatal (_enter_buffered_busy).
        def watch_owner() -> None:
            while os.read(sys.stdin.fileno(), 1):
                pass
            os._exit(70)
        threading.Thread(target=watch_owner, daemon=True, name="desktop-owner").start()
    _bootstrap_path()

    import uvicorn

    from proxy_converter.storage.workspace import InstanceLockError
    from proxy_converter.web.app import create_app
    from proxy_converter.web.settings import Settings

    os.environ.setdefault("PC_CONTRACT_PATH", str(DEFAULT_CONTRACT))
    os.environ.setdefault("PC_RUN_DIR", str(_default_run_dir()))
    # The desktop surface requires the configured Origin on every request; the
    # launcher's main process sends exactly this value (PC_ALLOWED_ORIGIN), and
    # a direct launch of this file must agree with it instead of silently
    # falling back to the browser origin.
    os.environ.setdefault("PC_ALLOWED_ORIGIN", "app://desktop")
    settings = Settings.from_env()
    try:
        # Build the app first: the data directory is opened (and its instance
        # lock taken) here, so a locked directory fails with one structured line
        # instead of a server traceback after the window has already appeared.
        app = create_app(settings)
    except InstanceLockError:
        print(
            _error_line(
                "INSTANCE_LOCKED",
                "另一个实例正在使用数据目录：请先退出正在运行的 Proxy Converter。",
            ),
            flush=True,
        )
        return 2
    except Exception as exc:  # pragma: no cover - one line, never a traceback
        print(_error_line("BACKEND_START_FAILED", f"{type(exc).__name__}: {exc}"), flush=True)
        return 2

    hold_ms = int(os.environ.get("PC_EXPERIMENT_HOLD_MS", "4000"))
    if hold_ms > 0:
        # A *per-waiter* gate: the previous one-shot timer expired partway
        # through a longer self-check run, so the task the harness wanted to
        # query/cancel was already finished by the time it looked. Each task
        # that reaches this stage now starts its own hold window, which is what
        # "a task stays in rendering long enough to be observed" means.
        stage = os.environ.get("PC_EXPERIMENT_HOLD_STAGE", "rendering")
        if stage not in {"snapshot", "parsing", "compiling", "validating", "rendering", "staging", "committing"}:
            raise ValueError("Unknown hold stage")
        app.state.generation.hooks[f"gate_{stage}"] = _PerTaskHold(hold_ms / 1000.0)

    # Bind *and* listen first, report second: the port is known and kernel-
    # accepting before any request can be routed, and the parent learns it from
    # the same line that proves the bind succeeded. uvicorn then adopts this
    # socket; without the explicit listen() a client connecting between the
    # print and uvicorn's own listen() gets ECONNREFUSED.
    sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    sock.bind(("127.0.0.1", 0))
    sock.listen(128)
    port = sock.getsockname()[1]

    config = uvicorn.Config(
        app,
        log_level=os.environ.get("PC_EXPERIMENT_LOG_LEVEL", "warning"),
        access_log=False,
        lifespan="on",
    )
    server = uvicorn.Server(config)

    def request_stop() -> None:
        """Called by /desktop/v1/shutdown once the exit gate is closed."""
        server.should_exit = True

    app.state.request_shutdown = request_stop

    print(_listening_line(port, settings.instance_id), flush=True)
    try:
        server.run(sockets=[sock])
    finally:
        sock.close()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

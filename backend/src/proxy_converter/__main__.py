"""python -m proxy_converter — start the API server on the configured port."""

from __future__ import annotations

import os
import sys


def main() -> int:
    import uvicorn

    from .storage.workspace import InstanceLockError
    from .web.app import create_app

    try:
        # Build the app first: datastore init + instance lock failures exit
        # with one clean line instead of a server traceback.
        app = create_app()
    except InstanceLockError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2

    uvicorn.run(
        app,
        host=os.environ.get("PC_HOST", "127.0.0.1"),
        port=int(os.environ.get("PC_PORT", "17680")),
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

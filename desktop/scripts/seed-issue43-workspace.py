from __future__ import annotations

import sys
from pathlib import Path


repo_root = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(repo_root / "backend" / "src"))
sys.path.insert(0, str(repo_root / "backend" / "tests"))

from test_issue43_migration import seed_schema_one_workspace  # noqa: E402


if len(sys.argv) != 2:
    raise SystemExit("usage: seed-issue43-workspace.py <run-directory>")

state_bytes, _, _ = seed_schema_one_workspace(Path(sys.argv[1]))
print(f"Seeded schema-1 workspace with {len(state_bytes)} state bytes")

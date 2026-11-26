"""The committed kernel-handshake evidence must stay honest and self-consistent.

The handshake run itself needs a real mihomo binary, a loopback listener per
combination and ~90 seconds, so pytest does not drive it. What pytest *can* do
is refuse to let the committed report drift: every promised combination must
still be present with all of its checks green, the parsing-boundary rows must
still say what the kernel actually does, and the provenance header must still
point at the package that is sitting in ``dist/portable``.

Regenerate the report with::

    backend/.venv/Scripts/python.exe desktop/scripts/kernel-handshake/run.py
"""
from __future__ import annotations

import hashlib
import json
import shutil
import subprocess
from pathlib import Path

import pytest

REPO = Path(__file__).resolve().parents[2]
REPORT = REPO / "desktop" / "evidence" / "kernel-handshake-report.json"
LATEST = REPO / "dist" / "portable" / "latest.json"

PROMISED = ["reality-tcp", "reality-grpc", "tls-tcp", "tls-ws", "tls-grpc"]
BOUNDARY = {"invalid uuid", "unknown flow", "short unknown flow", "unknown network"}


@pytest.fixture(scope="module")
def report() -> dict:
    if not REPORT.is_file():
        pytest.skip(f"no kernel-handshake report at {REPORT}")
    return json.loads(REPORT.read_text(encoding="utf-8"))


def test_schema_and_promised_combos(report: dict) -> None:
    assert report["schema"] == "kernel-handshake/1"
    assert report["promised_combos"] == PROMISED
    assert set(report["combos"]) == set(PROMISED)


@pytest.mark.parametrize("combo", PROMISED)
def test_every_combo_handshook_with_all_checks_green(report: dict, combo: str) -> None:
    entry = report["combos"][combo]
    assert entry["errors"] == []
    assert entry["kernel_accepted"] is True
    # A delay probe is what separates "the config loaded" from "the kernel carried
    # a request"; a config-load-only result is never counted (see AC3).
    assert entry["delay"].get("delay"), "no request went through the kernel"
    assert entry["handshake"], "no controlled-server observations were recorded"
    failed = [name for name, ok, _detail in entry["checks"] if not ok]
    assert failed == [], f"{combo} has failing checks: {failed}"


@pytest.mark.parametrize("combo", PROMISED)
def test_wire_values_match_the_generated_link(report: dict, combo: str) -> None:
    """SNI / WS path+Host / gRPC service name must equal the artifact's own fields."""
    entry = report["combos"][combo]
    proxy = entry["proxy"]
    observed = entry["handshake"]

    if proxy.get("servername"):
        assert observed["sni"] == proxy["servername"]
    if proxy.get("ws-opts"):
        opts = proxy["ws-opts"]
        assert observed["ws_path"] == opts["path"]
        assert observed["ws_host"] == opts["headers"]["Host"]
    if proxy.get("grpc-opts"):
        service = proxy["grpc-opts"]["grpc-service-name"]
        assert observed["grpc_path"].startswith(f"/{service}/")
    assert observed["vless_uuid"].replace("-", "").lower() == proxy["uuid"].replace("-", "").lower()


def test_boundary_rows_cover_the_four_cases(report: dict) -> None:
    cases = {row["case"]: row for row in report["boundary"]}
    assert set(cases) == BOUNDARY
    for name, row in cases.items():
        assert row["kernel_reason"], f"{name} has no explanation of the kernel's code path"
        assert row["verdict"].startswith(("accepted", "rejected"))


def test_boundary_invalid_uuid_is_substituted_not_rejected(report: dict) -> None:
    row = {r["case"]: r for r in report["boundary"]}["invalid uuid"]
    assert row["kernel_accepted"] is True
    assert row["reached_controlled_server"] is True
    wire = row["wire"]
    assert wire["uuid_matches_link"] is False
    # The value on the wire is mihomo's UUIDv5(uuid.Nil, str) fallback, which makes
    # the substitution a reproducible code path rather than a random stand-in.
    assert wire["uuid_matches_kernel_fallback"] is True


def test_boundary_flow_and_network(report: dict) -> None:
    rows = {r["case"]: r for r in report["boundary"]}
    long_flow = rows["unknown flow"]
    assert long_flow["kernel_accepted"] is False
    assert any("unsupported xtls flow" in line for line in long_flow["log_excerpt"])

    short_flow = rows["short unknown flow"]
    assert short_flow["kernel_accepted"] is True
    assert short_flow["wire"]["uuid_matches_link"] is True

    network = rows["unknown network"]
    assert network["kernel_accepted"] is True
    assert network["wire"]["uuid_matches_link"] is True
    assert network["wire"]["command"] == 1, "unknown transport was not treated as plain TCP"


def test_provenance_is_pinned_to_the_package_on_disk(report: dict) -> None:
    assert report["zip_sha256_matches_latest"] is True
    chosen = REPO / "dist" / "portable" / report["zip"]
    if not chosen.is_file():
        pytest.skip(f"package not on disk: {chosen.name}")
    assert report["zip_sha256"] == hashlib.sha256(chosen.read_bytes()).hexdigest()


def test_build_source_commit_is_an_ancestor_or_head(report: dict) -> None:
    commit = report["build_source_commit"]
    assert len(commit) == 40 and all(c in "0123456789abcdef" for c in commit)
    if shutil.which("git") is None or not (REPO / ".git").exists():
        pytest.skip("no git available to check ancestry")
    if subprocess.run(["git", "cat-file", "-e", commit], cwd=REPO,
                      capture_output=True).returncode != 0:
        pytest.skip(f"report was imported from {commit[:7]}, a commit outside "
                    "this repository's history")
    result = subprocess.run(["git", "merge-base", "--is-ancestor", commit, "HEAD"],
                            cwd=REPO, capture_output=True, text=True)
    assert result.returncode == 0, (
        f"report was built from {commit[:7]}, which is not an ancestor of HEAD "
        f"({result.stderr.strip()}) -- regenerate it")

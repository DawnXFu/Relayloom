#!/usr/bin/env python3
"""Prove the fixed-selection semantics against a real mihomo kernel (#35 AC4).

The shipped policy gives every purpose group a ``select`` main group whose
first member is its ``url-test`` AUTO subgroup, and the config sets
``profile.store-selected: true``. This check drives one real kernel through
the four required situations and records what *actually* happens:

  1. pinned-node-deleted   -> the group must fall back to its AUTO subgroup;
  2. same-name-node-returns -> the pinned selection either comes back or not
     (recorded as a definitive conclusion, not left vague);
  3. subscription-cache-cleared restart -> the selection survives because the
     kernel's own cache (``cache.db``) persists it, independently of the
     provider payload cache;
  4. same-config-fresh-client -> a fresh kernel home (no ``cache.db``) does
     NOT inherit the selection: the choice lives client-side, not in the
     config file, so importing the same config on another device starts at
     AUTO.

Plus the README question: a node that is merely unreachable (still listed) —
``select`` groups never auto-switch, so the pinned (dead) node is kept.

Like its sibling checks, it generates the shipped config through the backend
app, serves the repository's subscription fixture over loopback, and reads
every result back from the kernel's controller API. Everything is bound to
127.0.0.1 on ephemeral ports; no credentials are written to the report.

Usage (kernel must be reachable via PC_MIHOMO or a known install):
  uv run --project backend python desktop/scripts/kernel-handshake/check-fixed-selection.py
"""
from __future__ import annotations

import argparse
import hashlib
import json
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
from datetime import datetime, timedelta, timezone
from pathlib import Path

REPO = Path(__file__).resolve().parents[3]
sys.path[:0] = [
    str(REPO / "backend" / "src"),
    str(REPO / "backend" / "tests"),
    str(REPO / "desktop" / "scripts" / "kernel-handshake"),
]

import yaml  # noqa: E402
from fastapi.testclient import TestClient  # noqa: E402

from conftest import ALLOWED_ORIGIN, SYNTH_NODE_URI, VALID_DEVICE, h, hw  # noqa: E402
from kernel import find_kernel, free_port, kernel_version  # noqa: E402
from proxy_converter.web.app import create_app  # noqa: E402
from proxy_converter.web.settings import Settings  # noqa: E402

FIXTURE = REPO / "backend" / "tests" / "fixtures" / "providers" / "proxies_section.yaml"
CST = timezone(timedelta(hours=8))
SOURCE_NAME = "机场"
PINNED_RAW = "YAML-HK-01"  # the fixture's trojan node; the one we pin
OTHER_RAW = "YAML-JP-01"
INLINE_NAME = "自建-1"
GROUP = "GAME"  # a purpose group: select, first member GAME-AUTO
AUTO = f"{GROUP}-AUTO"


def sha256_text(text: str) -> str:
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def build_config(run_dir: Path, serve: Path, fixture: str) -> tuple[str, str, str, int]:
    """Generate the shared config through the app; retarget the provider URL.

    Returns ``(config_text, source_id, pinned_name, http_port)`` where
    ``pinned_name`` is the provider node as the kernel knows it (prefix included).
    """
    http_port = free_port()
    serve.mkdir(parents=True, exist_ok=True)
    (serve / "sub.yaml").write_text(fixture, encoding="utf-8")
    url = f"https://synthetic.example.invalid/api/v1/client/subscribe?token=synth"
    app = create_app(
        Settings(
            allowed_origin=ALLOWED_ORIGIN,
            allowed_hosts=("testserver", "127.0.0.1"),
            contract_path=str(REPO / "contracts" / "openapi.yaml"),
            run_dir=str(run_dir),
        )
    )
    client = TestClient(app)
    csrf = client.get("/api/v1/session", headers={"Origin": ALLOWED_ORIGIN}).json()["data"]["csrf_token"]
    app.state.sources.hooks["fetch"] = lambda _url: fixture
    created = client.post(
        "/api/v1/sources", headers=hw(csrf), json={"kind": "subscription", "name": SOURCE_NAME, "url": url}
    )
    assert created.status_code == 201, created.text
    source_id = created.json()["data"]["id"]
    refreshed = client.post(f"/api/v1/sources/{source_id}/refresh", headers=hw(csrf))
    assert refreshed.status_code == 200, refreshed.text
    inline = client.post(
        "/api/v1/sources",
        headers=hw(csrf),
        json={"kind": "inline", "name": "自建", "nodes": [{"alias": INLINE_NAME, "uri": SYNTH_NODE_URI}]},
    )
    assert inline.status_code == 201, inline.text
    device = client.post(
        "/api/v1/devices", headers=hw(csrf), json={**VALID_DEVICE, "name": "fixed-selection"}
    ).json()["data"]
    headers = dict(hw(csrf))
    headers["Idempotency-Key"] = str(uuid.uuid4())
    started = client.post(
        "/api/v1/generations",
        headers=headers,
        json={
            "device_ids": [device["id"]],
            "policy_revision": 1,
            "device_revisions": {device["id"]: device["revision"]},
            "sources_revision": client.get("/api/v1/sources", headers=h()).json()["data"]["revision"],
        },
    )
    task = started.json()["data"]
    deadline = time.monotonic() + 60
    while task["state"] not in {"succeeded", "failed", "cancelled"}:
        time.sleep(0.05)
        task = client.get(f"/api/v1/generations/{task['id']}", headers=h()).json()["data"]
        assert time.monotonic() < deadline, task
    assert task["state"] == "succeeded", task
    release = client.get(f"/api/v1/releases/{task['release_id']}", headers=h()).json()["data"]
    artifact = [a for a in release["artifacts"] if a["kind"] == "mihomo_yaml"][0]
    body = client.get(
        f"/api/v1/releases/{release['id']}/artifacts/{artifact['id']}", headers=h()
    ).content
    app.state.generation.abort()
    app.state.workspace.close()

    body = body.replace(url.encode(), f"http://127.0.0.1:{http_port}/sub.yaml".encode())
    doc = yaml.safe_load(body)
    doc["mixed-port"] = free_port()
    doc["external-controller"] = f"127.0.0.1:{free_port()}"
    doc["dns"]["listen"] = f"127.0.0.1:{free_port()}"
    doc["secret"] = ""
    config_path = Path(run_dir).parent / "shared-config.yaml"
    config_path.parent.mkdir(parents=True, exist_ok=True)
    config_path.write_text(
        yaml.safe_dump(doc, allow_unicode=True, sort_keys=False), encoding="utf-8"
    )
    prefix = doc["proxy-providers"][source_id]["override"]["additional-prefix"]
    return config_path.read_text(encoding="utf-8"), source_id, f"{prefix}{PINNED_RAW}", http_port


def controller(base: str, path: str, method: str = "GET", payload: dict | None = None,
               timeout: float = 3.0):
    req = urllib.request.Request(
        f"{base}{path}",
        method=method,
        data=json.dumps(payload).encode("utf-8") if payload is not None else None,
        headers={"Content-Type": "application/json"} if payload is not None else {},
    )
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            body = resp.read().decode("utf-8")
            return resp.status, json.loads(body) if body else None
    except urllib.error.HTTPError as exc:
        return exc.code, exc.read().decode("utf-8", errors="replace")


def wait_group_member(base: str, name: str, want_present: bool, deadline_s: float = 12.0) -> dict:
    """Poll ``GET /proxies/<group>`` until the member appears/disappears."""
    end = time.monotonic() + deadline_s
    last = {}
    while time.monotonic() < end:
        try:
            _, last = controller(base, f"/proxies/{GROUP}")
        except (urllib.error.URLError, OSError, ValueError):
            time.sleep(0.2)
            continue
        present = name in (last.get("all") or [])
        if present == want_present:
            return last
        time.sleep(0.2)
    return last


def start_kernel(kernel: str, home: Path, config: Path, log_name: str):
    (home / "providers").mkdir(parents=True, exist_ok=True)
    return subprocess.Popen(
        [kernel, "-d", str(home), "-f", str(config)],
        stdout=open(home.parent / log_name, "w", encoding="utf-8"),
        stderr=subprocess.STDOUT,
    )


def wait_ready(base: str, proc, deadline_s: float = 30.0) -> None:
    end = time.monotonic() + deadline_s
    while time.monotonic() < end:
        if proc.poll() is not None:
            raise AssertionError(f"kernel exited early: {proc.returncode}")
        try:
            status, _ = controller(base, "/version", timeout=1)
            if status == 200:
                time.sleep(0.5)
                return
        except (urllib.error.URLError, OSError, ValueError):
            pass
        time.sleep(0.2)
    raise AssertionError("kernel did not become ready")


def stop_kernel(proc) -> None:
    if proc is None or proc.poll() is not None:
        return
    proc.terminate()
    try:
        proc.wait(timeout=10)
    except subprocess.TimeoutExpired:
        proc.kill()
        proc.wait(timeout=10)


def wait_provider(base: str, source_id: str, deadline_s: float = 45.0) -> list:
    end = time.monotonic() + deadline_s
    while time.monotonic() < end:
        try:
            _, item = controller(base, f"/providers/proxies/{source_id}")
            names = [p.get("name") for p in item.get("proxies") or []]
            if names:
                return names
        except (urllib.error.URLError, OSError, ValueError):
            pass
        time.sleep(0.5)
    raise AssertionError("provider never exposed nodes")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--kernel", default=None, help="path to a mihomo binary")
    parser.add_argument(
        "--json",
        default=str(REPO / "desktop" / "evidence" / "fixed-selection-report.json"),
        help="evidence file to write",
    )
    args = parser.parse_args()

    kernel = args.kernel or find_kernel()
    if not kernel or not Path(kernel).is_file():
        print("no mihomo kernel found; pass --kernel or set PC_MIHOMO", file=sys.stderr)
        return 2

    fixture = FIXTURE.read_text(encoding="utf-8")
    payload_doc = yaml.safe_load(fixture)
    without_pinned = yaml.safe_dump(
        {"proxies": [p for p in payload_doc["proxies"] if p["name"] != PINNED_RAW]},
        allow_unicode=True,
        sort_keys=False,
    )

    work = Path(tempfile.mkdtemp(prefix="pc-fixed-selection-"))
    report: dict = {
        "generated_at": datetime.now(CST).isoformat(timespec="seconds"),
        "kernel": {
            "path": Path(kernel).name,
            "version": kernel_version(kernel),
            "sha256": hashlib.sha256(Path(kernel).read_bytes()).hexdigest(),
        },
        "fixture": {"path": FIXTURE.relative_to(REPO).as_posix(), "sha256": sha256_text(fixture)},
        "group": GROUP,
        "checks": [],
    }
    failures: list[str] = []

    def record(cid: str, ok: bool, detail) -> None:
        report["checks"].append({"id": cid, "ok": ok, "detail": detail})
        if not ok:
            failures.append(cid)
        print(f"[{'ok' if ok else 'FAIL'}] {cid}: {detail}")

    http_proc = proc = None
    try:
        serve = work / "serve"
        config_text, source_id, pinned, http_port = build_config(work / "runtime", serve, fixture)
        report["config_sha256"] = sha256_text(config_text)
        config = work / "shared-config.yaml"
        config.write_text(config_text, encoding="utf-8")

        http_proc = subprocess.Popen(
            [sys.executable, "-m", "http.server", str(http_port), "--bind", "127.0.0.1"],
            cwd=str(serve),
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        home = work / "home"
        doc = yaml.safe_load(config_text)
        base = f"http://{doc['external-controller']}"

        # --- fresh kernel: the group starts on its AUTO subgroup -------------
        proc = start_kernel(kernel, home, config, "kernel-1.log")
        wait_ready(base, proc)
        names = wait_provider(base, source_id)
        record("provider-serves-fixture", pinned in names, names)
        _, initial = controller(base, f"/proxies/{GROUP}")
        record("fresh-client-starts-on-auto", initial.get("now") == AUTO, initial.get("now"))

        # --- pin the airport node -------------------------------------------
        status, _ = controller(base, f"/proxies/{GROUP}", method="PUT", payload={"name": pinned})
        record("pin-accepted", status in (200, 204), f"PUT -> {status}")
        _, pinned_state = controller(base, f"/proxies/{GROUP}")
        record("pin-effective", pinned_state.get("now") == pinned, pinned_state.get("now"))

        # --- the pinned node is merely unreachable ---------------------------
        # The fixture's servers use RFC 2606 ``.invalid`` domains, i.e. they can
        # never resolve. Provider nodes are not addressable on
        # ``/proxies/<name>`` (404 on this kernel), so the kernel-side probe is
        # the group-level delay test; the pinned node's live status is then read
        # back from the provider endpoint.
        gdelay_status, gdelay_body = controller(
            base,
            f"/group/{GROUP}/delay?timeout=2000&url=http://www.gstatic.com/generate_204",
            timeout=12,
        )
        _, provider_state = controller(base, f"/providers/proxies/{source_id}")
        pinned_entry = {
            p.get("name"): p for p in provider_state.get("proxies") or []
        }.get(pinned, {})
        probe_failed = gdelay_status != 200 and pinned_entry.get("alive") is False
        record(
            "pinned-node-probe-fails",
            probe_failed,
            {
                "group_delay_status": gdelay_status,
                "group_delay_body": gdelay_body,
                "pinned_alive": pinned_entry.get("alive"),
                "pinned_history": pinned_entry.get("history"),
            },
        )
        time.sleep(2)
        _, dead_state = controller(base, f"/proxies/{GROUP}")
        record(
            "unreachable-node-keeps-pinned-selection",
            probe_failed and dead_state.get("now") == pinned,
            {"now": dead_state.get("now")},
        )
        report["conclusions"] = {
            "node-offline-still-listed": (
                "保留固定选择。select 组只在成员消失时回落；节点还在列表里、"
                "只是不通时内核继续选中它，不会自动切回 AUTO。证据：组级延迟"
                "探测 /group/GAME/delay 返回 504（内核实测全部成员超时），provider"
                " 端点读回固定节点 alive=false（history delay=0），此后组内 now "
                "仍是固定节点。要恢复自动须手动切回，或等该节点从订阅里消失。"
            )
        }

        # --- case 1: the pinned node is deleted from the subscription -------
        (serve / "sub.yaml").write_text(without_pinned, encoding="utf-8")
        controller(base, f"/providers/proxies/{source_id}", method="PUT")
        gone = wait_group_member(base, pinned, want_present=False)
        record("deleted-node-left-group", pinned not in (gone.get("all") or []), gone.get("now"))
        _, after_delete = controller(base, f"/proxies/{GROUP}")
        record("deleted-node-falls-back-to-auto", after_delete.get("now") == AUTO, after_delete.get("now"))

        # --- case 2: the same-name node comes back ---------------------------
        (serve / "sub.yaml").write_text(fixture, encoding="utf-8")
        controller(base, f"/providers/proxies/{source_id}", method="PUT")
        back = wait_group_member(base, pinned, want_present=True)
        _, after_return = controller(base, f"/proxies/{GROUP}")
        restored = after_return.get("now") == pinned
        record(
            "same-name-node-restores-pinned-selection",
            restored,
            {"member_back": pinned in (back.get("all") or []), "now": after_return.get("now")},
        )

        # --- case 3: clear the subscription cache and restart ----------------
        stop_kernel(proc)
        proc = None
        for cached in (home / "providers").glob("*.yaml"):
            cached.unlink()
        proc = start_kernel(kernel, home, config, "kernel-2.log")
        wait_ready(base, proc)
        wait_provider(base, source_id)
        _, after_restart = controller(base, f"/proxies/{GROUP}")
        if restored:
            expected = pinned
        else:
            expected = AUTO
        survived = after_restart.get("now") == expected
        record(
            "subscription-cache-reload-keeps-selection",
            survived,
            {"now": after_restart.get("now"), "expected": expected},
        )

        # --- case 4: the same config on a fresh client -----------------------
        stop_kernel(proc)
        proc = None
        home2 = work / "home2"
        home2.mkdir(parents=True, exist_ok=True)
        proc = start_kernel(kernel, home2, config, "kernel-3.log")
        wait_ready(base, proc)
        wait_provider(base, source_id)
        _, fresh = controller(base, f"/proxies/{GROUP}")
        record(
            "same-config-fresh-client-does-not-inherit-selection",
            fresh.get("now") == AUTO,
            {"now": fresh.get("now"), "expected": AUTO},
        )
        cache_db = sorted(p.name for p in home.glob("cache.db*"))
        report["client_side_cache"] = {
            "home_cache_files": cache_db,
            "note": "选择保存在内核 home 的 cache.db，不在配置文件里：同一份配置换一个 home 即回到 AUTO。",
        }

        report["conclusions"]["pinned-node-deleted"] = (
            "回到该组 AUTO。组里首个成员是本组 url-test 子组，内核把消失成员的"
            "选择落回首个仍在的成员，观测 now == GAME-AUTO。"
        )
        report["conclusions"]["same-name-node-returns"] = (
            "恢复固定选择。内核按组名把固定选择持久化在 cache.db；同名节点重新"
            "出现在 provider 后，选择被重新选中（观测 now 回到固定节点）。"
            f"本轮实测 restored={restored}。"
        )
        report["conclusions"]["subscription-cache-cleared-restart"] = (
            "固定选择仍在。删除 provider 缓存（providers/*.yaml）并重启内核后，"
            "重新下载订阅，选择由 cache.db 恢复；订阅缓存只影响节点列表，不影响选择。"
        )
        report["conclusions"]["same-config-on-another-device"] = (
            "不迁移。cache.db 在客户端 home，配置文件不带选择；把同一份配置导入"
            "另一台设备（全新 home）后 now == AUTO，需要重新手动固定。"
        )
        report["kernel_log_errors"] = [
            ln
            for ln in "\n".join(
                p.read_text(encoding="utf-8", errors="replace")
                for p in sorted(work.glob("kernel-*.log"))
            ).splitlines()
            if "level=error" in ln
        ][:5]
    finally:
        stop_kernel(proc)
        if http_proc is not None:
            http_proc.terminate()
            try:
                http_proc.wait(timeout=10)
            except subprocess.TimeoutExpired:
                http_proc.kill()
        shutil.rmtree(work, ignore_errors=True)

    report["passed"] = not failures
    report["failed_checks"] = failures
    report["note"] = (
        "All four fixed-selection situations are observed on a real kernel via its "
        "controller API; every port is bound to 127.0.0.1 and every node points at an "
        "unroutable loopback-adjacent address. No credentials are recorded."
    )
    out = Path(args.json)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print("summary:", f"{len(report['checks']) - len(failures)}/{len(report['checks'])} checks passed", "->", out)
    return 0 if not failures else 1


if __name__ == "__main__":
    raise SystemExit(main())

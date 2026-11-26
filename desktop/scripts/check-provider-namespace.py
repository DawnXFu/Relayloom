#!/usr/bin/env python3
"""Prove config-bound `proxy-providers` against a real mihomo kernel (#40).

The product writes airport subscriptions as `proxy-providers` with a stable
`path: ./providers/<source_id>.yaml` and `override.additional-prefix`, expecting
the kernel itself to fetch those URLs at runtime. This check exercises exactly
that: it generates a shared config through the backend app, serves the
repository's subscription fixture over loopback, starts the local kernel against
a throwaway home, and reads the result back from the kernel's own controller API.

Assertions (all must hold):
  1. the kernel fetched both subscription URLs and cached them at the configured
     `path` values (first-run cache is created by the kernel, not by us);
  2. `/providers/proxies/<source_id>` exposes the fixture's node names prefixed
     with the source name, so two airports shipping the same node names stay
     distinguishable;
  3. config-level region/exclusion settings override conflicting source-level
     settings; groups expand `use:` alongside the inline node;
  4. after the backend closes, mihomo alone refreshes the subscription;
  5. rule order ends in REJECT and every proxy group rejects an empty set.

Everything is bound to 127.0.0.1 on ephemeral ports; the kernel binary is only
run, never modified. No subscription URL, token or node credential is written to
the report — only hashes, counts and node *names*.

Usage (kernel must be reachable via PC_MIHOMO or a known install):
  uv run --project backend python desktop/scripts/check-provider-namespace.py
"""
from __future__ import annotations

import argparse
import hashlib
import json
import re
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
import uuid
from datetime import datetime, timedelta, timezone
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
sys.path[:0] = [str(REPO / "backend" / "src"), str(REPO / "backend" / "tests"), str(REPO / "desktop" / "scripts" / "kernel-handshake")]

import yaml  # noqa: E402
from fastapi.testclient import TestClient  # noqa: E402

from conftest import ALLOWED_ORIGIN, SYNTH_NODE_URI, h, hw  # noqa: E402
from kernel import find_kernel, free_port, kernel_version  # noqa: E402
from proxy_converter.core.regions import region_filter  # noqa: E402
from proxy_converter.web.app import create_app  # noqa: E402
from proxy_converter.web.settings import Settings  # noqa: E402

FIXTURE = REPO / "backend" / "tests" / "fixtures" / "providers" / "proxies_section.yaml"
CST = timezone(timedelta(hours=8))
SOURCE_A, SOURCE_B = "机场A", "机场B"
INLINE_NAME = "自建-1"
GROUPS = ("PROXY", "AUTO")


def sha256_text(text: str) -> str:
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def build_config(run_dir: Path, work: Path) -> tuple[str, dict[str, str], int, dict]:
    """Download the Mihomo version through the API with zero devices."""
    payload = yaml.safe_load(FIXTURE.read_text(encoding="utf-8"))
    for old, new in (("YAML-HK-01", "YAML-HK-02"), ("YAML-JP-01", "YAML-JP-02")):
        original = next(p for p in payload["proxies"] if p["name"] == old)
        payload["proxies"].append({**original, "name": new})
    fixture = yaml.safe_dump(payload, allow_unicode=True)
    http_port = free_port()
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
    app.state.sources.hooks["fetch"] = lambda url: fixture

    ids: dict[str, str] = {}
    for name, token in ((SOURCE_A, "a"), (SOURCE_B, "b")):
        url = f"https://synthetic-{token}.example.invalid/api/v1/client/subscribe?token={token}"
        created = client.post(
            "/api/v1/sources", headers=hw(csrf), json={"kind": "subscription", "name": name, "url": url}
        )
        assert created.status_code == 201, created.text
        ids[name] = created.json()["data"]["id"]
        refreshed = client.post(f"/api/v1/sources/{ids[name]}/refresh", headers=hw(csrf))
        assert refreshed.status_code == 200, refreshed.text
        source = refreshed.json()["data"]
        # Deliberately contradict the config overrides to distinguish replace
        # semantics from union semantics in the actual kernel provider result.
        source_regions = ["JP"] if name == SOURCE_A else ["HK"]
        source_excluded = ["YAML-HK-02"] if name == SOURCE_A else ["YAML-JP-02"]
        updated = client.patch(
            f"/api/v1/sources/{ids[name]}", headers=hw(csrf),
            json={"expected_revision": source["revision"], "regions": source_regions, "excluded": source_excluded},
        )
        assert updated.status_code == 200, updated.text

    inline = client.post(
        "/api/v1/sources",
        headers=hw(csrf),
        json={"kind": "inline", "name": "自建", "nodes": [{"alias": INLINE_NAME, "uri": SYNTH_NODE_URI}]},
    )
    assert inline.status_code == 201, inline.text

    devices = client.get("/api/v1/devices", headers=h())
    assert devices.status_code == 200 and devices.json()["data"]["items"] == [], devices.text
    policy = client.get("/api/v1/policies/current", headers=h())
    assert policy.status_code == 200, policy.text
    created_config = client.post(
        "/api/v1/configs", headers=hw(csrf),
        json={
            "name": "provider-namespace",
            "policy_revision": policy.json()["data"]["revision"],
            "sources": [
                {"source_id": ids[SOURCE_A], "regions": ["HK"], "excluded": ["YAML-HK-01"]},
                {"source_id": ids[SOURCE_B], "regions": ["JP"], "excluded": ["YAML-JP-01"]},
                {"source_id": inline.json()["data"]["id"]},
            ],
        },
    )
    assert created_config.status_code == 201, created_config.text
    config = created_config.json()["data"]
    reopened = client.get(f"/api/v1/configs/{config['id']}", headers=h())
    assert reopened.status_code == 200 and reopened.json()["data"]["sources"] == config["sources"]
    headers = dict(hw(csrf))
    headers["Idempotency-Key"] = str(uuid.uuid4())
    started = client.post(
        "/api/v1/generations",
        headers=headers,
        json={
            "config_id": config["id"],
            "config_revision": config["revision"],
            "targets": ["mihomo"],
            "retry_of": None,
        },
    )
    assert started.status_code == 202, started.text
    task = started.json()["data"]
    deadline = time.monotonic() + 60
    while task["state"] not in {"succeeded", "failed", "cancelled"}:
        time.sleep(0.05)
        task = client.get(f"/api/v1/generations/{task['id']}", headers=h()).json()["data"]
        assert time.monotonic() < deadline, task
    assert task["state"] == "succeeded" and task["version_id"], task
    assert task["snapshot_revisions"]["config_id"] == config["id"]
    assert task["snapshot_revisions"]["config_revision"] == config["revision"]
    version_response = client.get(f"/api/v1/versions/{task['version_id']}", headers=h())
    assert version_response.status_code == 200, version_response.text
    version = version_response.json()["data"]
    assert version["config_id"] == config["id"] and version["config_revision"] == config["revision"]
    artifact = next(a for a in version["artifacts"] if a["kind"] == "mihomo_yaml")
    download = client.get(f"/api/v1/versions/{version['id']}/artifacts/{artifact['id']}", headers=h())
    assert download.status_code == 200, download.text
    assert hashlib.sha256(download.content).hexdigest() == artifact["sha256"]
    body = download.content
    app.state.generation.abort()
    app.state.workspace.close()
    api_state = {
        "devices": len(devices.json()["data"]["items"]),
        "config_revision": config["revision"],
        "version_config_revision": version["config_revision"],
        "source_order_matches": [ref["source_id"] for ref in config["sources"]] == [
            ids[SOURCE_A], ids[SOURCE_B], inline.json()["data"]["id"]
        ],
        "backend_closed_before_kernel": True,
    }

    # The app is now closed. Only Mihomo can contact/refresh these loopback
    # providers; substitute external rule URLs solely in the isolated fixture.
    (work / "serve").mkdir(parents=True, exist_ok=True)
    for token, path in (("a", "a.yaml"), ("b", "b.yaml")):
        (work / "serve" / path).write_text(fixture, encoding="utf-8")
        body = body.replace(
            f"https://synthetic-{token}.example.invalid/api/v1/client/subscribe?token={token}".encode(),
            f"http://127.0.0.1:{http_port}/{path}".encode(),
        )
    doc = yaml.safe_load(body)
    assert list(doc["proxy-providers"]) == [ids[SOURCE_A], ids[SOURCE_B]]
    assert doc["proxy-providers"][ids[SOURCE_A]]["filter"] == region_filter(["HK"])
    assert doc["proxy-providers"][ids[SOURCE_B]]["filter"] == region_filter(["JP"])
    assert doc["proxy-providers"][ids[SOURCE_A]]["exclude-filter"] == r"^(?:YAML\-HK\-01)$"
    assert doc["proxy-providers"][ids[SOURCE_B]]["exclude-filter"] == r"^(?:YAML\-JP\-01)$"
    assert doc["rules"][-1] == "MATCH,REJECT"
    assert all(group.get("empty-fallback") == "REJECT" for group in doc["proxy-groups"])
    assert all("DIRECT" not in (group.get("proxies") or []) for group in doc["proxy-groups"])
    for name, provider in doc.get("rule-providers", {}).items():
        provider["url"] = f"http://127.0.0.1:{http_port}/{name}.yaml"
        provider["proxy"] = "DIRECT"
        rule_fixture = {"payload": ["192.0.2.0/24"]} if provider["behavior"] == "ipcidr" else {"payload": ["fixture.example.invalid"]}
        (work / "serve" / f"{name}.yaml").write_text(yaml.safe_dump(rule_fixture), encoding="utf-8")
    doc["dns"]["enable"] = False
    doc["geo-auto-update"] = False
    doc["mixed-port"] = free_port()
    doc["external-controller"] = f"127.0.0.1:{free_port()}"
    doc["dns"]["listen"] = f"127.0.0.1:{free_port()}"
    doc["secret"] = ""
    config_path = work / "shared-config.yaml"
    config_path.write_text(yaml.safe_dump(doc, allow_unicode=True, sort_keys=False), encoding="utf-8")
    return config_path.read_text(encoding="utf-8"), ids, fixture, http_port, api_state


def controller_get(base: str, path: str, timeout: float = 3.0):
    with urllib.request.urlopen(f"{base}{path}", timeout=timeout) as resp:
        return json.loads(resp.read().decode("utf-8"))


def controller_update(base: str, source_id: str) -> int:
    request = urllib.request.Request(
        f"{base}/providers/proxies/{source_id}", method="PUT"
    )
    with urllib.request.urlopen(request, timeout=10) as response:
        return response.status


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--kernel", default=None, help="path to a mihomo binary (default: autodetect)")
    parser.add_argument(
        "--json",
        default=str(REPO / "desktop" / "evidence" / "provider-namespace-report.json"),
        help="evidence file to write",
    )
    args = parser.parse_args()

    kernel = args.kernel or find_kernel()
    if not kernel or not Path(kernel).is_file():
        print("no mihomo kernel found; pass --kernel or set PC_MIHOMO", file=sys.stderr)
        return 2

    work = Path(tempfile.mkdtemp(prefix="pc-provider-"))
    report: dict = {
        "generated_at": datetime.now(CST).isoformat(timespec="seconds"),
        "kernel": {"path": Path(kernel).name, "version": kernel_version(kernel), "sha256": hashlib.sha256(Path(kernel).read_bytes()).hexdigest()},
        "fixture": {"path": FIXTURE.relative_to(REPO).as_posix(),
                    "sha256": hashlib.sha256(FIXTURE.read_bytes()).hexdigest(),
                    "runtime_fixture_sha256": None},
        "checks": [],
    }
    failures: list[str] = []

    def record(cid: str, ok: bool, detail) -> None:
        report["checks"].append({"id": cid, "ok": ok, "detail": detail})
        if not ok:
            failures.append(cid)
        print(f"[{'ok' if ok else 'FAIL'}] {cid}: {detail}")

    http_proc = kernel_proc = None
    try:
        config_text, provider_ids, fixture, http_port, api_state = build_config(work / "runtime", work)
        record(
            "zero-device-config-version-api",
            api_state["devices"] == 0
            and api_state["config_revision"] == api_state["version_config_revision"]
            and api_state["source_order_matches"]
            and api_state["backend_closed_before_kernel"],
            api_state,
        )
        report["fixture"]["runtime_fixture_sha256"] = sha256_text(fixture)
        report["config_sha256"] = sha256_text(config_text)
        doc = yaml.safe_load(config_text)
        declared = {pid: p["path"] for pid, p in doc["proxy-providers"].items()}
        record(
            "config-declares-stable-paths",
            declared == {pid: f"./providers/{pid}.yaml" for pid in provider_ids.values()},
            declared,
        )
        record(
            "config-namespaces-by-source-name",
            {p["override"]["additional-prefix"].strip() for p in doc["proxy-providers"].values()}
            == {f"[{SOURCE_A}]", f"[{SOURCE_B}]"},
            [p["override"]["additional-prefix"] for p in doc["proxy-providers"].values()],
        )
        record(
            "config-groups-expand-providers",
            all(sorted(g.get("use") or []) == sorted(provider_ids.values()) for g in doc["proxy-groups"] if g["name"] in GROUPS),
            {g["name"]: g.get("use") for g in doc["proxy-groups"] if g["name"] in GROUPS},
        )
        record("config-has-no-per-device-node", "source_nodes" not in config_text, "source_nodes absent")
        expected_filters = {
            SOURCE_A: (region_filter(["HK"]), f"^(?:{re.escape('YAML-HK-01')})$"),
            SOURCE_B: (region_filter(["JP"]), f"^(?:{re.escape('YAML-JP-01')})$"),
        }
        filters = {
            name: (doc["proxy-providers"][pid].get("filter"),
                   doc["proxy-providers"][pid].get("exclude-filter"))
            for name, pid in provider_ids.items()
        }
        record("config-overrides-source-filters", filters == expected_filters,
               {name: {"region": "HK" if name == SOURCE_A else "JP",
                       "excluded": "YAML-HK-01" if name == SOURCE_A else "YAML-JP-01"}
                for name in filters})
        markers = (
            "RULE-SET,foreign-domain,PROXY", "RULE-SET,cn-domain,DIRECT",
            "RULE-SET,cn-ip,DIRECT", "GEOIP,CN,DIRECT",
            "NOT,((GEOIP,CN)),PROXY", "MATCH,REJECT",
        )
        positions = [doc["rules"].index(rule) if rule in doc["rules"] else -1 for rule in markers]
        record("mihomo-rule-order-and-reject-tail",
               all(index >= 0 for index in positions) and positions == sorted(positions)
               and positions[-1] == len(doc["rules"]) - 1,
               {"markers": list(markers), "positions": positions})
        fallback = {group["name"]: group.get("empty-fallback") for group in doc["proxy-groups"]}
        record("mihomo-reject-fallback",
               bool(fallback) and all(value == "REJECT" for value in fallback.values())
               and "REJECT" in next(group for group in doc["proxy-groups"] if group["name"] == "AUTO")["proxies"]
               and all("DIRECT" not in (group.get("proxies") or []) for group in doc["proxy-groups"]),
               {"groups": len(fallback), "fallback_values": sorted(set(fallback.values()))})

        home = work / "kernel-home"
        home.mkdir(parents=True, exist_ok=True)
        server_log = work / "provider-http.log"
        with server_log.open("w", encoding="utf-8") as server_output:
            http_proc = subprocess.Popen(
                [sys.executable, "-m", "http.server", str(http_port), "--bind", "127.0.0.1"],
                cwd=str(work / "serve"),
                stdout=subprocess.DEVNULL,
                stderr=server_output,
            )
        kernel_proc = subprocess.Popen(
            [kernel, "-d", str(home), "-f", str(work / "shared-config.yaml")],
            stdout=open(work / "kernel.log", "w", encoding="utf-8"),
            stderr=subprocess.STDOUT,
        )
        base = f"http://{doc['external-controller']}"
        providers_api = {}
        deadline = time.monotonic() + 90
        while time.monotonic() < deadline:
            time.sleep(2)
            try:
                body = controller_get(base, "/providers/proxies")
            except (urllib.error.URLError, OSError, ValueError):
                continue
            providers_api = body.get("providers", {})
            if all(pid in providers_api and providers_api[pid].get("proxies") for pid in provider_ids.values()):
                break

        cache = {p.name: p.stat().st_size for p in sorted((home / "providers").glob("*.yaml"))}
        record(
            "kernel-caches-subscriptions-at-declared-path",
            sorted(cache) == sorted(f"{pid}.yaml" for pid in provider_ids.values()) and all(size > 0 for size in cache.values()),
            cache,
        )

        observed = {}
        for name, pid in provider_ids.items():
            item = providers_api.get(pid) or {}
            observed[name] = {
                "vehicleType": item.get("vehicleType"),
                "count": len(item.get("proxies") or []),
                "names": sorted(p.get("name", "") for p in item.get("proxies") or []),
            }
        prefix_a = f"[{SOURCE_A}] "
        prefix_b = f"[{SOURCE_B}] "
        record(
            "kernel-exposes-namespaced-nodes",
            all(o["count"] > 0 and all(n.startswith(prefix_a if name == SOURCE_A else prefix_b) for n in o["names"])
                for name, o in observed.items())
            and set(observed[SOURCE_A]["names"]).isdisjoint(observed[SOURCE_B]["names"]),
            observed,
        )

        expected_names = {
            SOURCE_A: [f"[{SOURCE_A}] YAML-HK-02"],
            SOURCE_B: [f"[{SOURCE_B}] YAML-JP-02"],
        }
        record(
            "kernel-applies-config-filter-overrides",
            all(observed[name]["names"] == expected_names[name] for name in expected_names),
            {name: observed[name]["names"] for name in expected_names},
        )
        groups = {}
        for group in GROUPS:
            try:
                groups[group] = controller_get(base, f"/proxies/{group}").get("all") or []
            except (urllib.error.URLError, OSError, ValueError) as exc:
                groups[group] = [f"error: {type(exc).__name__}"]
        namespaced = [n for names in observed.values() for n in names["names"]]
        record(
            "groups-list-provider-and-inline-nodes",
            all(set(namespaced) <= set(groups[g]) and INLINE_NAME in groups[g] for g in GROUPS),
            groups,
        )
        report["node_names"] = namespaced + [INLINE_NAME]
        runtime_groups = all("DIRECT" not in groups[name] for name in GROUPS)
        record("kernel-groups-retain-reject-fallback",
               runtime_groups and "REJECT" in groups["AUTO"]
               and all(fallback_value == "REJECT" for fallback_value in fallback.values()),
               {"no_direct_members": runtime_groups, "auto_has_reject": "REJECT" in groups["AUTO"]})

        # Force a second provider fetch after the TestClient and workspace have
        # closed. The only active consumer of this fixture is now Mihomo.
        original_fetches = server_log.read_text(encoding="utf-8", errors="replace").count('GET /b.yaml ')
        refreshed_fixture = yaml.safe_load(fixture)
        jp = next(item for item in refreshed_fixture["proxies"] if item["name"] == "YAML-JP-02")
        refreshed_fixture["proxies"].append({**jp, "name": "YAML-JP-03"})
        (work / "serve" / "b.yaml").write_text(
            yaml.safe_dump(refreshed_fixture, allow_unicode=True), encoding="utf-8"
        )
        update_status = controller_update(base, provider_ids[SOURCE_B])
        expected_after = sorted([f"[{SOURCE_B}] YAML-JP-02", f"[{SOURCE_B}] YAML-JP-03"])
        refreshed_names: list[str] = []
        second_fetches = original_fetches
        refresh_deadline = time.monotonic() + 30
        while time.monotonic() < refresh_deadline:
            updated = controller_get(base, "/providers/proxies")["providers"][provider_ids[SOURCE_B]]
            refreshed_names = sorted(proxy["name"] for proxy in updated.get("proxies", []))
            second_fetches = server_log.read_text(encoding="utf-8", errors="replace").count('GET /b.yaml ')
            if refreshed_names == expected_after and second_fetches > original_fetches:
                break
            time.sleep(0.25)
        record("kernel-refreshes-provider-after-backend-closed",
               update_status in (200, 204) and refreshed_names == expected_after
               and second_fetches > original_fetches and api_state["backend_closed_before_kernel"],
               {"http_status": update_status, "initial_fetches": original_fetches,
                "later_fetches": second_fetches, "refreshed_names": refreshed_names})

        kernel_rules = controller_get(base, "/rules").get("rules", [])
        last_rule = kernel_rules[-1] if kernel_rules else {}
        record("kernel-rule-tail-reject",
               last_rule.get("type", "").lower() == "match"
               and last_rule.get("proxy") == "REJECT",
               {"type": last_rule.get("type"), "proxy": last_rule.get("proxy")})

        log = (work / "kernel.log").read_text(encoding="utf-8", errors="replace")
        report["kernel_log_error_count"] = sum("level=error" in line for line in log.splitlines())
        report["provider_fetch_failure_count"] = len(re.findall(r"providers?:.*(?:error|failed)", log, re.I))
    finally:
        for proc in (kernel_proc, http_proc):
            if proc is not None:
                proc.terminate()
                try:
                    proc.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    proc.kill()
        shutil.rmtree(work, ignore_errors=True)

    report["passed"] = not failures
    report["failed_checks"] = failures
    report["note"] = (
        "The TestClient and workspace close before Mihomo starts. The initial fetch and "
        "a second controller-triggered provider refresh are read from the running kernel, "
        "its provider cache and the loopback HTTP request count. Rule URLs and DNS are "
        "replaced only in the isolated runtime fixture; generated rule order and provider "
        "filters remain intact. No subscription URL, token or node credential is recorded."
    )
    out = Path(args.json)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8", newline="\n")
    print("summary:", f"{len(report['checks']) - len(failures)}/{len(report['checks'])} checks passed", "->", out)
    return 0 if not failures else 1


if __name__ == "__main__":
    raise SystemExit(main())

#!/usr/bin/env python3
"""Run #35 AC2/AC4 against app-generated YAML and an isolated Mihomo kernel."""
from __future__ import annotations

import argparse
import hashlib
import http.client
import json
import subprocess
import sys
import tempfile
import time
from contextlib import ExitStack, closing
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from threading import Thread
from urllib.parse import quote, urlencode

import yaml
from fastapi.testclient import TestClient

from kernel import controller, find_kernel, free_port, kernel_version
from harness import wait_controller

REPO = Path(__file__).resolve().parents[3]
sys.path[:0] = [str(REPO / "backend" / directory) for directory in ("src", "tests")]

from conftest import app_settings, h
from test_devices import create_device
from test_sources import create_subscription, download_artifact, generate, patch_source
from proxy_converter.web.app import create_app

FIXED, BACKUP, NEW = "HK-fixed", "香港-备用", "HK-new"
EXCLUDED, UNMATCHED = "HK-omit`1", ("JP-01", "node-01")
SOURCE = "HK Airport"
TARGET = "api.openai.com"


class FixtureServer(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_args):
        pass

    def handle(self):
        try:
            super().handle()
        except (ConnectionResetError, BrokenPipeError):
            pass

    def do_CONNECT(self):
        if self.server.fixture_down:
            self.send_error(503)
        else:
            self.send_response_only(200)
            self.end_headers()

    def do_GET(self):
        if self.path == "/subscription":
            if self.server.fixture_down:
                self.send_error(503)
                return
            self.reply(200, self.server.fixture_payload)
        else:
            self.reply(200, self.server.fixture_identity)

    def reply(self, status, body):
        self.send_response(status)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def serve(identity: bytes, stack):
    server = ThreadingHTTPServer(("127.0.0.1", 0), FixtureServer)
    server.fixture_down = False
    server.fixture_identity = identity
    server.fixture_payload = b""
    stack.callback(server.server_close)
    Thread(target=server.serve_forever, daemon=True).start()
    stack.callback(server.shutdown)
    return server


def generate_yaml(work: Path):
    app = create_app(app_settings(work / "app"))
    try:
        with TestClient(app) as client:
            csrf = client.get("/api/v1/session", headers=h()).json()["data"]["csrf_token"]
            airport = create_subscription(client, csrf, name=SOURCE)
            patch_source(client, csrf, airport, regions=["HK"], excluded=[EXCLUDED])
            device = create_device(client, csrf, {"name": "Region and selection", "platform": "windows"})
            artifact = download_artifact(client, generate(client, csrf, [device]), "mihomo_yaml")
    finally:
        app.state.generation.abort()
        app.state.workspace.close()
    return artifact, airport["id"]


def probe(port: int) -> dict:
    with closing(http.client.HTTPConnection("127.0.0.1", port, timeout=5)) as connection:
        connection.request("GET", f"http://{TARGET}/probe", headers={"Connection": "close"})
        try:
            response = connection.getresponse()
        except http.client.RemoteDisconnected:
            return {"status": None, "node": None}
        return {"status": response.status, "node": response.read().decode() if response.status == 200 else None}


def stop_kernel(process):
    if process.poll() is None:
        process.terminate()
        process.wait(timeout=10)


def run(kernel: str, report: dict) -> None:
    with tempfile.TemporaryDirectory(prefix="pc-region-selection-") as temp, ExitStack() as stack:
        work = Path(temp)
        artifact, provider_id = generate_yaml(work)
        config = yaml.safe_load(artifact)
        report["generated_yaml_sha256"] = hashlib.sha256(artifact).hexdigest()
        subscription = serve(b"subscription", stack)
        fixed = serve(b"fixed", stack)
        backup = serve(b"backup", stack)
        provider = config["proxy-providers"][provider_id]
        provider["url"] = f"http://127.0.0.1:{subscription.server_port}/subscription"
        mixed_port, control_port = free_port(), free_port()
        config.update({
            "mixed-port": mixed_port, "external-controller": f"127.0.0.1:{control_port}",
            "bind-address": "127.0.0.1", "tun": {"enable": False}, "dns": {"enable": False},
            "hosts": {TARGET: "127.0.0.1"},
        })
        health_url = f"http://127.0.0.1:{backup.server_port}/health"
        for group in config["proxy-groups"]:
            group["url"] = health_url
        ai_rule = "DOMAIN-SUFFIX,openai.com,AI"
        assert ai_rule in config["rules"]
        # Domain rules match the request hostname before any IP is considered,
        # so the AI rule keeps the probe on the AI group; the loopback rule
        # stays ahead of the catch-all REJECT so the kernel's own provider
        # pulls (IP destinations) are not rejected.
        config["rules"] = [ai_rule, "IP-CIDR,127.0.0.1/32,DIRECT,no-resolve", "MATCH,REJECT"]
        config["rule-providers"] = {}
        config_path = work / "config.yaml"
        config_path.write_text(yaml.safe_dump(config, allow_unicode=True), encoding="utf-8")

        def publish(*names):
            subscription.fixture_payload = yaml.safe_dump({"proxies": [
                {"name": name, "type": "http", "server": "127.0.0.1",
                 "port": fixed.server_port if name == FIXED else backup.server_port}
                for name in (*names, EXCLUDED, f"{EXCLUDED}-2", *UNMATCHED)
            ]}).encode()

        def start(log):
            with (work / log).open("wb") as output:
                process = subprocess.Popen(
                    [kernel, "-d", str(work), "-f", str(config_path)],
                    stdout=output, stderr=subprocess.STDOUT,
                    creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0),
                )
            stack.callback(stop_kernel, process)
            assert wait_controller(control_port), (work / log).read_text(encoding="utf-8")
            return process

        def api(path, method="GET", payload=None):
            return controller(control_port, path, method, payload, timeout=8)

        def named(name):
            return f"[{SOURCE}] {name}"

        provider_api = f"/providers/proxies/{provider_id}"

        def wait_provider(deadline_s: float = 45.0) -> None:
            end = time.monotonic() + deadline_s
            names = []
            while time.monotonic() < end:
                names = [node["name"] for node in api(provider_api)["proxies"]]
                if names:
                    return
                time.sleep(0.2)
            raise AssertionError(
                f"provider never exposed nodes; kernel log:\n{(work / 'kernel-first.log').read_text(encoding='utf-8', errors='replace')[-2000:]}"
            )

        def read_selection():
            return api("/proxies/AI")["now"]

        def assert_candidates(*expected):
            names = sorted(named(name) for name in (*expected, f"{EXCLUDED}-2"))
            provider_names = sorted(node["name"] for node in api(provider_api)["proxies"])
            assert provider_names == names, provider_names
            assert sorted(api("/proxies/AI-AUTO")["all"]) == names
            assert api("/proxies/AI")["all"][0] == "AI-AUTO"
            assert sorted(api("/proxies/AI")["all"][1:]) == names
            return names

        def record(case, **observed):
            report["checks"].append({"id": case, **observed})
            print(case, json.dumps(observed, ensure_ascii=False), flush=True)

        publish(FIXED, BACKUP)
        process = start("kernel-first.log")
        wait_provider()
        before = assert_candidates(FIXED, BACKUP)
        publish(FIXED, BACKUP, NEW)
        assert api(provider_api, "PUT") is None
        after = assert_candidates(FIXED, BACKUP, NEW)
        record("ac2-filter-and-refresh", before=before, after=after)

        assert read_selection() == "AI-AUTO"
        assert api("/proxies/AI", "PUT", {"name": named(FIXED)}) is None
        pinned = probe(mixed_port)
        assert pinned == {"status": 200, "node": "fixed"}, (
            pinned, (work / "kernel-first.log").read_text(encoding="utf-8")
        )
        fixed.fixture_down = True
        health = api(f"{provider_api}/{quote(named(FIXED))}/healthcheck?" + urlencode({
            "url": health_url, "timeout": 3000,
        }))
        assert "error" in health, health
        failed_probe = probe(mixed_port)
        assert failed_probe["status"] in (None, 502), failed_probe
        assert read_selection() == named(FIXED)
        record("ac4-offline-keeps-pin", now=read_selection(), probe=failed_probe)
        fixed.fixture_down = False

        publish(BACKUP, NEW)
        assert api(provider_api, "PUT") is None
        assert_candidates(BACKUP, NEW)
        assert read_selection() == "AI-AUTO"
        first_probe = automatic = probe(mixed_port)
        started = time.monotonic()
        while automatic != {"status": 200, "node": "backup"} and time.monotonic() - started < 12:
            time.sleep(0.25)
            automatic = probe(mixed_port)
        assert automatic == {"status": 200, "node": "backup"}, automatic
        record("ac4-delete-falls-back-to-own-auto", now=read_selection(), first_probe=first_probe,
               probe=automatic, settle_seconds=round(time.monotonic() - started, 2))

        publish(FIXED, BACKUP, NEW)
        assert api(provider_api, "PUT") is None
        assert_candidates(FIXED, BACKUP, NEW)
        assert read_selection() == named(FIXED)
        returned = probe(mixed_port)
        assert returned == {"status": 200, "node": "fixed"}, returned
        record("ac4-same-name-restores-pin", now=read_selection(), probe=returned)

        stop_kernel(process)
        cache_sha256 = hashlib.sha256((work / provider["path"]).read_bytes()).hexdigest()
        assert (work / "cache.db").stat().st_size > 0
        subscription.fixture_down = True
        start("kernel-restart.log")
        wait_provider()
        unavailable = api(provider_api, "PUT")
        assert "503" in unavailable.get("error", ""), unavailable
        assert_candidates(FIXED, BACKUP, NEW)
        assert read_selection() == named(FIXED)
        restarted = probe(mixed_port)
        assert restarted == {"status": 200, "node": "fixed"}, restarted
        record("ac4-restart-with-provider-cache-and-pin", now=read_selection(), probe=restarted,
               subscription_status=503, provider_cache_sha256=cache_sha256)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--kernel", default=find_kernel())
    parser.add_argument("--json", type=Path, default=REPO / "desktop/evidence/region-selection-report.json")
    args = parser.parse_args()
    if not args.kernel:
        parser.error("Mihomo not found; pass --kernel or set PC_MIHOMO")
    report = {
        "generated_at": datetime.now(timezone.utc).isoformat(timespec="seconds"),
        "kernel": {"version": kernel_version(args.kernel),
                   "sha256": hashlib.sha256(Path(args.kernel).read_bytes()).hexdigest()},
        "checks": [],
    }
    run(args.kernel, report)
    args.json.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

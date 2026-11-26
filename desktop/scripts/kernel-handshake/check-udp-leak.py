#!/usr/bin/env python3
"""Prove UDP never leaks to DIRECT with a real mihomo kernel (#34).

The shared artifact marks every proxy `udp: true`, but a node that only carries
TCP (or a node that is simply down) must still fail the UDP session — dropping
the datagram is acceptable, handing it to DIRECT is not.

The check generates the *shipped* policy through the backend app, rewrites only
the listener ports and the node's server address (to a closed loopback port), and
then sends real datagrams through the kernel's SOCKS5 UDP ASSOCIATE:

  1. `netflix.com:443` (a domain rule of the 流媒体 group) must match that group
     and be sent to the node — never `using DIRECT`;
  2. `203.0.113.7:9999` (no rule matches, not a CN address) must land on the
     final `MATCH,REJECT` — never `using DIRECT`;
  3. `223.5.5.5:53` (a CN address) is the control case: `using DIRECT` here is
     correct and proves the probe can observe a DIRECT landing at all;
  4. the same domain probe is repeated with the node flipped to `udp: false`
     (a genuinely TCP-only node): the kernel must report the UDP attempt as
     routed to the group and fail it, again without a DIRECT fallback.

Every socket is bound to 127.0.0.1 and the destinations are documentation /
public resolver addresses; nothing is sent anywhere the kernel would not send a
user's own traffic. No credentials are written to the report — only synthetic
node names, hashes, counts and the kernel's own log lines.

Usage:
  uv run --project backend python desktop/scripts/kernel-handshake/check-udp-leak.py
"""
from __future__ import annotations

import argparse
import hashlib
import json
import re
import shutil
import socket
import struct
import subprocess
import sys
import tempfile
import time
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

CST = timezone(timedelta(hours=8))
NODE_NAME = "synth-node"


def sha256_text(text: str) -> str:
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def build_config(run_dir: Path) -> str:
    """Generate the shared config through the real app (shipped policy)."""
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
    created = client.post(
        "/api/v1/sources",
        headers=hw(csrf),
        json={"kind": "inline", "name": "自建", "nodes": [{"alias": NODE_NAME, "uri": SYNTH_NODE_URI}]},
    )
    assert created.status_code == 201, created.text
    device = client.post(
        "/api/v1/devices", headers=hw(csrf), json={**VALID_DEVICE, "name": "udp-leak"}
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
    return body.decode("utf-8")


def socks5_udp(mixed_port: int, atyp: int, host: bytes, dport: int, payload: bytes,
               wait: float = 2.0) -> dict:
    """Send one datagram through SOCKS5 UDP ASSOCIATE; report what came back.

    ``host`` is the raw address field without the type byte; a domain (ATYP 3)
    still needs its one-byte length prefix, which is added here.
    """
    tcp = socket.create_connection(("127.0.0.1", mixed_port), timeout=5)
    try:
        tcp.sendall(b"\x05\x01\x00")
        assert tcp.recv(2) == b"\x05\x00", "socks5 greeting refused"
        tcp.sendall(b"\x05\x03\x00\x01" + b"\x00" * 4 + b"\x00\x00")
        reply = tcp.recv(10)
        assert reply[:2] == b"\x05\x00", f"udp associate refused: {reply!r}"
        bnd_ip = socket.inet_ntoa(reply[4:8])
        bnd_port = struct.unpack(">H", reply[8:10])[0]
        if bnd_ip in ("0.0.0.0", ""):
            bnd_ip = "127.0.0.1"
        udp = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        udp.settimeout(wait)
        if atyp == 0x03:
            host = bytes([len(host)]) + host
        packet = b"\x00\x00\x00" + bytes([atyp]) + host + struct.pack(">H", dport) + payload
        udp.sendto(packet, (bnd_ip, bnd_port))
        try:
            data, _ = udp.recvfrom(4096)
            return {"reply_bytes": len(data)}
        except socket.timeout:
            return {"reply_bytes": 0, "timeout": True}
        finally:
            udp.close()
    finally:
        tcp.close()


def provider_file_name(pid: str, url: str) -> str:
    """cn-domain and cn-ip both end in ``cn.yaml``; keep the provider id."""
    return f"{pid}-{url.rsplit('/', 1)[-1]}"


def fetch_provider(url: str, name: str) -> tuple[bytes, str]:
    """Download a rule-set with retries, falling back to the last good copy."""
    cached = Path(tempfile.gettempdir()) / "pc-provider-cache" / name
    last: Exception | None = None
    for attempt in range(4):
        try:
            payload = urllib.request.urlopen(url, timeout=60).read()
        except Exception as exc:  # noqa: BLE001 - retried, then reported
            last = exc
            time.sleep(2 * (attempt + 1))
            continue
        cached.parent.mkdir(parents=True, exist_ok=True)
        cached.write_bytes(payload)
        return payload, "downloaded"
    if cached.is_file():
        print(f"using cached {name} after {last}", file=sys.stderr)
        return cached.read_bytes(), "cache"
    raise last or RuntimeError("download failed")


def run_probe(
    kernel: str,
    config_text: str,
    work: Path,
    udp_capable: bool = True,
    providers_dir: Path | None = None,
) -> dict:
    doc = yaml.safe_load(config_text)
    mixed = free_port()
    controller_port = free_port()
    doc["mixed-port"] = mixed
    doc["external-controller"] = f"127.0.0.1:{controller_port}"
    doc["secret"] = ""
    doc["log-level"] = "info"
    doc["dns"]["listen"] = f"127.0.0.1:{free_port()}"
    dead_port = free_port()
    for proxy in doc["proxies"]:
        proxy["server"] = "127.0.0.1"
        proxy["port"] = dead_port
        proxy["udp"] = udp_capable
    work.mkdir(parents=True, exist_ok=True)
    log_path = work / "kernel.log"
    home = work / "home"
    (home / "providers").mkdir(parents=True, exist_ok=True)
    if providers_dir is not None:
        # The rule-sets ship as remote URLs fetched *through* the proxy group;
        # with a dead node they never load and every RULE-SET rule stops
        # matching, which would make the whole three-state probe meaningless.
        # Serve the very same downloaded payloads from disk instead. mihomo
        # only accepts provider paths inside its own home directory.
        for pid, spec in doc.get("rule-providers", {}).items():
            if spec.get("type") != "http":
                continue
            name = provider_file_name(pid, spec["url"])
            shutil.copyfile(providers_dir / name, home / "providers" / name)
            spec.pop("proxy", None)
            spec.pop("interval", None)
            spec["type"] = "file"
            spec["path"] = str(home / "providers" / name)
    config_path = work / "config.yaml"
    config_path.write_text(yaml.safe_dump(doc, allow_unicode=True, sort_keys=False), encoding="utf-8")
    proc = subprocess.Popen(
        [kernel, "-d", str(home), "-f", str(config_path)],
        stdout=open(log_path, "w", encoding="utf-8"),
        stderr=subprocess.STDOUT,
    )
    try:
        ready = False
        for _ in range(200):
            try:
                with urllib.request.urlopen(
                    f"http://127.0.0.1:{controller_port}/version", timeout=1
                ) as resp:
                    ready = resp.status == 200
            except Exception:
                ready = False
            if ready:
                break
            time.sleep(0.1)
        assert ready, "kernel did not become ready"
        time.sleep(0.5)
        probes = {}
        probes["streaming-domain"] = socks5_udp(
            mixed, 0x03, b"netflix.com", 443, b"\x00" * 40
        )
        probes["unknown-ip"] = socks5_udp(
            mixed, 0x01, socket.inet_aton("203.0.113.7"), 9999, b"\x00" * 40
        )
        probes["cn-ip-control"] = socks5_udp(
            mixed, 0x01, socket.inet_aton("223.5.5.5"), 53,
            b"\x12\x34\x01\x00\x00\x01\x00\x00\x00\x00\x00\x00\x03www\x07example\x03com\x00\x00\x01\x00\x01",
        )
        time.sleep(1.5)
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            proc.kill()
    log = log_path.read_text(encoding="utf-8", errors="replace")
    udp_lines = [line for line in log.splitlines() if "[UDP]" in line]
    return {
        "config_sha256": sha256_text(config_path.read_text(encoding="utf-8")),
        "node_udp_flag": udp_capable,
        "probes": probes,
        "udp_log_lines": [re.sub(r'time="[^"]*" ', "", line) for line in udp_lines],
        "direct_lines": [line for line in udp_lines if "using DIRECT" in line],
    }


def match_line(lines: list[str], needle: str) -> str | None:
    for line in lines:
        if needle in line:
            return line
    return None


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--kernel", default=None, help="path to a mihomo binary (default: autodetect)")
    parser.add_argument(
        "--json",
        default=str(REPO / "desktop" / "evidence" / "udp-leak.json"),
        help="evidence file to write",
    )
    args = parser.parse_args()
    kernel = args.kernel or find_kernel()
    if not kernel or not Path(kernel).is_file():
        print("no mihomo kernel found; pass --kernel or set PC_MIHOMO", file=sys.stderr)
        return 2

    work = Path(tempfile.mkdtemp(prefix="pc-udp-leak-"))
    config_text = build_config(work / "runtime")
    generated = yaml.safe_load(config_text)
    providers_dir = work / "providers"
    providers_dir.mkdir(parents=True, exist_ok=True)
    providers: dict[str, dict] = {}
    for name, spec in generated.get("rule-providers", {}).items():
        name_file = provider_file_name(name, spec["url"])
        try:
            payload, origin = fetch_provider(spec["url"], name_file)
        except Exception as exc:  # noqa: BLE001 - reported, not swallowed
            print(f"cannot download rule-provider {name}: {exc}", file=sys.stderr)
            return 2
        (providers_dir / name_file).write_bytes(payload)
        providers[name] = {
            "file": name_file,
            "url": spec["url"],
            "origin": origin,
            "behavior": spec["behavior"],
            "bytes": len(payload),
            "sha256": hashlib.sha256(payload).hexdigest(),
        }
    report: dict = {
        "generated_at": datetime.now(CST).isoformat(timespec="seconds"),
        "kernel": {
            "path": Path(kernel).name,
            "version": kernel_version(kernel),
            "sha256": hashlib.sha256(Path(kernel).read_bytes()).hexdigest(),
        },
        "generated_config": {
            "sha256": sha256_text(config_text),
            "final_rule": generated["rules"][-1],
            "groups_with_empty_fallback": sum(
                1 for g in generated["proxy-groups"] if g.get("empty-fallback") == "REJECT"
            ),
            "group_count": len(generated["proxy-groups"]),
            "proxies_with_udp_true": sum(1 for p in generated["proxies"] if p.get("udp") is True),
            "proxy_count": len(generated["proxies"]),
            "rule_providers": providers,
        },
        "runs": [],
        "checks": [],
    }
    failures: list[str] = []

    def record(cid: str, ok: bool, detail) -> None:
        report["checks"].append({"id": cid, "ok": ok, "detail": detail})
        if not ok:
            failures.append(cid)
        print(f"[{'ok' if ok else 'FAIL'}] {cid}: {detail}")

    shipped = run_probe(kernel, config_text, work / "udp-on", providers_dir=providers_dir)
    report["runs"].append({"node": "udp: true (as shipped)", **shipped})
    lines = shipped["udp_log_lines"]
    streaming = match_line(lines, "netflix.com")
    unknown = match_line(lines, "203.0.113.7")
    control = match_line(lines, "223.5.5.5")
    record(
        "streaming-udp-goes-to-group",
        bool(streaming) and "STREAMING" in streaming and "using DIRECT" not in streaming,
        streaming or "no [UDP] line for netflix.com",
    )
    record(
        "unknown-udp-lands-on-reject",
        bool(unknown) and "using REJECT" in unknown and "using DIRECT" not in unknown,
        unknown or "no [UDP] line for 203.0.113.7",
    )
    record(
        "cn-udp-control-lands-direct",
        bool(control) and "using DIRECT" in control,
        control or "no [UDP] line for 223.5.5.5",
    )
    stray = [line for line in shipped["direct_lines"] if "223.5.5.5" not in line]
    record(
        "no-udp-line-uses-direct-except-cn",
        not stray,
        stray or "only the 223.5.5.5 control probe went DIRECT",
    )

    tcp_only = run_probe(
        kernel, config_text, work / "udp-off", udp_capable=False, providers_dir=providers_dir
    )
    report["runs"].append({"node": "udp: false (TCP-only node)", **tcp_only})
    lines = tcp_only["udp_log_lines"]
    attempt = match_line(lines, "netflix.com")
    # Either the kernel sends the datagram to the group and the node fails it,
    # or it drops the flow; both are fine. Handing it to DIRECT is not.
    stray = [line for line in tcp_only["direct_lines"] if "223.5.5.5" not in line]
    record(
        "tcp-only-node-udp-never-direct",
        bool(attempt)
        and "using DIRECT" not in attempt
        and not stray,
        attempt or "no [UDP] line for netflix.com",
    )
    reject_attempt = match_line(lines, "203.0.113.7")
    record(
        "tcp-only-node-unknown-udp-lands-on-reject",
        bool(reject_attempt) and "using REJECT" in reject_attempt,
        reject_attempt or "no [UDP] line for 203.0.113.7",
    )

    report["ok"] = not failures
    report["failures"] = failures
    out = Path(args.json)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(f"evidence written to {out}")
    return 0 if not failures else 1


if __name__ == "__main__":
    raise SystemExit(main())

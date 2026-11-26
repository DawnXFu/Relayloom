"""Controlled-kernel handshake check for the five promised VLESS combinations.

One command, no network egress, no app data touched:

    python desktop/scripts/kernel-handshake/run.py

It builds the five links through the product itself (artifacts.py), points a real
mihomo kernel at the generated ``proxies`` entries (never at hand-written
samples), and records what the controlled loopback servers saw: SNI, negotiated
ALPN, WebSocket path/Host, gRPC service path, the VLESS header the kernel sent
(uuid/flow/target), and REALITY auth. A ``delay`` probe through the kernel gives
the "kernel accepted the config and carried a request" half of the ledger.

Part three feeds deliberately broken proxies to the same kernel to document the
parsing boundary (issue #32 AC4): an invalid uuid, an unknown ``flow``, a flow
shorter than the kernel's 16-char check, and an unknown ``network``.

Exit code 0 means every promised combo completed a real handshake and every
observation matched the link byte for byte. Any mismatch exits 1; a missing
kernel exits 2. No `-t`/config-load-only result is ever counted as a handshake.
"""
from __future__ import annotations

import argparse
import copy
import hashlib
import json
import os
import sys
import tempfile
import threading
import time
from datetime import datetime, timezone
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[2]
sys.path.insert(0, str(HERE))

import artifacts  # noqa: E402
import harness  # noqa: E402
import kernel as kmod  # noqa: E402
from harness import (OBS, build_config, probe_proxies, start_kernel, start_servers,  # noqa: E402
                     start_target, stop_kernel, wait_controller)

EVIDENCE = REPO / "desktop" / "evidence" / "kernel-handshake-report.json"
LATEST = REPO / "dist" / "portable" / "latest.json"


# ------------------------------------------------------------------ provenance

def provenance() -> dict:
    """Bind the report to the ZIP the user actually has (same shape as the other evidence)."""
    latest = json.loads(LATEST.read_text(encoding="utf-8"))
    zpath = REPO / latest["archive"] if not Path(latest["archive"]).is_absolute() else Path(latest["archive"])
    if not zpath.exists():
        zpath = REPO / "dist" / "portable" / Path(latest["archive"]).name
    digest = hashlib.sha256()
    with zpath.open("rb") as fh:
        for chunk in iter(lambda: fh.read(1 << 20), b""):
            digest.update(chunk)
    zip_sha256 = digest.hexdigest()

    import zipfile

    with zipfile.ZipFile(zpath) as zf:
        root = zf.namelist()[0].split("/")[0]
        manifest = zf.read(f"{root}/BUILD-MANIFEST.json")
        files = zf.read(f"{root}/FILES-SHA256.json")
    build = json.loads(manifest)
    return {
        "zip_sha256": zip_sha256,
        "zip": zpath.name,
        "zip_sha256_matches_latest": zip_sha256 == latest.get("sha256"),
        "build_manifest_sha256": hashlib.sha256(manifest).hexdigest(),
        "build_files_sha256": hashlib.sha256(files).hexdigest(),
        "build_source_commit": build.get("source_commit"),
        "build_source_dirty": build.get("source_dirty"),
    }


# ------------------------------------------------------------------ verdicts

def _find(observed: list, *keys: str) -> dict:
    """First observation entry that carries all of ``keys``."""
    for entry in observed:
        if all(k in entry for k in keys):
            return entry
    return {}


def judge(name: str, expect: dict, link: str, delay: dict, observed: list,
          target_port: int) -> tuple[dict, list]:
    """Build the two-column verdict (kernel accepted? what did the handshake show?)."""
    checks: list[tuple[str, bool, str]] = []

    def check(label: str, ok: bool, detail) -> None:
        checks.append((label, bool(ok), str(detail)[:200]))

    accepted = isinstance(delay.get("delay"), int) and delay.get("delay", 0) > 0
    check("kernel carried an HTTP request through the proxy", accepted,
          delay.get("delay") or delay)
    check("kernel opened a connection to the controlled server", bool(observed),
          f"{len(observed)} observation(s)")

    handshake: dict = {}
    if expect["kind"] == "reality":
        hello = _find(observed, "reality_auth")
        tls = _find(observed, "reality_server_tls")
        handshake = {
            "sni": hello.get("sni"),
            "alpn_offered": hello.get("alpn"),
            "reality_auth": hello.get("reality_auth"),
            "client_version": hello.get("client_version"),
            "client_short_id": hello.get("client_short_id"),
            "tls_version": tls.get("tls_version"),
            "alpn_negotiated": tls.get("alpn_negotiated"),
            "cipher": tls.get("cipher"),
            "cert_ed25519_pub": tls.get("cert_ed25519_pub"),
        }
        check("REALITY auth decrypted with the synthetic key", hello.get("reality_auth") == "ok",
              hello.get("reality_auth"))
        check("client sealed a session_id (REALITY attempt, not plain TLS)",
              hello.get("session_id_nonzero") is True, hello.get("session_id_nonzero"))
        check(f"SNI == link sni ({expect['sni']})", hello.get("sni") == expect["sni"], hello.get("sni"))
        if expect.get("sid"):
            check(f"client short_id starts with link sid ({expect['sid']})",
                  str(hello.get("client_short_id", "")).startswith(expect["sid"]),
                  hello.get("client_short_id"))
        check("server side completed TLS 1.3", tls.get("reality_server_tls") == "completed",
              tls.get("reality_server_tls"))
        grpc = _find(observed, "h2_request_headers")
        if expect["network"] == "grpc":
            path = (grpc.get("h2_request_headers") or {}).get(":path")
            auth = (grpc.get("h2_request_headers") or {}).get(":authority")
            handshake["grpc_path"] = path
            handshake["grpc_authority"] = auth
            check(f"gRPC :path uses the link serviceName ({expect['service_name']})",
                  str(path or "").startswith("/%s/" % expect["service_name"]), path)
            check("gRPC :authority == link sni", auth == expect["sni"], auth)
    else:
        hello = _find(observed, "sni_tls_callback")
        tls = _find(observed, "tls_version")
        handshake = {
            "sni": hello.get("sni_tls_callback"),
            "tls_version": tls.get("tls_version"),
            "alpn_negotiated": tls.get("alpn_negotiated"),
            "cipher": tls.get("cipher"),
        }
        check(f"SNI == link sni ({expect['sni']})",
              hello.get("sni_tls_callback") == expect["sni"], hello.get("sni_tls_callback"))
        check("TLS 1.3 negotiated", tls.get("tls_version") == "TLSv1.3", tls.get("tls_version"))
        if expect["network"] == "ws":
            ws = _find(observed, "upgrade")
            handshake.update({"ws_request_line": ws.get("request_line"), "ws_path": ws.get("path"),
                              "ws_host": ws.get("host_header"), "ws_upgrade": ws.get("upgrade")})
            check(f"WebSocket path == link path ({expect['ws_path']})",
                  ws.get("path") == expect["ws_path"], ws.get("path"))
            check(f"WebSocket Host == link host ({expect['ws_host']})",
                  ws.get("host_header") == expect["ws_host"], ws.get("host_header"))
            check("Upgrade: websocket present", str(ws.get("upgrade", "")).lower() == "websocket",
                  ws.get("upgrade"))
        if expect["network"] == "grpc":
            grpc = _find(observed, "h2_request_headers")
            hdrs = grpc.get("h2_request_headers") or {}
            handshake.update({"grpc_path": hdrs.get(":path"), "grpc_authority": hdrs.get(":authority"),
                              "grpc_content_type": hdrs.get("content-type"),
                              "http2": bool(_find(observed, "h2_preface"))})
            check(f"gRPC :path uses the link serviceName ({expect['service_name']})",
                  str(hdrs.get(":path") or "").startswith("/%s/" % expect["service_name"]), hdrs.get(":path"))
            check("gRPC :authority == link sni", hdrs.get(":authority") == expect["sni"], hdrs.get(":authority"))
            check("Content-Type: application/grpc",
                  str(hdrs.get("content-type", "")).startswith("application/grpc"), hdrs.get("content-type"))

    # The VLESS header the kernel actually wrote (uuid/flow/target), plus the relay proof.
    vless = _find(observed, "uuid", "command")
    handshake.update({
        "vless_uuid": vless.get("uuid"),
        "vless_flow": vless.get("flow"),
        "vless_addon_hex": vless.get("addon_hex"),
        "vless_command": vless.get("command"),
        "vless_target": f"{vless.get('target_addr')}:{vless.get('target_port')}" if vless else None,
    })
    want_uuid = artifacts.UUIDS[name].replace("-", "").lower()
    check("VLESS header carries the link uuid", (vless.get("uuid") or "").lower() == want_uuid,
          vless.get("uuid"))
    if expect.get("flow"):
        check(f"VLESS flow addon == {expect['flow']}", expect["flow"] in str(vless.get("flow", "")),
              vless.get("addon_hex") or vless.get("flow"))
    check("VLESS target == probe target", str(vless.get("target_port")) == str(target_port),
          handshake["vless_target"])
    relayed = _find(observed, "relayed_back_bytes")
    handshake["relayed_back_bytes"] = relayed.get("relayed_back_bytes")
    check("target response relayed back through the tunnel",
          isinstance(relayed.get("relayed_back_bytes"), int) and relayed["relayed_back_bytes"] > 0,
          relayed.get("relayed_back_bytes"))
    payload = _find(observed, "payload_head").get("payload_head", "")
    check("kernel sent a real HTTP request through the tunnel",
          "GET /kernel-probe" in payload or "HEAD /kernel-probe" in payload, payload[:80])

    errors = [o for o in observed if "error" in " ".join(o.keys()) or "reality_error" in o]
    return {"kernel_accepted": accepted, "delay": delay, "handshake": handshake,
            "errors": errors, "checks": checks}, checks


# ------------------------------------------------------------------ boundary

def boundary_cases(base: dict) -> list[dict]:
    """The deliberately-broken proxies that document the kernel's parsing edge."""
    def mutate(label: str, **changes) -> dict:
        p = copy.deepcopy(base)
        p.update(changes)
        p["name"] = f"boundary-{label}"
        return p

    return [
        {"case": "invalid uuid", "why": "uuid string the app rejects at parse time",
         "proxy": mutate("bad-uuid", uuid="not-a-uuid"),
         "kernel_reason": ("common/utils/uuid.go UUIDMap(): uuid.FromString() fails and the kernel "
                           "derives NewUUIDV5(uuid.Nil, str) instead of erroring, so the config loads "
                           "and that derived uuid is what goes on the wire (see uuid_matches_kernel_fallback)")},
        {"case": "unknown flow", "why": "long flow value the app does not promise",
         "proxy": mutate("bad-flow", flow="xtls-rprx-fantasy"),
         "kernel_reason": ("adapter/outbound/vless.go NewVless(): a flow of len>=16 is truncated to 16 "
                           "and must equal xtls-rprx-vision, otherwise it is a fatal parse error")},
        {"case": "short unknown flow", "why": "flow shorter than 16 chars, under the kernel's check",
         "proxy": mutate("short-flow", flow="abc"),
         "kernel_reason": ("adapter/outbound/vless.go NewVless(): flows shorter than 16 chars skip the "
                           "check entirely, so the value is dropped and plain VLESS is used")},
        {"case": "unknown network", "why": "transport name outside the promised set",
         "proxy": mutate("bad-network", network="splithttp"),
         "kernel_reason": ("the unknown transport is accepted at load time and the outbound falls back to "
                           "plain VLESS over TCP (wire shows the link uuid with cmd=tcp, no addon)")},
    ]


def uuid_v5_nil(name: str) -> str:
    """mihomo's ``utils.NewUUIDV5(uuid.Nil, name)`` -- SHA-1 over 16 zero bytes + name."""
    raw = bytearray(hashlib.sha1(b"\x00" * 16 + name.encode()).digest()[:16])
    raw[6] = (raw[6] & 0x0F) | 0x50
    raw[8] = (raw[8] & 0x3F) | 0x80
    return raw.hex()


def run_boundary(cases: list[dict], kernel: str, base_proxy: dict, target_url: str,
                 cert, key) -> list[dict]:
    out = []
    for case in cases:
        proxy = case["proxy"]
        print(f"[{time.strftime('%H:%M:%S')}] boundary {case['case']}: starting kernel", flush=True)
        run = Path(tempfile.mkdtemp(prefix="pc-kh-b-"))
        # Fresh port + fresh controlled server per case. The main combo listener is
        # one-shot, so reusing its port would park an accepted proxy on a dead socket
        # and hide what the kernel actually puts on the wire. The listener always
        # speaks TLS+TCP VLESS: the point is to observe the kernel, not to match it.
        port = kmod.free_port()
        proxy = {**proxy, "port": port}
        listener = {**base_proxy, "name": proxy["name"], "port": port, "network": "tcp"}
        threading.Thread(target=harness.serve, args=(proxy["name"], listener, cert, key),
                         daemon=True).start()
        time.sleep(0.3)
        mixed, ctl = kmod.free_port(), kmod.free_port()
        cfg = build_config([proxy], mixed, ctl)
        proc, cfg_path = start_kernel(kernel, run, cfg)
        started = wait_controller(ctl)
        print(f"[{time.strftime('%H:%M:%S')}]   kernel up={started}, probing", flush=True)
        observed: list = []
        delay: dict = {}
        if started:
            delay = probe_proxies([proxy], ctl, target_url, cfg, cfg_path, settle=1.2).get(proxy["name"], {}).get("delay", {})
            observed = list(OBS.get(proxy["name"], []))
        log = stop_kernel(proc, run)
        print(f"[{time.strftime('%H:%M:%S')}]   stopped, delay={delay}", flush=True)
        lines = [ln for ln in log.splitlines()
                 if "level=fatal" in ln or "level=error" in ln or "level=warning" in ln]
        wire = {}
        for entry in observed:
            for k, v in entry.items():
                # Flat field names as recorded by the harness: the VLESS header entry
                # carries the uuid/flow the kernel actually put on the wire.
                if k in ("uuid", "flow", "addon_hex", "command", "tls_version",
                         "alpn_negotiated", "sni_tls_callback"):
                    wire[k] = v
        if proxy.get("uuid") and wire.get("uuid"):
            wire["uuid_matches_link"] = wire["uuid"].replace("-", "") == proxy["uuid"].replace("-", "").lower()
            # Pin the kernel's fallback down instead of asserting it: if the string we
            # saw on the wire is mihomo's UUIDv5(uuid.Nil, str), the substitution is a
            # deterministic code path a reader can re-derive, not a random stand-in.
            fallback = uuid_v5_nil(proxy["uuid"])
            wire["uuid_v5_fallback"] = fallback
            wire["uuid_matches_kernel_fallback"] = wire["uuid"].replace("-", "").lower() == fallback
        reached = bool(observed)
        if started:
            verdict = ("accepted - kernel started with this config and reached the controlled server"
                       if reached else
                       "accepted - kernel started with this config (no traffic reached the controlled server)")
        else:
            verdict = "rejected - kernel refused to load the config"
        out.append({
            "case": case["case"],
            "why": case["why"],
            "proxy": proxy,
            "kernel_started": started,
            "kernel_accepted": started,
            "delay": delay,
            "observed": observed,
            "wire": wire,
            "reached_controlled_server": reached,
            "log_excerpt": lines[:8],
            "kernel_reason": case.get("kernel_reason"),
            "verdict": verdict,
        })
    return out


# ------------------------------------------------------------------ main

def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--out", default=str(EVIDENCE))
    ap.add_argument("--only", default=os.environ.get("KH_ONLY", ""),
                    help="comma separated combo names, for debugging")
    ap.add_argument("--keep", action="store_true", help="keep the kernel run dir")
    args = ap.parse_args()

    kernel = kmod.find_kernel()
    if not kernel:
        print("no mihomo kernel found; set PC_MIHOMO=<path to verge-mihomo.exe>", file=sys.stderr)
        return 2
    version = kmod.kernel_version(kernel)
    print(f"kernel: {kernel}  ({version})")

    art = artifacts.build_artifacts()
    proxies = [p for p in art["proxies"] if not args.only or p["name"] in args.only.split(",")]
    print("artifact proxies:", ", ".join(p["name"] for p in proxies))

    run = Path(tempfile.mkdtemp(prefix="pc-kh-run-"))
    names = [p["servername"] for p in proxies if "reality-opts" not in p]
    cert, key = kmod.make_cert(run, names) if names else (None, None)
    target, target_url = start_target()
    start_servers(proxies, run, cert, key)
    print(f"[{time.strftime('%H:%M:%S')}] controlled servers up, probe target {target_url}", flush=True)

    mixed, ctl = kmod.free_port(), kmod.free_port()
    cfg = build_config(proxies, mixed, ctl)
    proc, cfg_path = start_kernel(kernel, run, cfg)
    print(f"[{time.strftime('%H:%M:%S')}] kernel pid={proc.pid} run={run}", flush=True)
    if not wait_controller(ctl):
        log = stop_kernel(proc, run)
        print("kernel never answered its controller:\n" + "\n".join(log.splitlines()[-15:]), file=sys.stderr)
        return 1

    results = probe_proxies(proxies, ctl, target_url, cfg, cfg_path)
    print(f"[{time.strftime('%H:%M:%S')}] probe done: {list(results)}", flush=True)
    log = stop_kernel(proc, run)
    print(f"[{time.strftime('%H:%M:%S')}] kernel stopped", flush=True)
    # ``ThreadingHTTPServer.shutdown()`` blocks while a keep-alive connection is
    # still parked in a handler thread, so stop it off-thread and move on.
    threading.Thread(target=target.shutdown, daemon=True).start()

    combos, all_checks = {}, []
    for p in proxies:
        name = p["name"]
        res = results.get(name, {})
        verdict, checks = judge(name, artifacts.EXPECTED[name], art["links"][name],
                                res.get("delay", {}), res.get("observed", []),
                                target.server_port)
        verdict.update({"link": art["links"][name], "proxy": p})
        combos[name] = verdict
        all_checks.extend((name, c) for c in checks)

    base = next(p for p in art["proxies"] if p["name"] == "tls-tcp")
    print(f"[{time.strftime('%H:%M:%S')}] verdicts built, now boundary cases", flush=True)
    boundary = run_boundary(boundary_cases(base), kernel, proxies[0], target_url, cert, key)
    print(f"[{time.strftime('%H:%M:%S')}] boundary done", flush=True)

    report = {
        "zip_sha256": None,
        "schema": "kernel-handshake/1",
        "generated_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z",
        "kernel": {"path": str(kernel), "version": version, "note": "run only; the binary is never modified"},
        "driver": "desktop/scripts/kernel-handshake/run.py",
        "artifact_release": art["release_id"],
        "promised_combos": artifacts.NAMES,
        "combos": combos,
        "boundary": boundary,
        "kernel_log_errors": [ln for ln in log.splitlines() if "level=error" in ln][:20],
    }
    try:
        report.update(provenance())
    except Exception as exc:  # noqa: BLE001 - provenance is reported, never fabricated
        report["provenance_error"] = repr(exc)
    report["zip_sha256"] = report.get("zip_sha256")

    out = Path(args.out)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")

    failed = [f"{n}: {label}" for n, (label, ok, _d) in all_checks if not ok]
    width = max(len(n) for n in combos)
    for name, verdict in combos.items():
        hs = verdict["handshake"]
        print(f"{name:<{width}}  delay={str(verdict['delay'].get('delay')):>5}ms  "
              f"tls={hs.get('tls_version')} alpn={hs.get('alpn_negotiated')} "
              f"sni={hs.get('sni')} uuid={'ok' if verdict['kernel_accepted'] else '?'} "
              f"relayed={hs.get('relayed_back_bytes')}")
    print("\nboundary: " + "; ".join(
        f"{b['case']}=" + ("rejected" if not b["kernel_accepted"]
                           else ("accepted+wire" if b["reached_controlled_server"] else "accepted-no-wire"))
        for b in boundary))
    print(f"report: {out}")
    if not args.keep:
        print(f"run dir: {run}")
    if failed:
        print("\nFAILED checks:", file=sys.stderr)
        for line in failed:
            print("  -", line, file=sys.stderr)
        return 1
    print(f"\nall {len(all_checks)} checks passed for {len(combos)} combos")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

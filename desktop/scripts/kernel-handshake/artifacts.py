"""Build the five promised VLESS combos through the product and read them back.

The check must not invent its own samples: every proxy handed to the kernel is
read out of a real ``mihomo_yaml`` artifact produced by the running app, so what
the kernel is asked to swallow is exactly what the product emits.

The app is driven through its own API (TestClient + CSRF handshake) with a
throwaway run dir; nothing under ``%LOCALAPPDATA%\\ProxyConverterStack\\data`` is
touched and no HTTP listener is opened.
"""
from __future__ import annotations

import json
import socket
import sys
import tempfile
import uuid
from pathlib import Path

REPO = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(REPO / "backend" / "src"))
sys.path.insert(0, str(REPO / "backend" / "tests"))

import yaml  # noqa: E402
from fastapi.testclient import TestClient  # noqa: E402

from proxy_converter.web.app import create_app  # noqa: E402
from proxy_converter.web.settings import Settings  # noqa: E402
from test_devices import create_device, nodes_write, save  # noqa: E402
from test_generation import gen_body, get_release, post_gen, wait_task  # noqa: E402

ORIGIN = "http://127.0.0.1:17681"
CONTRACT = REPO / "contracts" / "openapi.yaml"
HW = {"Origin": ORIGIN}

NAMES = ["reality-tcp", "reality-grpc", "tls-tcp", "tls-ws", "tls-grpc"]

# The REALITY public key in the synthetic links is minted by this check's own
# server side (reality.py), so a completed REALITY auth proves the kernel really
# ran the protocol instead of merely loading the config.
KEYFILE = Path(__file__).resolve().parent / "reality_key.json"
PBK = json.loads(KEYFILE.read_text(encoding="utf-8"))["pub_pbk"] if KEYFILE.exists() else None

UUIDS = {
    "reality-tcp": "21111111-2222-3333-4444-555555555555",
    "reality-grpc": "31111111-2222-3333-4444-555555555555",
    "tls-tcp": "51111111-2222-3333-4444-555555555555",
    "tls-ws": "71111111-2222-3333-4444-555555555555",
    "tls-grpc": "a1111111-2222-3333-4444-555555555555",
}

# The field-level expectations the report checks the kernel's behaviour against.
EXPECTED = {
    "reality-tcp": {"kind": "reality", "network": "tcp", "flow": "xtls-rprx-vision",
                    "sni": "reality-tcp.synthetic.invalid", "sid": "ab"},
    "reality-grpc": {"kind": "reality", "network": "grpc",
                     "sni": "reality-grpc.synthetic.invalid", "sid": "cd",
                     "service_name": "synth-reality-grpc"},
    "tls-tcp": {"kind": "tls", "network": "tcp", "sni": "tls-tcp.synthetic.invalid"},
    "tls-ws": {"kind": "tls", "network": "ws", "sni": "tls-ws.synthetic.invalid",
               "ws_path": "/synth-ws", "ws_host": "ws-host.synthetic.invalid"},
    "tls-grpc": {"kind": "tls", "network": "grpc", "sni": "tls-grpc.synthetic.invalid",
                 "service_name": "synth-tls-grpc"},
}


def free_port() -> int:
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def link(name: str, port: int) -> str:
    uid = UUIDS[name]
    if name == "reality-tcp":
        q = ("security=reality&flow=xtls-rprx-vision&type=tcp"
             f"&sni={EXPECTED[name]['sni']}&pbk={PBK}&sid=ab&fp=firefox")
    elif name == "reality-grpc":
        q = (f"security=reality&type=grpc&sni={EXPECTED[name]['sni']}"
             f"&pbk={PBK}&sid=cd&serviceName=synth-reality-grpc&fp=firefox")
    elif name == "tls-tcp":
        q = f"security=tls&type=tcp&sni={EXPECTED[name]['sni']}&fp=firefox&allowInsecure=1"
    elif name == "tls-ws":
        q = (f"security=tls&type=ws&sni={EXPECTED[name]['sni']}"
             "&path=%2Fsynth-ws&host=ws-host.synthetic.invalid&allowInsecure=1")
    else:
        q = f"security=tls&type=grpc&sni={EXPECTED[name]['sni']}&serviceName=synth-tls-grpc&allowInsecure=1"
    return f"vless://{uid}@127.0.0.1:{port}?{q}#{name}"


def build_artifacts(ports: dict[str, int] | None = None) -> dict:
    """Create one device per combo, generate, and read the proxies back out of the artifact."""
    ports = ports or {name: free_port() for name in NAMES}
    links = {name: link(name, ports[name]) for name in NAMES}
    run_dir = Path(tempfile.mkdtemp(prefix="pc-kh-app-"))
    app = create_app(
        Settings(
            allowed_origin=ORIGIN,
            allowed_hosts=("testserver", "127.0.0.1"),
            contract_path=str(CONTRACT),
            run_dir=str(run_dir),
        )
    )
    client = TestClient(app)
    csrf = client.get("/api/v1/session", headers=HW).json()["data"]["csrf_token"]

    devices = []
    for name in NAMES:
        dev = create_device(client, csrf, {"name": name, "platform": "windows"})
        resp = save(client, csrf, dev["id"],
                    nodes_write(dev["revision"], [{"alias": name, "uri": links[name]}]))
        if resp.status_code != 200:
            raise RuntimeError(f"{name}: link rejected by the app: {resp.status_code} {resp.text[:300]}")
        devices.append(resp.json()["data"])

    task = post_gen(client, csrf, gen_body(devices))
    if task.status_code != 202:
        raise RuntimeError(f"generation not accepted: {task.status_code} {task.text[:300]}")
    done = wait_task(client, task.json()["data"]["id"])
    if done["state"] != "succeeded":
        raise RuntimeError(f"generation did not succeed: {done}")
    release = get_release(client, done["release_id"])

    proxies = []
    for art in release["artifacts"]:
        if art["kind"] != "mihomo_yaml":
            continue
        body = client.get(f"/api/v1/releases/{release['id']}/artifacts/{art['id']}", headers=HW)
        proxies.extend(yaml.safe_load(body.content)["proxies"])

    try:
        app.state.workspace.close()
    except Exception:  # noqa: BLE001 - best effort cleanup of a throwaway run dir
        pass

    got = {p["name"] for p in proxies}
    missing = [n for n in NAMES if n not in got]
    if missing:
        raise RuntimeError(f"artifact is missing promised combos: {missing} (got {sorted(got)})")
    return {
        "release_id": release["id"],
        "run_dir": str(run_dir),
        "ports": ports,
        "links": links,
        "expected": EXPECTED,
        "proxies": proxies,
    }

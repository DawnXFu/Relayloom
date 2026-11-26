"""VLESS transport matrix (#32): TLS/REALITY × TCP/WS/gRPC import + emit.

Every fixture here is synthetic. Tests go through the HTTP seam and then read
the generated mihomo YAML back, so "imported without loss" is verified on the
artifact — not on the parser's own return value.

The matrix:
  reality + tcp   → flow=xtls-rprx-vision required
  reality + grpc  → flow absent/empty
  tls     + tcp   → flow absent/none/vision
  tls     + ws    → flow absent/none
  tls     + grpc  → flow absent/none
Anything else is a 422 with a field diagnostic.
"""
from __future__ import annotations

from urllib.parse import quote

import pytest
import yaml

from conftest import (
    DESKTOP_TYPES_PATH,
    SYNTH_PBK,
    SYNTH_UUID,
    h,
    hw,
)
from test_generation import (
    source_with_nodes,
    gen_body,
    get_version,
    post_gen,
    wait_task,
)


def uri(
    uid: str,
    *,
    host: str = "node.example.invalid",
    port: int = 443,
    params: list[tuple[str, str]],
) -> str:
    """Build a vless:// URI with percent-encoded values."""
    query = "&".join(f"{k}={quote(v, safe='')}" for k, v in params)
    return f"vless://{uid}@{host}:{port}?{query}"


# Distinct synthetic UUIDs per link (identity is uuid|host|port).
U_REALITY_TCP = "21111111-2222-3333-4444-555555555555"
U_REALITY_GRPC_1 = "31111111-2222-3333-4444-555555555555"
U_REALITY_GRPC_2 = "41111111-2222-3333-4444-555555555555"
U_TLS_TCP = "51111111-2222-3333-4444-555555555555"
U_TLS_TCP_VISION = "61111111-2222-3333-4444-555555555555"
U_TLS_WS_1 = "71111111-2222-3333-4444-555555555555"
U_TLS_WS_2 = "81111111-2222-3333-4444-555555555555"
U_TLS_WS_3 = "91111111-2222-3333-4444-555555555555"
U_TLS_GRPC_1 = "a1111111-2222-3333-4444-555555555555"
U_TLS_GRPC_2 = "b1111111-2222-3333-4444-555555555555"


# (id, uri, expected proxy shape)
CASES = [
    pytest.param(
        uri(
            U_REALITY_TCP,
            host="tcp.example.invalid",
            params=[
                ("security", "reality"),
                ("flow", "xtls-rprx-vision"),
                ("type", "tcp"),
                ("sni", "cdn.example.invalid"),
                ("pbk", SYNTH_PBK),
                ("sid", "ab"),
                ("fp", "chrome"),
                ("alpn", "h2,http/1.1"),
            ],
        ),
        {
            "network": "tcp",
            "security": "reality",
            "sni": "cdn.example.invalid",
            "flow": "xtls-rprx-vision",
            "alpn": ["h2", "http/1.1"],
            "reality": {"public-key": SYNTH_PBK, "short-id": "ab"},
            "ws": None,
            "grpc": None,
            "skip": False,
        },
        id="reality-tcp-vision",
    ),
    pytest.param(
        uri(
            U_REALITY_GRPC_1,
            host="rgrpc1.example.invalid",
            params=[
                ("security", "reality"),
                ("type", "grpc"),
                ("sni", "cdn.example.invalid"),
                ("pbk", SYNTH_PBK),
                ("sid", "cd"),
                ("serviceName", "reality-grpc"),
            ],
        ),
        {
            "network": "grpc",
            "security": "reality",
            "sni": "cdn.example.invalid",
            "flow": None,
            "alpn": None,
            "reality": {"public-key": SYNTH_PBK, "short-id": "cd"},
            "ws": None,
            "grpc": "reality-grpc",
            "skip": False,
        },
        id="reality-grpc",
    ),
    pytest.param(
        uri(
            U_REALITY_GRPC_2,
            host="rgrpc2.example.invalid",
            params=[
                ("security", "reality"),
                ("type", "grpc"),
                ("flow", ""),
                ("sni", "edge.example.invalid"),
                ("pbk", SYNTH_PBK),
                ("serviceName", "reality-grpc-2"),
            ],
        ),
        {
            "network": "grpc",
            "security": "reality",
            "sni": "edge.example.invalid",
            "flow": None,
            "alpn": None,
            "reality": {"public-key": SYNTH_PBK},
            "ws": None,
            "grpc": "reality-grpc-2",
            "skip": False,
        },
        id="reality-grpc-empty-flow",
    ),
    pytest.param(
        uri(
            U_TLS_TCP,
            host="tlstcp.example.invalid",
            params=[
                ("security", "tls"),
                ("type", "tcp"),
                ("sni", "tls.example.invalid"),
                ("fp", "firefox"),
                ("alpn", "h2"),
            ],
        ),
        {
            "network": "tcp",
            "security": "tls",
            "sni": "tls.example.invalid",
            "flow": None,
            "alpn": ["h2"],
            "reality": None,
            "ws": None,
            "grpc": None,
            "skip": False,
        },
        id="tls-tcp",
    ),
    pytest.param(
        uri(
            U_TLS_TCP_VISION,
            host="tlstcpv.example.invalid",
            params=[
                ("security", "tls"),
                ("type", "tcp"),
                ("flow", "xtls-rprx-vision"),
                ("sni", "vision.example.invalid"),
            ],
        ),
        {
            "network": "tcp",
            "security": "tls",
            "sni": "vision.example.invalid",
            "flow": "xtls-rprx-vision",
            "alpn": None,
            "reality": None,
            "ws": None,
            "grpc": None,
            "skip": False,
        },
        id="tls-tcp-vision",
    ),
    pytest.param(
        uri(
            U_TLS_WS_1,
            host="ws1.example.invalid",
            params=[
                ("security", "tls"),
                ("type", "ws"),
                ("sni", "ws1.example.invalid"),
                ("path", "/ws"),
                ("host", "cdn.example.invalid"),
                ("alpn", "h2,http/1.1"),
            ],
        ),
        {
            "network": "ws",
            "security": "tls",
            "sni": "ws1.example.invalid",
            "flow": None,
            "alpn": ["h2", "http/1.1"],
            "reality": None,
            "ws": {"path": "/ws", "headers": {"Host": "cdn.example.invalid"}},
            "grpc": None,
            "skip": False,
        },
        id="tls-ws-with-host",
    ),
    pytest.param(
        uri(
            U_TLS_WS_2,
            host="ws2.example.invalid",
            params=[
                ("security", "tls"),
                ("type", "ws"),
                ("sni", "ws2.example.invalid"),
                ("path", "/ws?ed=2048"),
                ("fp", "safari"),
            ],
        ),
        {
            "network": "ws",
            "security": "tls",
            "sni": "ws2.example.invalid",
            "flow": None,
            "alpn": None,
            "reality": None,
            "ws": {"path": "/ws?ed=2048"},
            "grpc": None,
            "skip": False,
        },
        id="tls-ws-without-host",
    ),
    pytest.param(
        uri(
            U_TLS_WS_3,
            host="ws3.example.invalid",
            params=[
                ("security", "tls"),
                ("type", "ws"),
                ("flow", "none"),
                ("sni", "ws3.example.invalid"),
                ("path", "/"),
                ("allowInsecure", "1"),
            ],
        ),
        {
            "network": "ws",
            "security": "tls",
            "sni": "ws3.example.invalid",
            "flow": None,
            "alpn": None,
            "reality": None,
            "ws": {"path": "/"},
            "grpc": None,
            "skip": True,
        },
        id="tls-ws-insecure-flow-none",
    ),
    pytest.param(
        uri(
            U_TLS_GRPC_1,
            host="grpc1.example.invalid",
            params=[
                ("security", "tls"),
                ("type", "grpc"),
                ("sni", "grpc1.example.invalid"),
                ("serviceName", "svc-one"),
                ("alpn", "h2"),
            ],
        ),
        {
            "network": "grpc",
            "security": "tls",
            "sni": "grpc1.example.invalid",
            "flow": None,
            "alpn": ["h2"],
            "reality": None,
            "ws": None,
            "grpc": "svc-one",
            "skip": False,
        },
        id="tls-grpc",
    ),
    pytest.param(
        uri(
            U_TLS_GRPC_2,
            host="grpc2.example.invalid",
            params=[
                ("security", "tls"),
                ("type", "grpc"),
                ("sni", "grpc2.example.invalid"),
                ("serviceName", "svc-two"),
                ("allowInsecure", "true"),
            ],
        ),
        {
            "network": "grpc",
            "security": "tls",
            "sni": "grpc2.example.invalid",
            "flow": None,
            "alpn": None,
            "reality": None,
            "ws": None,
            "grpc": "svc-two",
            "skip": True,
        },
        id="tls-grpc-insecure",
    ),
]


def _mihomo_proxies(client, csrf, device) -> list[dict]:
    created = post_gen(client, csrf, gen_body([device]))
    assert created.status_code == 202, created.text
    task = wait_task(client, created.json()["data"]["id"])
    assert task["state"] == "succeeded", task
    release = get_version(client, task["version_id"])
    artifact = next(a for a in release["artifacts"] if a["kind"] == "mihomo_yaml")
    resp = client.get(
        f"/api/v1/versions/{release['id']}/artifacts/{artifact['id']}", headers=h()
    )
    assert resp.status_code == 200, resp.text
    return yaml.safe_load(resp.content)["proxies"]


@pytest.mark.parametrize("node_uri,expected", CASES)
def test_transport_round_trip_to_mihomo(session, node_uri, expected) -> None:
    """Link → validate → save → generate → read the proxy back unchanged."""
    client, csrf = session
    device = source_with_nodes(client, csrf, uris=[node_uri])
    node = device["nodes"][0]
    assert node["network"] == expected["network"]
    assert node["security"] == expected["security"]
    assert node["flow"] == expected["flow"]

    proxy = _mihomo_proxies(client, csrf, device)[0]
    assert proxy["network"] == expected["network"]
    assert proxy["tls"] is True
    assert proxy["servername"] == expected["sni"]
    if expected["flow"] is None:
        assert "flow" not in proxy
    else:
        assert proxy["flow"] == expected["flow"]
    assert proxy.get("reality-opts") == expected["reality"]
    assert proxy.get("ws-opts") == expected["ws"]
    assert proxy.get("grpc-opts") == (
        {"grpc-service-name": expected["grpc"]} if expected["grpc"] else None
    )
    assert proxy.get("alpn") == expected["alpn"]
    assert proxy.get("skip-cert-verify") is (True if expected["skip"] else None)
    assert proxy["client-fingerprint"] in ("chrome", "firefox", "safari")


def test_raw_transport_is_normalized_to_tcp(session) -> None:
    """type=raw is the XHTTP alias of TCP: emit network: tcp (mihomo rejects raw)."""
    client, csrf = session
    node_uri = uri(
        "c1111111-2222-3333-4444-555555555555",
        host="raw.example.invalid",
        params=[
            ("security", "reality"),
            ("flow", "xtls-rprx-vision"),
            ("type", "raw"),
            ("sni", "cdn.example.invalid"),
            ("pbk", SYNTH_PBK),
        ],
    )
    device = source_with_nodes(client, csrf, uris=[node_uri])
    assert device["nodes"][0]["network"] == "tcp"
    proxy = _mihomo_proxies(client, csrf, device)[0]
    assert proxy["network"] == "tcp"


def test_source_view_exposes_transport_verdict(session) -> None:
    client, csrf = session
    for node_uri, expected in (
        (CASES[0].values[0], "tcp"),
        (CASES[5].values[0], "ws"),
        (CASES[8].values[0], "grpc"),
    ):
        source = source_with_nodes(client, csrf, uris=[node_uri])
        summary = source["nodes"][0]
        assert summary["network"] == expected
        assert summary["security"] in ("tls", "reality")
        assert "flow" in summary


# ---------------------------------------------------------------------------
# Rejections: field diagnostics, no secret echo


BAD_CASES = [
    ("missing_security", "security", [("type", "tcp"), ("sni", "x.invalid")]),
    (
        "unknown_network",
        "type",
        [("security", "tls"), ("type", "httpupgrade"), ("sni", "x.invalid")],
    ),
    (
        "unknown_flow",
        "flow",
        [
            ("security", "tls"),
            ("type", "tcp"),
            ("flow", "xtls-rprx-direct"),
            ("sni", "x.invalid"),
        ],
    ),
    (
        "tls_ws_vision",
        "flow",
        [
            ("security", "tls"),
            ("type", "ws"),
            ("flow", "xtls-rprx-vision"),
            ("sni", "x.invalid"),
            ("path", "/ws"),
        ],
    ),
    (
        "reality_grpc_vision",
        "flow",
        [
            ("security", "reality"),
            ("type", "grpc"),
            ("flow", "xtls-rprx-vision"),
            ("sni", "x.invalid"),
            ("pbk", SYNTH_PBK),
            ("serviceName", "svc"),
        ],
    ),
    (
        "reality_ws",
        "type",
        [
            ("security", "reality"),
            ("type", "ws"),
            ("sni", "x.invalid"),
            ("pbk", SYNTH_PBK),
            ("path", "/ws"),
        ],
    ),
    (
        "ws_missing_path",
        "path",
        [("security", "tls"), ("type", "ws"), ("sni", "x.invalid")],
    ),
    (
        "grpc_missing_service",
        "serviceName",
        [("security", "tls"), ("type", "grpc"), ("sni", "x.invalid")],
    ),
    (
        "tls_with_pbk",
        "pbk",
        [
            ("security", "tls"),
            ("type", "tcp"),
            ("sni", "x.invalid"),
            ("pbk", SYNTH_PBK),
        ],
    ),
    (
        "tls_with_sid",
        "sid",
        [("security", "tls"), ("type", "tcp"), ("sni", "x.invalid"), ("sid", "ab")],
    ),
    (
        "tcp_with_path",
        "path",
        [("security", "tls"), ("type", "tcp"), ("sni", "x.invalid"), ("path", "/x")],
    ),
    (
        "ws_with_service",
        "serviceName",
        [
            ("security", "tls"),
            ("type", "ws"),
            ("sni", "x.invalid"),
            ("path", "/ws"),
            ("serviceName", "svc"),
        ],
    ),
    (
        "bad_allow_insecure",
        "allowInsecure",
        [
            ("security", "tls"),
            ("type", "tcp"),
            ("sni", "x.invalid"),
            ("allowInsecure", "yes"),
        ],
    ),
    (
        "bad_alpn",
        "alpn",
        [("security", "tls"), ("type", "tcp"), ("sni", "x.invalid"), ("alpn", ",,")],
    ),
    (
        "authority",
        "authority",
        [("security", "tls"), ("type", "tcp"), ("sni", "x.invalid"), ("authority", "a.example.invalid")],
    ),
    (
        "ech",
        "ech",
        [("security", "tls"), ("type", "tcp"), ("sni", "x.invalid"), ("ech", "abc")],
    ),
    (
        "pcs",
        "pcs",
        [("security", "tls"), ("type", "tcp"), ("sni", "x.invalid"), ("pcs", "abc")],
    ),
    (
        "vcn",
        "vcn",
        [("security", "tls"), ("type", "tcp"), ("sni", "x.invalid"), ("vcn", "abc")],
    ),
    (
        "pinned_peer",
        "pinnedPeerCertSha256",
        [("security", "tls"), ("type", "tcp"), ("sni", "x.invalid"), ("pinnedPeerCertSha256", "abc")],
    ),
    (
        "verify_peer",
        "verifyPeerCertByName",
        [("security", "tls"), ("type", "tcp"), ("sni", "x.invalid"), ("verifyPeerCertByName", "abc")],
    ),
    (
        "pqv",
        "pqv",
        [("security", "reality"), ("type", "tcp"), ("flow", "xtls-rprx-vision"),
         ("sni", "x.invalid"), ("pbk", SYNTH_PBK), ("pqv", "abc")],
    ),
    (
        "mldsa65",
        "mldsa65Verify",
        [("security", "reality"), ("type", "tcp"), ("flow", "xtls-rprx-vision"),
         ("sni", "x.invalid"), ("pbk", SYNTH_PBK), ("mldsa65Verify", "abc")],
    ),
    (
        "mode",
        "mode",
        [("security", "tls"), ("type", "ws"), ("sni", "x.invalid"),
         ("path", "/ws"), ("mode", "packet-up")],
    ),
    (
        "extra",
        "extra",
        [("security", "tls"), ("type", "ws"), ("sni", "x.invalid"),
         ("path", "/ws"), ("extra", "{}")],
    ),
]


@pytest.mark.parametrize(
    "name,field,params", BAD_CASES, ids=[c[0] for c in BAD_CASES]
)
def test_unsupported_transport_is_rejected_with_field(
    session, name, field, params
) -> None:
    client, csrf = session
    bad_uri = uri(SYNTH_UUID, host="bad.example.invalid", params=params)
    resp = client.post("/api/v1/sources", headers=hw(csrf),
                       json={"kind": "inline", "name": "invalid-transport", "nodes": [{"uri": bad_uri}]})
    assert resp.status_code == 422, resp.text
    body = resp.json()
    assert body["error"]["code"] in ("INVALID_INPUT", "UNSUPPORTED_NODE")
    details = body["error"]["details"]
    assert details, "expected a field diagnostic"
    assert details[0]["field"] == f"nodes.0.{field}", details
    # Redaction: never echo the UUID or the URI.
    assert SYNTH_UUID not in resp.text
    assert bad_uri not in resp.text



def test_missing_uuid_is_rejected(session) -> None:
    client, csrf = session
    bad_uri = (
        "vless://node.example.invalid:443"
        "?security=tls&type=tcp&sni=x.invalid"
    )
    resp = client.post("/api/v1/sources", headers=hw(csrf),
                       json={"kind": "inline", "name": "invalid-node", "nodes": [{"uri": bad_uri}]})
    assert resp.status_code == 422, resp.text
    details = resp.json()["error"]["details"]
    assert details[0]["field"] == "nodes.0.uri"
    assert "node.example.invalid" not in resp.text


# ---------------------------------------------------------------------------
# Contract surface


def test_contract_node_summary_declares_transport_fields(contract) -> None:
    summary = contract["components"]["schemas"]["NodeSummary"]
    assert summary["properties"]["flow"]["type"] == ["string", "null"]
    assert summary["properties"]["network"]["enum"] == ["tcp", "ws", "grpc"]
    assert summary["properties"]["security"]["enum"] == ["tls", "reality"]
    assert {"flow", "network", "security"} <= set(summary["required"])

    generated = DESKTOP_TYPES_PATH.read_text(encoding="utf-8")
    assert "flow: string | null;" in generated
    assert 'network: "tcp" | "ws" | "grpc";' in generated
    assert 'security: "tls" | "reality";' in generated

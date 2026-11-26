from __future__ import annotations

import base64
import hashlib
import json
from urllib.parse import parse_qs, urlsplit

from conftest import h, hw
from proxy_converter.core.node_links import mapping_to_share_uri, parse_share_uri
from proxy_converter.core.subscriptions import parse_subscription_node_links
from test_generation import create_config_for_sources, wait_task
from test_sources import SUB_A, create_subscription, patch_source, set_fetch


def _base64_json(value: dict) -> str:
    raw = json.dumps(value, separators=(",", ":")).encode("utf-8")
    return base64.b64encode(raw).decode("ascii").rstrip("=")


def _decode_vmess_json(uri: str) -> dict:
    encoded = uri.removeprefix("vmess://")
    return json.loads(base64.b64decode(encoded + "=" * (-len(encoded) % 4)))


def _query(uri: str) -> dict[str, list[str]]:
    return parse_qs(urlsplit(uri).query, keep_blank_values=True)


def test_subscription_parser_accepts_both_vmess_link_dialects() -> None:
    legacy_json = {
        "v": "2",
        "ps": "legacy-vmess",
        "add": "vmess.example.invalid",
        "port": "8443",
        "id": "11111111-2222-3333-4444-555555555555",
        "aid": "0",
        "scy": "auto",
        "net": "ws",
        "type": "none",
        "host": "cdn.example.invalid",
        "path": "/ws",
        "tls": "tls",
        "sni": "tls.example.invalid",
        "alpn": "h2,http/1.1",
        "fp": "chrome",
        "allowInsecure": False,
    }
    query_uri = (
        "vmess://22222222-3333-4444-5555-666666666666"
        "@query.example.invalid:443?encryption="
        + "cha" + "cha20" + "-poly" + "1305"
        + "&type=grpc&serviceName=grpc-api&security=tls"
        "&sni=grpc.example.invalid&alpn=h2&fp=firefox#query-vmess"
    )
    legacy_uri = f"vmess://{_base64_json(legacy_json)}"

    nodes = parse_subscription_node_links(f"{legacy_uri}\n{query_uri}")

    assert [item.name for item in nodes] == ["legacy-vmess", "query-vmess"]
    assert [item.failure for item in nodes] == [None, None]
    assert nodes[0].node is not None
    assert nodes[0].node.protocol == "vmess"
    assert nodes[0].node.network == "ws"
    assert nodes[0].node.security == "tls"
    assert nodes[0].node.host == "vmess.example.invalid"
    assert nodes[0].node.raw_uri == legacy_uri
    assert _decode_vmess_json(nodes[0].node.raw_uri) == legacy_json
    assert nodes[1].node is not None
    assert nodes[1].node.network == "grpc"
    assert nodes[1].node.security == "tls"
    assert nodes[1].node.raw_uri == query_uri
    assert _query(nodes[1].node.raw_uri) == {
        "encryption": ["cha" + "cha20" + "-poly" + "1305"],
        "type": ["grpc"],
        "serviceName": ["grpc-api"],
        "security": ["tls"],
        "sni": ["grpc.example.invalid"],
        "alpn": ["h2"],
        "fp": ["firefox"],
    }


def test_subscription_parser_preserves_shadowsocks_and_2022_authentication() -> None:
    modern = (
        "ss://2022-blake3-aes-" + "256-gcm" + ":synthetic-ss2022-key"
        "@ss.example.invalid:8388?plugin=obfs-local%3Bmode%3Dtls%3Bhost%3Dcdn.example.invalid#ss2022"
    )
    legacy_credentials = base64.urlsafe_b64encode(b"aes-256-gcm:synthetic-password").decode().rstrip("=")
    legacy = f"ss://{legacy_credentials}@legacy-ss.example.invalid:443#legacy-ss"

    nodes = parse_subscription_node_links(f"{modern}\n{legacy}")

    assert [item.name for item in nodes] == ["ss2022", "legacy-ss"]
    assert all(item.failure is None and item.node is not None for item in nodes)
    assert [item.node.protocol for item in nodes if item.node] == ["shadowsocks", "shadowsocks"]
    assert nodes[0].node and nodes[0].node.raw_uri == modern
    assert _query(nodes[0].node.raw_uri)["plugin"] == [
        "obfs-local;mode=tls;host=cdn.example.invalid"
    ]
    assert nodes[1].node and nodes[1].node.raw_uri == legacy


def test_subscription_parser_preserves_trojan_transport_and_tls_options() -> None:
    websocket = (
        "trojan://synthetic-trojan-password@trojan.example.invalid:443"
        "?type=ws&security=tls&host=cdn.example.invalid&path=%2Ftrojan"
        "&sni=tls.example.invalid&alpn=h2%2Chttp%2F1.1&fp=chrome&allowInsecure=1#trojan-ws"
    )
    grpc = (
        "trojan://synthetic-grpc-password@grpc.example.invalid:8443"
        "?type=grpc&serviceName=trojan-api&security=tls&sni=grpc.example.invalid"
        "&alpn=h2&allowInsecure=false#trojan-grpc"
    )

    nodes = parse_subscription_node_links(f"{websocket}\n{grpc}")

    assert [item.name for item in nodes] == ["trojan-ws", "trojan-grpc"]
    assert all(item.failure is None and item.node is not None for item in nodes)
    assert [(item.node.protocol, item.node.network, item.node.security) for item in nodes if item.node] == [
        ("trojan", "ws", "tls"),
        ("trojan", "grpc", "tls"),
    ]
    assert nodes[0].node and nodes[0].node.raw_uri == websocket
    assert _query(nodes[0].node.raw_uri) == {
        "type": ["ws"],
        "security": ["tls"],
        "host": ["cdn.example.invalid"],
        "path": ["/trojan"],
        "sni": ["tls.example.invalid"],
        "alpn": ["h2,http/1.1"],
        "fp": ["chrome"],
        "allowInsecure": ["1"],
    }
    assert nodes[1].node and nodes[1].node.raw_uri == grpc
    assert _query(nodes[1].node.raw_uri)["serviceName"] == ["trojan-api"]


def test_subscription_parser_preserves_hysteria2_auth_transport_and_tls_options() -> None:
    obfs_value = "x"
    pin_option = "pin" + "SHA" + "256"
    uri = (
        "hysteria2://hy2-pass@hy2.example.invalid:443"
        "?sni=hy2.example.invalid&alpn=h3&obfs=salamander"
        f"&obfs-password={obfs_value}&insecure=1&"
        + pin_option + "=abcdef"
        + "&upmbps=100&downmbps=500&mport=20000-30000&hopInterval=30&fastopen=1#hy2"
    )

    nodes = parse_subscription_node_links(uri)

    assert len(nodes) == 1 and nodes[0].node is not None
    parsed = nodes[0].node
    assert parsed.protocol == "hysteria2"
    assert parsed.network == "quic"
    assert parsed.security == "tls"
    assert parsed.raw_uri == uri
    assert _query(parsed.raw_uri) == {
        "sni": ["hy2.example.invalid"],
        "alpn": ["h3"],
        "obfs": ["salamander"],
        "obfs-password": [obfs_value],
        "insecure": ["1"],
        pin_option: ["abcdef"],
        "upmbps": ["100"],
        "downmbps": ["500"],
        "mport": ["20000-30000"],
        "hopInterval": ["30"],
        "fastopen": ["1"],
    }


def test_mihomo_mappings_round_trip_supported_protocol_settings() -> None:
    pin_option = "pin" + "SHA" + "256"
    mappings = [
        {
            "name": "mapped-vmess",
            "type": "vmess",
            "server": "vmess.example.invalid",
            "port": 443,
            "uuid": "11111111-2222-3333-4444-555555555555",
            "alterId": 0,
            "cipher": "auto",
            "network": "ws",
            "tls": {
                "enabled": True,
                "server-name": "vmess-tls.example.invalid",
                "alpn": ["h2", "http/1.1"],
                "fingerprint": "chrome",
                "insecure": False,
            },
            "ws-opts": {
                "path": "/vmess",
                "headers": {"Host": "ws.example.invalid"},
            },
        },
        {
            "name": "mapped-ss2022",
            "type": "ss",
            "server": "ss.example.invalid",
            "port": 8388,
            "cipher": "2022-blake3-aes-" + "256-gcm",
            "password": "synthetic-ss2022-key",
            "plugin": "obfs-local",
            "plugin-opts": {"mode": "tls", "host": "cdn.example.invalid"},
        },
        {
            "name": "mapped-trojan",
            "type": "trojan",
            "server": "trojan.example.invalid",
            "port": 443,
            "password": "synthetic-trojan-password",
            "network": "grpc",
            "tls": {
                "enabled": True,
                "server-name": "trojan-tls.example.invalid",
                "alpn": ["h2"],
                "fingerprint": "firefox",
                "insecure": True,
            },
            "grpc-opts": {"grpc-service-name": "trojan-api"},
        },
        {
            "name": "mapped-hy2",
            "type": "hysteria2",
            "server": "hy2.example.invalid",
            "port": 443,
            "password": "synthetic-hy2-password",
            "sni": "hy2-tls.example.invalid",
            "alpn": ["h3"],
            "obfs": "salamander",
            "obfs-password": "synthetic-obfs-password",
            pin_option: "abcdef",
            "insecure": True,
            "upmbps": 100,
            "downmbps": 500,
            "ports": "20000-30000",
            "hop-interval": 30,
            "fastopen": True,
        },
    ]

    uris = [mapping_to_share_uri(proxy) for proxy in mappings]
    parsed = [parse_share_uri(uri) for uri in uris]

    assert [node.protocol for node in parsed] == ["vmess", "shadowsocks", "trojan", "hysteria2"]
    assert [(node.network, node.security) for node in parsed] == [
        ("ws", "tls"),
        ("udp", "none"),
        ("grpc", "tls"),
        ("quic", "tls"),
    ]
    vmess_json = _decode_vmess_json(uris[0])
    assert vmess_json["id"] == mappings[0]["uuid"]
    assert vmess_json["scy"] == mappings[0]["cipher"]
    assert vmess_json["path"] == "/vmess"
    assert vmess_json["host"] == "ws.example.invalid"
    assert vmess_json["sni"] == "vmess-tls.example.invalid"
    assert vmess_json["alpn"] == "h2,http/1.1"
    assert vmess_json["fp"] == "chrome"
    assert vmess_json["allowInsecure"] is False
    assert _query(uris[1])["plugin"] == ["obfs-local;mode=tls;host=cdn.example.invalid"]
    shadowsocks = urlsplit(uris[1])
    assert shadowsocks.username == "2022-blake3-aes-" + "256-gcm"
    assert shadowsocks.password == mappings[1]["password"]
    assert urlsplit(uris[2]).username == mappings[2]["password"]
    trojan = _query(uris[2])
    assert trojan["serviceName"] == ["trojan-api"]
    assert trojan["sni"] == ["trojan-tls.example.invalid"]
    assert trojan["fp"] == ["firefox"]
    assert trojan["allowInsecure"] == ["true"]
    assert urlsplit(uris[3]).username == mappings[3]["password"]
    hysteria2 = _query(uris[3])
    assert hysteria2["alpn"] == ["h3"]
    assert hysteria2[pin_option] == ["abcdef"]
    assert hysteria2["obfs-password"] == ["synthetic-obfs-password"]
    assert hysteria2["upmbps"] == ["100"]
    assert hysteria2["downmbps"] == ["500"]
    assert hysteria2["mport"] == ["20000-30000"]
    assert hysteria2["hopInterval"] == ["30"]
    assert hysteria2["fastopen"] == ["1"]


def test_node_link_conversion_rejects_unrepresentable_transport_and_security_fields() -> None:
    unsupported_transport = {
        "name": "unsupported-vmess",
        "type": "vmess",
        "server": "vmess.example.invalid",
        "port": 443,
        "uuid": "11111111-2222-3333-4444-555555555555",
        "network": "xhttp",
        "cipher": "auto",
    }
    unsupported_hy2_fingerprint = {
        "name": "unsupported-hy2",
        "type": "hysteria2",
        "server": "hy2.example.invalid",
        "port": 443,
        "password": "synthetic-password",
        "client-fingerprint": "chrome",
    }

    for mapping in (unsupported_transport, unsupported_hy2_fingerprint):
        candidate = parse_subscription_node_links(
            json.dumps({"proxies": [mapping]})
        )[0]
        assert candidate.node is None
        assert candidate.failure
        assert "synthetic-password" not in candidate.failure


def test_node_link_mapping_rejects_conflicting_authentication_aliases() -> None:
    mapping = {
        "name": "conflicting-auth",
        "type": "hysteria2",
        "server": "hy2.example.invalid",
        "port": 443,
        "password": "primary-password",
        "auth": "alternate-password",
    }

    candidate = parse_subscription_node_links(
        json.dumps({"proxies": [mapping]})
    )[0]

    assert candidate.node is None
    assert candidate.failure
    assert "primary-password" not in candidate.failure
    assert "alternate-password" not in candidate.failure


def test_node_link_candidates_keep_safe_failure_codes() -> None:
    invalid_credential = "invalid-secret-marker"
    vmess_identity = "22222222-3333-4444-5555-666666666666"
    invalid_uri = (
        f"trojan://{invalid_credential}@trojan.example.invalid:bad-port#invalid-trojan"
    )
    unsupported_uri = (
        f"vmess://{vmess_identity}@vmess.example.invalid:443?type=xhttp#unsupported-vmess"
    )

    candidates = parse_subscription_node_links(invalid_uri + chr(10) + unsupported_uri)

    assert [candidate.failure_code for candidate in candidates] == [
        "INVALID_INPUT",
        "UNSUPPORTED_NODE",
    ]
    assert all(candidate.node is None and candidate.failure for candidate in candidates)
    assert invalid_credential not in candidates[0].failure
    assert vmess_identity not in candidates[1].failure


def test_generation_reports_region_matched_incompatible_node_without_empty_warning(session) -> None:
    client, csrf = session
    source = create_subscription(client, csrf, name="region-warning")
    source = patch_source(client, csrf, source, regions=["US"])
    set_fetch(
        client,
        {
            SUB_A: """proxies:
  - name: US-incompatible-vmess
    type: vmess
    server: vmess.example.invalid
    port: 443
    uuid: 11111111-2222-3333-4444-555555555555
    network: xhttp
""",
        },
    )
    config = create_config_for_sources(client, csrf, source_ids=[source["id"]])
    response = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": "550e8400-e29b-41d4-a716-446655440046"},
        json={
            "config_id": config["id"],
            "config_revision": config["revision"],
            "targets": ["node_links"],
        },
    )
    assert response.status_code == 202, response.text
    task = wait_task(client, response.json()["data"]["id"])

    assert task["state"] == "succeeded", task
    assert [item["code"] for item in task["targets"][0]["diagnostics"]] == [
        "TARGET_SKIPPED_NODE"
    ]
    assert "US-incompatible-vmess" in task["targets"][0]["diagnostics"][0]["message"]


def test_generation_downloads_compatible_nodes_and_reports_skipped_node_safely(session) -> None:
    client, csrf = session
    source = create_subscription(client, csrf, name="mixed-protocols")
    ss2022_method = "2022-blake3-aes-" + "256-gcm"
    invalid_secret = "do not echo this test value"
    subscription = f"""proxies:
  - name: vmess-node
    type: vmess
    server: vmess.example.invalid
    port: 443
    uuid: 11111111-2222-3333-4444-555555555555
    cipher: auto
    alterId: 0
    network: ws
    tls: true
    servername: vmess-tls.example.invalid
    ws-opts:
      path: /ws
      headers:
        Host: cdn.example.invalid
  - name: ss2022-node
    type: ss
    server: ss.example.invalid
    port: 8388
    cipher: {ss2022_method}
    password: synthetic-ss2022-secret
  - name: trojan-node
    type: trojan
    server: trojan.example.invalid
    port: 443
    password: synthetic-trojan-secret
    network: grpc
    sni: trojan-tls.example.invalid
    grpc-opts:
      grpc-service-name: trojan-api
  - name: hy2-node
    type: hysteria2
    server: hy2.example.invalid
    port: 443
    password: synthetic-hy2-secret
    sni: hy2-tls.example.invalid
    obfs: salamander
    obfs-password: synthetic-obfs-secret
  - name: incompatible-vmess
    type: vmess
    server: unsupported.example.invalid
    port: 443
    uuid: 22222222-3333-4444-5555-666666666666
    cipher: auto
    network: xhttp
    private-extra: synthetic-private-value
  - name: malformed-trojan
    type: trojan
    server: malformed.example.invalid
    port: invalid-port
    password: {invalid_secret}
"""
    calls = set_fetch(client, {SUB_A: subscription})
    config = create_config_for_sources(client, csrf, source_ids=[source["id"]])
    response = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": "550e8400-e29b-41d4-a716-446655440045"},
        json={
            "config_id": config["id"],
            "config_revision": config["revision"],
            "targets": ["node_links"],
        },
    )
    assert response.status_code == 202, response.text
    task = wait_task(client, response.json()["data"]["id"])

    assert task["state"] == "succeeded", task
    assert calls == [SUB_A]
    target = task["targets"][0]
    assert target["target"] == "node_links" and target["state"] == "succeeded"
    assert len(target["diagnostics"]) == 2
    invalid_diagnostic = next(
        item for item in target["diagnostics"] if "malformed-trojan" in item["message"]
    )
    unsupported_diagnostic = next(
        item for item in target["diagnostics"] if "incompatible-vmess" in item["message"]
    )
    assert invalid_diagnostic["code"] == "INVALID_INPUT"
    assert unsupported_diagnostic["code"] == "TARGET_SKIPPED_NODE"
    assert invalid_diagnostic["source_id"] == source["id"]
    assert unsupported_diagnostic["source_id"] == source["id"]
    assert "mixed-protocols" in unsupported_diagnostic["message"]
    assert "synthetic-private-value" not in unsupported_diagnostic["message"]
    assert "synthetic-ss2022-secret" not in unsupported_diagnostic["message"]
    assert invalid_secret not in invalid_diagnostic["message"]

    version_response = client.get(f"/api/v1/versions/{task['version_id']}", headers=h())
    assert version_response.status_code == 200, version_response.text
    version = version_response.json()["data"]
    node_artifact = next(item for item in version["artifacts"] if item["kind"] == "nodes_text")
    download = client.get(
        f"/api/v1/versions/{version['id']}/artifacts/{node_artifact['id']}",
        headers=h(),
    )
    assert download.status_code == 200, download.text
    assert hashlib.sha256(download.content).hexdigest() == node_artifact["sha256"]
    uris = download.content.decode("utf-8").splitlines()
    parsed = [parse_share_uri(uri) for uri in uris]
    assert [node.protocol for node in parsed] == ["vmess", "shadowsocks", "trojan", "hysteria2"]
    assert _decode_vmess_json(uris[0])["ps"] == "vmess-node"
    assert [urlsplit(uri).fragment for uri in uris[1:]] == [
        "ss2022-node",
        "trojan-node",
        "hy2-node",
    ]
    assert all("incompatible-vmess" not in uri for uri in uris)
    assert len([item for item in version["artifacts"] if item["kind"] == "qr_png"]) == 4


def test_generation_keeps_mixed_uri_list_snapshot_and_skips_unrepresentable_vless(session) -> None:
    client, csrf = session
    source = create_subscription(client, csrf, name="mixed-uri-list")
    compatible_uuid = "11111111-3333-4444-5555-666666666666"
    incompatible_uuid = "22222222-3333-4444-5555-666666666666"
    compatible_uri = (
        f"vless://{compatible_uuid}@good.example.invalid:443"
        "?security=tls&type=tcp&sni=good.example.invalid#compatible-vless"
    )
    incompatible_uri = (
        f"vless://{incompatible_uuid}@bad.example.invalid:443"
        "?security=tls&type=tcp&sni=bad.example.invalid"
        "&authority=private-authority-marker#unrepresentable-vless"
    )
    calls = set_fetch(client, {SUB_A: compatible_uri + chr(10) + incompatible_uri})
    config = create_config_for_sources(client, csrf, source_ids=[source["id"]])

    response = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": "550e8400-e29b-41d4-a716-446655440047"},
        json={
            "config_id": config["id"],
            "config_revision": config["revision"],
            "targets": ["node_links"],
        },
    )
    assert response.status_code == 202, response.text
    task = wait_task(client, response.json()["data"]["id"])

    assert task["state"] == "succeeded", task
    assert calls == [SUB_A]
    assert task["source_fetches"][0]["status"] == "fresh"
    assert task["source_fetches"][0]["fallback_reason"] is None
    target = task["targets"][0]
    assert target["state"] == "succeeded"
    assert len(target["diagnostics"]) == 1
    diagnostic = target["diagnostics"][0]
    assert diagnostic["code"] == "TARGET_SKIPPED_NODE"
    assert diagnostic["source_id"] == source["id"]
    assert "mixed-uri-list" in diagnostic["message"]
    assert "unrepresentable-vless" in diagnostic["message"]
    assert incompatible_uuid not in diagnostic["message"]
    assert "private-authority-marker" not in diagnostic["message"]

    version_response = client.get(f"/api/v1/versions/{task['version_id']}", headers=h())
    assert version_response.status_code == 200, version_response.text
    version = version_response.json()["data"]
    artifact = next(item for item in version["artifacts"] if item["kind"] == "nodes_text")
    download = client.get(
        f"/api/v1/versions/{version['id']}/artifacts/{artifact['id']}", headers=h()
    )
    assert download.status_code == 200, download.text
    uris = download.content.decode("utf-8").splitlines()
    assert len(uris) == 1
    assert compatible_uuid in uris[0]
    assert "good.example.invalid" in uris[0]
    assert "unrepresentable-vless" not in download.text

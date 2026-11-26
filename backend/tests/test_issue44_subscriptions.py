"""Issue #44: subscription snapshots feed the nodes-only VLESS target."""
from __future__ import annotations

import json
import uuid

import pytest

from conftest import SYNTH_NODE_URI, SYNTH_UUID, h, hw
from test_generation import create_config_for_sources, wait_task
from test_sources import SUB_A, create_subscription, patch_source, set_fetch

from proxy_converter.core.subscriptions import (
    SubscriptionParseError,
    parse_subscription,
    parse_subscription_vless_nodes,
)


def _generate(client, csrf: str, config: dict, *, targets=None, retry_of=None) -> dict:
    body = {
        "config_id": config["id"],
        "config_revision": config["revision"],
        "targets": targets or ["node_links"],
        "retry_of": retry_of,
    }
    response = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": str(uuid.uuid4())},
        json=body,
    )
    assert response.status_code == 202, response.text
    return wait_task(client, response.json()["data"]["id"])


def _artifact_content(client, task: dict, kind: str) -> bytes:
    version = client.get(f"/api/v1/versions/{task['version_id']}", headers=h())
    assert version.status_code == 200, version.text
    artifact = next(item for item in version.json()["data"]["artifacts"] if item["kind"] == kind)
    response = client.get(
        f"/api/v1/versions/{task['version_id']}/artifacts/{artifact['id']}",
        headers=h(),
    )
    assert response.status_code == 200, response.text
    return response.content


def test_valid_empty_subscription_is_an_empty_usable_snapshot() -> None:
    assert parse_subscription('{"proxies": []}') == []
    assert parse_subscription("proxies: []\n") == []


def test_vless_proxy_mapping_becomes_a_supported_share_link() -> None:
    text = f"""proxies:
  - name: imported-vless
    type: vless
    server: node.example.invalid
    port: 443
    uuid: {SYNTH_UUID}
    tls: true
    servername: cdn.example.invalid
    flow: xtls-rprx-vision
    reality-opts:
      public-key: AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE
      short-id: ab
"""
    nodes = parse_subscription_vless_nodes(text)
    assert len(nodes) == 1
    name, parsed = nodes[0]
    assert name == "imported-vless"
    assert parsed.uuid == SYNTH_UUID
    assert parsed.host == "node.example.invalid"
    assert parsed.security == "reality"
    assert parsed.flow == "xtls-rprx-vision"
    assert parsed.raw_uri.startswith("vless://")


def test_generation_exports_fresh_vless_subscription_and_fetches_once(session) -> None:
    client, csrf = session
    source = create_subscription(client, csrf)
    config = create_config_for_sources(client, csrf, source_ids=[source["id"]])
    calls = set_fetch(client, {SUB_A: SYNTH_NODE_URI})

    task = _generate(client, csrf, config, targets=["node_links"])

    assert task["state"] == "succeeded", task
    assert calls == [SUB_A]
    assert len(task["source_fetches"]) == 1
    fetched = task["source_fetches"][0]
    assert fetched["source_id"] == source["id"]
    assert fetched["status"] == "fresh"
    assert fetched["fetched_at"]
    assert fetched["fallback_reason"] is None
    version = client.get(f"/api/v1/versions/{task['version_id']}", headers=h()).json()["data"]
    assert {item["kind"] for item in version["artifacts"]} == {"nodes_text", "qr_png"}
    text = _artifact_content(client, task, "nodes_text").decode("utf-8")
    assert text.startswith("vless://")
    assert SYNTH_UUID in text
    assert "node.example.invalid" in text


def test_selected_targets_share_one_successful_subscription_fetch(session) -> None:
    client, csrf = session
    source = create_subscription(client, csrf)
    config = create_config_for_sources(client, csrf, source_ids=[source["id"]])
    calls = set_fetch(client, {SUB_A: SYNTH_NODE_URI})

    task = _generate(client, csrf, config, targets=["mihomo", "node_links"])

    assert task["state"] == "succeeded", task
    assert calls == [SUB_A]
    assert len(task["source_fetches"]) == 1
    assert {item["state"] for item in task["targets"]} == {"succeeded"}


def test_mihomo_only_does_not_fetch_subscriptions(session) -> None:
    client, csrf = session
    source = create_subscription(client, csrf)
    config = create_config_for_sources(client, csrf, source_ids=[source["id"]])
    calls = set_fetch(client, {SUB_A: SYNTH_NODE_URI})

    task = _generate(client, csrf, config, targets=["mihomo"])

    assert task["state"] == "succeeded", task
    assert calls == []
    assert task["source_fetches"] == []


def test_generation_snapshot_is_reused_by_the_next_generation(session) -> None:
    client, csrf = session
    source = create_subscription(client, csrf)
    config = create_config_for_sources(client, csrf, source_ids=[source["id"]])
    fresh_calls = set_fetch(client, {SUB_A: SYNTH_NODE_URI})

    fresh = _generate(client, csrf, config)
    snapshot_time = fresh["source_fetches"][0]["fetched_at"]
    assert fresh_calls == [SUB_A]

    from_fetch_failure = set_fetch(
        client, {SUB_A: SubscriptionParseError("SUBSCRIPTION_HTTP", "HTTP 503")}
    )
    fallback = _generate(client, csrf, config)

    assert fallback["state"] == "succeeded", fallback
    assert from_fetch_failure == [SUB_A]
    assert fallback["source_fetches"][0]["status"] == "fallback"
    assert fallback["source_fetches"][0]["fetched_at"] == snapshot_time
    assert SYNTH_UUID.encode("ascii") in _artifact_content(client, fallback, "nodes_text")


@pytest.mark.parametrize("failure_kind", ["fetch", "parse"])
def test_failed_refresh_uses_latest_snapshot_then_applies_current_filter(
    session, failure_kind: str
) -> None:
    client, csrf = session
    source = create_subscription(client, csrf)
    set_fetch(client, {SUB_A: SYNTH_NODE_URI})
    refreshed = client.post(
        f"/api/v1/sources/{source['id']}/refresh", headers=hw(csrf)
    )
    assert refreshed.status_code == 200, refreshed.text
    good_snapshot_time = refreshed.json()["data"]["preview"]["fetched_at"]
    source = refreshed.json()["data"]
    failure = (
        SubscriptionParseError("SUBSCRIPTION_HTTP", "HTTP 503")
        if failure_kind == "fetch"
        else "not a supported subscription response"
    )
    expected_code = "SUBSCRIPTION_HTTP" if failure_kind == "fetch" else "SUBSCRIPTION_PARSE"
    failed_refresh_calls = set_fetch(client, {SUB_A: failure})
    failed_refresh = client.post(
        f"/api/v1/sources/{source['id']}/refresh", headers=hw(csrf)
    )
    assert failed_refresh.status_code == 200, failed_refresh.text
    assert failed_refresh_calls == [SUB_A]
    source = failed_refresh.json()["data"]
    assert source["preview"]["fetched_at"] == good_snapshot_time
    assert source["preview"]["error"]["code"] == expected_code
    assert source["preview"]["nodes"] == refreshed.json()["data"]["preview"]["nodes"]
    source = patch_source(client, csrf, source, excluded=["synth-node"])
    config = create_config_for_sources(client, csrf, source_ids=[source["id"]])
    calls = set_fetch(client, {SUB_A: failure})

    task = _generate(client, csrf, config)

    assert task["state"] == "succeeded", task
    assert calls == [SUB_A]
    fetched = task["source_fetches"][0]
    assert fetched["status"] == "fallback"
    assert fetched["fetched_at"] == good_snapshot_time
    assert fetched["fallback_reason"]["code"] == expected_code
    assert fetched["fallback_reason"]["message"]
    assert _artifact_content(client, task, "nodes_text") == b""
    task_json = json.dumps(task)
    for secret in ("token", SYNTH_UUID, "node.example.invalid", "api/v1/client/subscribe"):
        assert secret not in task_json


def test_successful_empty_fetch_replaces_older_nodes_instead_of_falling_back(session) -> None:
    client, csrf = session
    source = create_subscription(client, csrf)
    set_fetch(client, {SUB_A: SYNTH_NODE_URI})
    refreshed = client.post(
        f"/api/v1/sources/{source['id']}/refresh", headers=hw(csrf)
    )
    assert refreshed.status_code == 200, refreshed.text
    source = refreshed.json()["data"]
    config = create_config_for_sources(client, csrf, source_ids=[source["id"]])
    calls = set_fetch(client, {SUB_A: "proxies: []\n"})

    task = _generate(client, csrf, config)

    assert task["state"] == "succeeded", task
    assert calls == [SUB_A]
    fetched = task["source_fetches"][0]
    assert fetched["status"] == "fresh"
    assert fetched["fallback_reason"] is None
    assert _artifact_content(client, task, "nodes_text") == b""


def test_missing_snapshot_fails_only_node_links_and_retry_refetches_into_new_version(rig) -> None:
    client = rig()
    csrf_response = client.get("/api/v1/session", headers=h())
    assert csrf_response.status_code == 200, csrf_response.text
    csrf = csrf_response.json()["data"]["csrf_token"]
    source = create_subscription(client, csrf)
    config = create_config_for_sources(client, csrf, source_ids=[source["id"]])
    calls = set_fetch(
        client,
        {SUB_A: SubscriptionParseError("SUBSCRIPTION_HTTP", "HTTP 503")},
    )

    original = _generate(client, csrf, config, targets=["mihomo", "node_links"])

    assert original["state"] == "partial", original
    assert [(item["target"], item["state"]) for item in original["targets"]] == [
        ("mihomo", "succeeded"),
        ("node_links", "failed"),
    ]
    assert calls == [SUB_A]
    original_version = client.get(
        f"/api/v1/versions/{original['version_id']}", headers=h()
    ).json()["data"]
    assert {item["target"] for item in original_version["artifacts"]} == {"mihomo"}
    diagnostics = json.dumps(original["source_fetches"] + original["targets"][1]["diagnostics"])
    assert "token" not in diagnostics
    assert "node.example.invalid" not in diagnostics

    retry_calls = set_fetch(client, {SUB_A: SYNTH_NODE_URI})
    retry = _generate(
        client, csrf, config, targets=["node_links"], retry_of=original["id"]
    )

    assert retry["state"] == "succeeded", retry
    assert retry["id"] != original["id"]
    assert retry["version_id"] != original["version_id"]
    assert retry_calls == [SUB_A]
    retry_version = client.get(
        f"/api/v1/versions/{retry['version_id']}", headers=h()
    ).json()["data"]
    assert {item["target"] for item in retry_version["artifacts"]} == {"node_links"}
    assert b"vless://" in _artifact_content(client, retry, "nodes_text")

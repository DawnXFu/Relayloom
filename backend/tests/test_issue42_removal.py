"""Issue #42 public contract: configuration delivery has no device surface."""

from __future__ import annotations

import uuid

import pytest

from conftest import SYNTH_NODE_URI, h, hw
from test_generation import wait_task
from test_placeholders import assert_error


def test_session_advertises_version_two_and_targets(client) -> None:
    response = client.get("/api/v1/session", headers=h())
    assert response.status_code == 200, response.text
    session = response.json()["data"]
    assert session["api_version"] == "2"
    assert [row["output_format"] for row in session["targets"]] == ["mihomo", "node_links", "singbox"]
    assert session["limits"]["max_request_bytes"] == 4_194_304
    assert session["capability_revision"] >= 1


@pytest.mark.parametrize(
    ("method", "path"),
    [
        ("GET", "/api/v1/devices"),
        ("POST", "/api/v1/devices"),
        ("GET", "/api/v1/devices/d1/nodes/versions"),
        ("GET", "/api/v1/releases"),
        ("GET", "/api/v1/releases/current"),
        ("POST", "/api/v1/releases/r1/restore"),
        ("POST", "/api/v1/sources/migrate"),
        ("POST", "/api/v1/sources/migrate/preview"),
        ("POST", "/api/v1/sources/migrate/revert"),
        ("GET", "/api/v1/capabilities"),
        ("PUT", "/api/v1/sources/s1/nodes"),
    ],
)
def test_removed_http_operations_are_standard_404(session, method: str, path: str) -> None:
    client, csrf = session
    response = client.request(method, path, headers=hw(csrf))
    assert_error(response, 404, "NOT_FOUND")


def test_inline_nodes_generate_downloadable_config_version_without_devices(session, app) -> None:
    client, csrf = session
    assert "devices" not in app.state.workspace.state
    assert "manifest" not in app.state.workspace.state
    source_response = client.post(
        "/api/v1/sources", headers=hw(csrf),
        json={"kind": "inline", "name": "synthetic VPS", "nodes": [{"alias": "node-1", "uri": SYNTH_NODE_URI}]},
    )
    assert source_response.status_code == 201, source_response.text
    source = source_response.json()["data"]
    assert source["nodes"][0]["alias"] == "node-1"
    policy = client.get("/api/v1/policies/current", headers=h()).json()["data"]
    config_response = client.post(
        "/api/v1/configs", headers=hw(csrf),
        json={"name": "synthetic config", "policy_revision": policy["revision"], "sources": [{"source_id": source["id"]}]},
    )
    assert config_response.status_code == 201, config_response.text
    config = config_response.json()["data"]
    task_response = client.post(
        "/api/v1/generations", headers={**hw(csrf), "Idempotency-Key": str(uuid.uuid4())},
        json={"config_id": config["id"], "config_revision": config["revision"], "targets": ["mihomo"]},
    )
    assert task_response.status_code == 202, task_response.text
    task = wait_task(client, task_response.json()["data"]["id"])
    assert task["state"] == "succeeded", task
    assert task["snapshot_revisions"]["config_id"] == config["id"]
    version = client.get(f"/api/v1/versions/{task['version_id']}", headers=h()).json()["data"]
    assert version["config_id"] == config["id"]
    artifact = next(item for item in version["artifacts"] if item["kind"] == "mihomo_yaml")
    assert client.get(f"/api/v1/versions/{version['id']}/artifacts/{artifact['id']}", headers=h()).status_code == 200
    assert client.get(f"/api/v1/versions/{version['id']}/bundle", headers=h()).status_code == 200
    persisted = app.state.workspace.state
    assert "devices" not in persisted and "manifest" not in persisted and "releases" not in persisted

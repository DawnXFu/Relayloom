"""Configuration-bound generation and version HTTP tests."""
from __future__ import annotations

import json
import threading
import time
import uuid

import pytest
import yaml
from fastapi.testclient import TestClient

from conftest import (
    CONTRACT_PATH,
    SYNTH_NODE_URI,
    SYNTH_NODE_URI_2,
    SYNTH_UUID,
    app_settings,
    h,
    hw,
)
from test_placeholders import assert_error

from proxy_converter.web.app import create_app
from proxy_converter.web.settings import Settings

TERMINAL = {"succeeded", "failed", "cancelled", "interrupted", "partial"}


def _settings(run_dir) -> Settings:
    return app_settings(run_dir)


def login(client) -> str:
    response = client.get("/api/v1/session", headers=h())
    assert response.status_code == 200, response.text
    return response.json()["data"]["csrf_token"]


def add_inline_source(client, csrf, nodes: list[dict], name="synth-source") -> dict:
    response = client.post(
        "/api/v1/sources",
        headers=hw(csrf),
        json={"kind": "inline", "name": name, "nodes": nodes},
    )
    assert response.status_code == 201, response.text
    source = response.json()["data"]
    return source


def ensure_inline_source(client, csrf, nodes: list[dict]) -> dict:
    """Create a separate inline source so URI secrets need not be read back."""
    return add_inline_source(client, csrf, nodes, name=f"synth-source-{uuid.uuid4().hex[:8]}")


def create_config_for_sources(
    client,
    csrf,
    *,
    policy_revision: int = 1,
    name: str | None = None,
    source_ids: list[str] | None = None,
) -> dict:
    sources = client.get("/api/v1/sources", headers=h())
    assert sources.status_code == 200, sources.text
    available = sources.json()["data"]["items"]
    refs = [
        {"source_id": source_id}
        for source_id in (source_ids if source_ids is not None else [s["id"] for s in available])
    ]
    response = client.post(
        "/api/v1/configs",
        headers=hw(csrf),
        json={
            "name": name or f"generation-{uuid.uuid4().hex[:12]}",
            "policy_revision": policy_revision,
            "sources": refs,
        },
    )
    assert response.status_code == 201, response.text
    return response.json()["data"]


def source_with_nodes(
    client, csrf, *, name="synth-source", uris=None
) -> dict:
    nodes = [{"alias": f"node-{index}", "uri": uri}
             for index, uri in enumerate(uris or [SYNTH_NODE_URI], 1)]
    return add_inline_source(client, csrf, nodes, name=name)


def gen_body(_sources: list[dict] | None = None, policy_revision: int = 1) -> dict:
    """Bind a saved configuration to the sources seeded by the test."""
    return {"_test_policy_revision": policy_revision}


def sources_revision(client) -> int:
    response = client.get("/api/v1/sources", headers=h())
    assert response.status_code == 200, response.text
    return response.json()["data"]["revision"]


def config_request(client, csrf, *, policy_revision: int = 1) -> dict:
    """Return a stable config-bound request for the current test source set."""
    sources = client.get("/api/v1/sources", headers=h())
    assert sources.status_code == 200, sources.text
    source_ids = tuple(source["id"] for source in sources.json()["data"]["items"])
    cache = getattr(client.app.state, "_generation_test_configs", None)
    if cache is None:
        cache = {}
        client.app.state._generation_test_configs = cache
    cache_key = (source_ids, policy_revision)
    config = cache.get(cache_key)
    if config is None:
        config = create_config_for_sources(
            client, csrf, policy_revision=policy_revision, source_ids=list(source_ids)
        )
        cache[cache_key] = config
    return {
        "config_id": config["id"],
        "config_revision": config["revision"],
        "targets": ["mihomo"],
        "retry_of": None,
    }


def post_gen(client, csrf, body, key: str | None = None):
    request = dict(body)
    test_policy_revision = request.pop("_test_policy_revision", None)
    if test_policy_revision is not None:
        request = {
            **config_request(client, csrf, policy_revision=test_policy_revision),
            **request,
        }
    headers = dict(hw(csrf))
    headers["Idempotency-Key"] = key or str(uuid.uuid4())
    return client.post("/api/v1/generations", headers=headers, json=request)


def get_task(client, task_id):
    return client.get(f"/api/v1/generations/{task_id}", headers=h())


def wait_task(client, task_id, timeout=15.0) -> dict:
    deadline = time.monotonic() + timeout
    while True:
        response = get_task(client, task_id)
        assert response.status_code == 200, response.text
        task = response.json()["data"]
        if task["state"] in TERMINAL:
            return task
        if time.monotonic() > deadline:
            pytest.fail(f"task {task_id} never reached a terminal state: {task}")
        time.sleep(0.02)


def wait_stage(client, task_id, stages: set[str], timeout=15.0) -> dict:
    deadline = time.monotonic() + timeout
    while True:
        response = get_task(client, task_id)
        assert response.status_code == 200, response.text
        task = response.json()["data"]
        target_stages = {run.get("stage") for run in task.get("targets", [])}
        if task["stage"] in stages or target_stages.intersection(stages) or task["state"] in TERMINAL:
            return task
        if time.monotonic() > deadline:
            pytest.fail(f"task {task_id} never reached {stages}: {task}")
        time.sleep(0.02)


def get_version(client, version_id) -> dict:
    """Read one immutable configuration version."""
    response = client.get(f"/api/v1/versions/{version_id}", headers=h())
    assert response.status_code == 200, response.text
    return response.json()["data"]


def test_generation_succeeds_end_to_end_with_source_inputs(session) -> None:
    client, csrf = session
    inline = add_inline_source(client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}])
    config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    body = {
        "config_id": config["id"],
        "config_revision": config["revision"],
        "targets": ["mihomo"],
        "retry_of": None,
    }
    response = post_gen(client, csrf, body)
    assert response.status_code == 202, response.text
    accepted = response.json()["data"]
    assert accepted["state"] in {"queued", "running"}
    assert accepted["snapshot_revisions"]["config_id"] == config["id"]
    assert accepted["snapshot_revisions"]["config_revision"] == config["revision"]

    task = wait_task(client, accepted["id"])
    assert task["state"] == "succeeded", task
    assert task["version_id"]
    version = get_version(client, task["version_id"])
    assert version["task_id"] == task["id"]
    assert version["config_id"] == config["id"]
    assert version["config_revision"] == config["revision"]
    assert [target for target in version["targets"]] == ["mihomo"]
    assert {artifact["kind"] for artifact in version["artifacts"]} == {"mihomo_yaml"}


def test_mihomo_yaml_renders_saved_source_and_policy(session) -> None:
    client, csrf = session
    inline = add_inline_source(client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}])
    config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    task = wait_task(
        client,
        post_gen(
            client,
            csrf,
            {"config_id": config["id"], "config_revision": config["revision"], "targets": ["mihomo"], "retry_of": None},
        ).json()["data"]["id"],
    )
    assert task["state"] == "succeeded", task
    version = get_version(client, task["version_id"])
    artifact = next(item for item in version["artifacts"] if item["kind"] == "mihomo_yaml")
    response = client.get(
        f"/api/v1/versions/{version['id']}/artifacts/{artifact['id']}", headers=h()
    )
    assert response.status_code == 200, response.text
    document = yaml.safe_load(response.content)
    assert [proxy["name"] for proxy in document["proxies"]] == ["node-1"]
    groups = {group["name"]: group for group in document["proxy-groups"]}
    assert "node-1" in groups["PROXY"]["proxies"]
    assert groups["AUTO"]["type"] == "url-test"
    rule_types = [rule.split(",")[0] for rule in document["rules"]]
    first_ruleset = rule_types.index("RULE-SET")
    assert all(kind not in ("RULE-SET", "MATCH") for kind in rule_types[:first_ruleset])
    assert any(rule.startswith("IP-CIDR,10.0.0.0/8") for rule in document["rules"])
    assert document["rules"][-1] == "MATCH,REJECT"
    assert document["rule-providers"]["foreign-domain"]["behavior"] == "domain"


def test_idempotent_replay_returns_same_task(session) -> None:
    client, csrf = session
    device = source_with_nodes(client, csrf)
    body = gen_body([device])
    key = str(uuid.uuid4())
    first = post_gen(client, csrf, body, key=key)
    assert first.status_code == 202, first.text
    task_id = first.json()["data"]["id"]
    assert wait_task(client, task_id)["state"] == "succeeded"
    replay = post_gen(client, csrf, body, key=key)
    assert replay.status_code == 200, replay.text
    assert replay.json()["data"]["id"] == task_id
    versions = client.get("/api/v1/versions", headers=h()).json()["data"]["items"]
    assert len([version for version in versions if version["task_id"] == task_id]) == 1


def test_idempotency_key_with_different_config_conflicts(session) -> None:
    client, csrf = session
    device = source_with_nodes(client, csrf)
    first_body = gen_body([device])
    key = str(uuid.uuid4())
    first = post_gen(client, csrf, first_body, key=key)
    assert first.status_code == 202, first.text
    wait_task(client, first.json()["data"]["id"])
    other = create_config_for_sources(client, csrf, name="other-config")
    second_body = {
        "config_id": other["id"],
        "config_revision": other["revision"],
        "targets": ["mihomo"],
        "retry_of": None,
    }
    assert_error(post_gen(client, csrf, second_body, key=key), 409, "IDEMPOTENCY_CONFLICT")


def test_idempotent_replay_in_flight_returns_same_task(rig) -> None:
    gate = threading.Event()
    client = rig({"gate_preparing": gate})
    csrf = login(client)
    inline = add_inline_source(client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}])
    config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    body = {"config_id": config["id"], "config_revision": config["revision"], "targets": ["mihomo"], "retry_of": None}
    key = str(uuid.uuid4())
    first = post_gen(client, csrf, body, key=key)
    assert first.status_code == 202, first.text
    task_id = first.json()["data"]["id"]
    wait_stage(client, task_id, {"preparing"})
    replay = post_gen(client, csrf, body, key=key)
    assert replay.status_code == 202, replay.text
    assert replay.json()["data"]["id"] == task_id
    gate.set()
    assert wait_task(client, task_id)["state"] == "succeeded"


def test_concurrent_create_returns_generator_busy(rig) -> None:
    gate = threading.Event()
    client = rig({"gate_preparing": gate})
    csrf = login(client)
    inline = add_inline_source(client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}])
    first_config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    second_config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    first = post_gen(client, csrf, {"config_id": first_config["id"], "config_revision": 1, "targets": ["mihomo"], "retry_of": None})
    assert first.status_code == 202, first.text
    task_id = first.json()["data"]["id"]
    wait_stage(client, task_id, {"preparing"})
    second = post_gen(client, csrf, {"config_id": second_config["id"], "config_revision": 1, "targets": ["mihomo"], "retry_of": None})
    assert_error(second, 409, "GENERATOR_BUSY")
    gate.set()
    assert wait_task(client, task_id)["state"] == "succeeded"


def test_cancel_is_honored_at_stage_boundary(rig) -> None:
    gate = threading.Event()
    client = rig({"gate_rendering": gate})
    csrf = login(client)
    inline = add_inline_source(client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}])
    config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    body = {"config_id": config["id"], "config_revision": config["revision"], "targets": ["mihomo"], "retry_of": None}
    response = post_gen(client, csrf, body)
    task_id = response.json()["data"]["id"]
    wait_stage(client, task_id, {"rendering"})
    cancelled = client.post(f"/api/v1/generations/{task_id}/cancel", headers=hw(csrf))
    assert cancelled.status_code == 202, cancelled.text
    gate.set()
    task = wait_task(client, task_id)
    assert task["state"] == "cancelled"
    assert task["version_id"] is None


def test_stale_config_revision_is_rejected(session) -> None:
    client, csrf = session
    config = create_config_for_sources(client, csrf, source_ids=[])
    updated = client.patch(
        f"/api/v1/configs/{config['id']}",
        headers=hw(csrf),
        json={"expected_revision": config["revision"], "name": "changed"},
    )
    assert updated.status_code == 200, updated.text
    stale = post_gen(client, csrf, {"config_id": config["id"], "config_revision": config["revision"], "targets": ["mihomo"], "retry_of": None})
    assert_error(stale, 409, "REVISION_CONFLICT")


def test_unknown_config_and_invalid_targets_are_rejected(session) -> None:
    client, csrf = session
    body = {"config_id": "ghost01", "config_revision": 1, "targets": ["mihomo"], "retry_of": None}
    assert_error(post_gen(client, csrf, body), 404, "NOT_FOUND")
    config = create_config_for_sources(client, csrf, source_ids=[])
    body = {"config_id": config["id"], "config_revision": config["revision"], "targets": ["mihomo", "mihomo"], "retry_of": None}
    assert_error(post_gen(client, csrf, body), 422, "INVALID_INPUT")
    body = {"config_id": config["id"], "config_revision": config["revision"], "targets": ["mihomo"], "retry_of": None, "unknown_field": True}
    assert post_gen(client, csrf, body).status_code == 422


def test_task_metadata_and_persisted_state_never_contain_secrets(session) -> None:
    client, csrf = session
    device = source_with_nodes(client, csrf)
    task_id = post_gen(client, csrf, gen_body([device])).json()["data"]["id"]
    task = wait_task(client, task_id)
    version = get_version(client, task["version_id"])
    for response in (
        get_task(client, task_id),
        client.get("/api/v1/generations", headers=h()),
        client.get(f"/api/v1/versions/{version['id']}", headers=h()),
    ):
        assert SYNTH_UUID not in response.text
        assert "vless://" not in response.text
    state_path = client.app.state.workspace.run_dir / "state.json"
    persisted = state_path.read_text(encoding="utf-8")
    assert SYNTH_UUID not in persisted
    assert "vless://" not in persisted


def test_write_failure_does_not_create_version_or_change_manifest(rig) -> None:
    client = rig({})
    csrf = login(client)
    device = source_with_nodes(client, csrf)
    client.app.state.generation.hooks["fail_write"] = ".yaml"
    response = post_gen(client, csrf, gen_body([device]))
    task = wait_task(client, response.json()["data"]["id"])
    assert task["state"] == "failed", task
    assert task["version_id"] is None


def test_config_changed_before_commit_marks_task_stale(rig) -> None:
    gate = threading.Event()
    client = rig({"gate_publishing": gate})
    csrf = login(client)
    inline = add_inline_source(client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}])
    config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    body = {"config_id": config["id"], "config_revision": config["revision"], "targets": ["mihomo"], "retry_of": None}
    task_id = post_gen(client, csrf, body).json()["data"]["id"]
    wait_stage(client, task_id, {"publishing"})
    changed = client.patch(
        f"/api/v1/configs/{config['id']}",
        headers=hw(csrf),
        json={"expected_revision": config["revision"], "name": "changed-before-commit"},
    )
    assert changed.status_code == 200, changed.text
    gate.set()
    task = wait_task(client, task_id)
    assert task["state"] == "failed", task
    assert any(item["code"] == "STALE_INPUT" for item in task["diagnostics"])


def test_list_generations_recent_first(session) -> None:
    client, csrf = session
    inline = add_inline_source(client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}])
    config1 = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    config2 = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    body1 = {"config_id": config1["id"], "config_revision": 1, "targets": ["mihomo"], "retry_of": None}
    body2 = {"config_id": config2["id"], "config_revision": 1, "targets": ["mihomo"], "retry_of": None}
    first = post_gen(client, csrf, body1).json()["data"]["id"]
    wait_task(client, first)
    second = post_gen(client, csrf, body2).json()["data"]["id"]
    wait_task(client, second)
    response = client.get("/api/v1/generations", headers=h())
    assert response.status_code == 200, response.text
    assert [item["id"] for item in response.json()["data"]["items"][:2]] == [second, first]

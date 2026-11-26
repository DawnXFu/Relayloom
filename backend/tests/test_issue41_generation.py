"""Behavioral HTTP coverage for per-target generation in issue #41."""
from __future__ import annotations

import hashlib
import threading
import time
import uuid

from proxy_converter.storage import releases as release_fs

from conftest import SYNTH_NODE_URI, h, hw
from test_generation import (
    add_inline_source,
    create_config_for_sources,
    login,
    wait_stage,
    wait_task,
)


def wait_after_first_target(client, task_id: str, stage: str) -> dict:
    deadline = time.monotonic() + 15.0
    while True:
        response = client.get(f"/api/v1/generations/{task_id}", headers=h())
        assert response.status_code == 200, response.text
        task = response.json()["data"]
        targets = task["targets"]
        node_links = next(
            (target for target in targets if target["target"] == "node_links"), None
        )
        if (
            task["version_id"]
            and targets[0]["target"] == "mihomo"
            and targets[0]["state"] == "succeeded"
            and node_links is not None
            and node_links["state"] == "running"
            and node_links["stage"] == stage
        ):
            return task
        if task["state"] in {"succeeded", "partial", "failed", "cancelled", "interrupted"}:
            raise AssertionError(f"task reached terminal state before {stage}: {task}")
        if time.monotonic() > deadline:
            raise AssertionError(f"task never reached target stage {stage}: {task}")
        time.sleep(0.02)


def test_omitted_targets_generates_all_targets_in_capability_order(session) -> None:
    client, csrf = session
    inline = add_inline_source(
        client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}]
    )
    config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    response = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": str(uuid.uuid4())},
        json={"config_id": config["id"], "config_revision": config["revision"]},
    )
    assert response.status_code == 202, response.text

    task = wait_task(client, response.json()["data"]["id"])
    assert task["state"] == "partial", task
    assert [target["target"] for target in task["targets"]] == [
        "mihomo",
        "node_links",
        "singbox",
    ]
    assert [target["state"] for target in task["targets"]] == [
        "succeeded",
        "succeeded",
        "failed",
    ]

    version = client.get(f"/api/v1/versions/{task['version_id']}", headers=h())
    assert version.status_code == 200, version.text
    version_data = version.json()["data"]
    assert set(version_data["targets"]) == {"mihomo", "singbox", "node_links"}
    assert version_data["targets"]["singbox"]["state"] == "failed"
    artifacts = version_data["artifacts"]
    assert {artifact["kind"] for artifact in artifacts} == {
        "mihomo_yaml",
        "nodes_text",
        "qr_png",
    }
    assert all(artifact["sha256"] for artifact in artifacts)


def test_requested_subset_uses_capability_order(session) -> None:
    client, csrf = session
    inline = add_inline_source(
        client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}]
    )
    config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    response = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": str(uuid.uuid4())},
        json={
            "config_id": config["id"],
            "config_revision": config["revision"],
            "targets": ["node_links", "mihomo"],
        },
    )
    assert response.status_code == 202, response.text
    task = wait_task(client, response.json()["data"]["id"])
    assert [target["target"] for target in task["targets"]] == [
        "mihomo",
        "node_links",
    ]
    assert all(target["state"] == "succeeded" for target in task["targets"]), task


def test_failed_target_does_not_block_later_target_or_publish_empty_files(rig) -> None:
    client = rig({"fail_write": ".yaml"})
    csrf = login(client)
    inline = add_inline_source(
        client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}]
    )
    config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    response = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": str(uuid.uuid4())},
        json={
            "config_id": config["id"],
            "config_revision": config["revision"],
        },
    )
    assert response.status_code == 202, response.text
    task = wait_task(client, response.json()["data"]["id"])
    assert task["state"] == "partial", task
    assert [(item["target"], item["state"]) for item in task["targets"]] == [
        ("mihomo", "failed"),
        ("node_links", "succeeded"),
        ("singbox", "failed"),
    ]
    assert all(
        item["target"] == "mihomo"
        for item in task["targets"][0]["diagnostics"]
    )
    singbox_target = next(
        item for item in task["targets"] if item["target"] == "singbox"
    )
    assert all(item["target"] == "singbox" for item in singbox_target["diagnostics"])

    version = client.get(f"/api/v1/versions/{task['version_id']}", headers=h())
    assert version.status_code == 200, version.text
    body = version.json()["data"]
    assert body["state"] == "complete"
    assert set(body["targets"]) == {"mihomo", "singbox", "node_links"}
    assert body["targets"]["mihomo"]["state"] == "failed"
    assert body["targets"]["singbox"]["state"] == "failed"
    assert body["targets"]["node_links"]["state"] == "succeeded"
    assert {artifact["target"] for artifact in body["artifacts"]} == {"node_links"}


def test_building_version_allows_artifact_download_but_not_bundle(rig) -> None:
    release_node_links = threading.Event()
    client = rig({"gate_node_links_staging": release_node_links})
    csrf = login(client)
    inline = add_inline_source(
        client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}]
    )
    config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    response = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": str(uuid.uuid4())},
        json={"config_id": config["id"], "config_revision": config["revision"]},
    )
    assert response.status_code == 202, response.text
    task = wait_after_first_target(
        client, response.json()["data"]["id"], "publishing"
    )
    assert task["version_id"]
    assert task["targets"][0]["state"] == "succeeded"
    cancel = client.post(
        f"/api/v1/generations/{task['id']}/cancel", headers=hw(csrf)
    )
    assert cancel.status_code == 409, cancel.text
    assert cancel.json()["error"]["code"] == "COMMIT_IN_PROGRESS"

    version_response = client.get(
        f"/api/v1/versions/{task['version_id']}", headers=h()
    )
    assert version_response.status_code == 200, version_response.text
    version = version_response.json()["data"]
    assert version["state"] == "building"
    artifact = next(item for item in version["artifacts"] if item["target"] == "mihomo")
    download = client.get(
        f"/api/v1/versions/{version['id']}/artifacts/{artifact['id']}", headers=h()
    )
    assert download.status_code == 200, download.text
    assert hashlib.sha256(download.content).hexdigest() == artifact["sha256"]

    bundle = client.get(f"/api/v1/versions/{version['id']}/bundle", headers=h())
    assert bundle.status_code == 409, bundle.text
    assert bundle.json()["error"]["code"] == "VERSION_BUILDING"

    release_node_links.set()
    completed = wait_task(client, task["id"])
    assert completed["state"] == "partial", completed
    assert [(item["target"], item["state"]) for item in completed["targets"]] == [
        ("mihomo", "succeeded"),
        ("node_links", "succeeded"),
        ("singbox", "failed"),
    ]
    bundle = client.get(f"/api/v1/versions/{version['id']}/bundle", headers=h())
    assert bundle.status_code == 200, bundle.text


def test_restart_preserves_published_target_and_interrupts_unfinished_target(rig) -> None:
    hold_node_links = threading.Event()
    first_client = rig({"gate_node_links_parsing": hold_node_links})
    csrf = login(first_client)
    inline = add_inline_source(
        first_client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}]
    )
    config = create_config_for_sources(first_client, csrf, source_ids=[inline["id"]])
    response = first_client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": str(uuid.uuid4())},
        json={"config_id": config["id"], "config_revision": config["revision"]},
    )
    assert response.status_code == 202, response.text
    task = wait_after_first_target(
        first_client, response.json()["data"]["id"], "preparing"
    )
    assert task["version_id"]
    version_id = task["version_id"]
    first_client.app.state.generation.abort()
    first_client.app.state.workspace.close()

    recovered_client = rig()
    login(recovered_client)
    recovered = recovered_client.get(f"/api/v1/generations/{task['id']}", headers=h())
    assert recovered.status_code == 200, recovered.text
    recovered_task = recovered.json()["data"]
    assert recovered_task["state"] == "interrupted", recovered_task
    assert any(
        diagnostic["code"] == "INTERRUPTED"
        and diagnostic.get("target") is None
        for diagnostic in recovered_task["diagnostics"]
    ), recovered_task
    assert [(item["target"], item["state"]) for item in recovered_task["targets"]] == [
        ("mihomo", "succeeded"),
        ("node_links", "interrupted"),
        ("singbox", "interrupted"),
    ]

    version_response = recovered_client.get(f"/api/v1/versions/{version_id}", headers=h())
    assert version_response.status_code == 200, version_response.text
    version = version_response.json()["data"]
    assert version["state"] == "complete"
    assert {item["target"] for item in version["artifacts"]} == {"mihomo"}
    for artifact in version["artifacts"]:
        download = recovered_client.get(
            f"/api/v1/versions/{version_id}/artifacts/{artifact['id']}", headers=h()
        )
        assert download.status_code == 200, download.text
        assert hashlib.sha256(download.content).hexdigest() == artifact["sha256"]
    bundle = recovered_client.get(f"/api/v1/versions/{version_id}/bundle", headers=h())
    assert bundle.status_code == 200, bundle.text


def test_retry_uses_new_task_and_version_for_failed_targets_only(rig) -> None:
    client = rig({"fail_write": ".yaml"})
    csrf = login(client)
    inline = add_inline_source(
        client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}]
    )
    config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    original_response = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": str(uuid.uuid4())},
        json={"config_id": config["id"], "config_revision": config["revision"]},
    )
    assert original_response.status_code == 202, original_response.text
    original = wait_task(client, original_response.json()["data"]["id"])
    assert original["state"] == "partial", original

    client.app.state.generation.hooks["fail_write"] = None
    successful_target_retry = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": str(uuid.uuid4())},
        json={
            "config_id": config["id"],
            "config_revision": config["revision"],
            "targets": ["node_links"],
            "retry_of": original["id"],
        },
    )
    assert successful_target_retry.status_code == 422

    retry_response = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": str(uuid.uuid4())},
        json={
            "config_id": config["id"],
            "config_revision": config["revision"],
            "targets": ["mihomo"],
            "retry_of": original["id"],
        },
    )
    assert retry_response.status_code == 202, retry_response.text
    retry = wait_task(client, retry_response.json()["data"]["id"])
    assert retry["id"] != original["id"]
    assert retry["state"] == "succeeded", retry
    assert [item["target"] for item in retry["targets"]] == ["mihomo"]
    assert retry["version_id"] != original["version_id"]

    original_version = client.get(
        f"/api/v1/versions/{original['version_id']}", headers=h()
    ).json()["data"]
    retry_version = client.get(
        f"/api/v1/versions/{retry['version_id']}", headers=h()
    ).json()["data"]
    assert {item["target"] for item in original_version["artifacts"]} == {"node_links"}
    assert {item["target"] for item in retry_version["artifacts"]} == {"mihomo"}


def test_cancel_after_first_publication_preserves_version_and_stops_next_target(rig) -> None:
    hold_node_links = threading.Event()
    client = rig({"gate_node_links_parsing": hold_node_links})
    csrf = login(client)
    inline = add_inline_source(
        client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}]
    )
    config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    response = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": str(uuid.uuid4())},
        json={"config_id": config["id"], "config_revision": config["revision"]},
    )
    assert response.status_code == 202, response.text
    task = wait_after_first_target(
        client, response.json()["data"]["id"], "preparing"
    )
    cancelled = client.post(
        f"/api/v1/generations/{task['id']}/cancel", headers=hw(csrf)
    )
    assert cancelled.status_code == 202, cancelled.text
    hold_node_links.set()

    completed = wait_task(client, task["id"])
    assert completed["state"] == "cancelled", completed
    assert [(item["target"], item["state"]) for item in completed["targets"]] == [
        ("mihomo", "succeeded"),
        ("node_links", "cancelled"),
        ("singbox", "cancelled"),
    ]
    version = client.get(
        f"/api/v1/versions/{task['version_id']}", headers=h()
    ).json()["data"]
    assert version["state"] == "complete"
    assert {item["target"] for item in version["artifacts"]} == {"mihomo"}


def test_all_targets_failed_does_not_create_version(rig) -> None:
    def fail_every_publication(_workspace):
        raise OSError("injected target commit failure")

    client = rig({"before_commit": fail_every_publication})
    csrf = login(client)
    inline = add_inline_source(
        client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}]
    )
    config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    response = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": str(uuid.uuid4())},
        json={"config_id": config["id"], "config_revision": config["revision"]},
    )
    assert response.status_code == 202, response.text
    task = wait_task(client, response.json()["data"]["id"])
    assert task["state"] == "failed", task
    assert task["version_id"] is None
    assert [item["state"] for item in task["targets"]] == ["failed", "failed", "failed"]
    versions = client.get("/api/v1/versions", headers=h())
    assert versions.status_code == 200, versions.text
    assert versions.json()["data"]["items"] == []


def test_restart_reports_corrupt_published_target_artifact(rig) -> None:
    hold_node_links = threading.Event()
    first_client = rig({"gate_node_links_parsing": hold_node_links})
    csrf = login(first_client)
    inline = add_inline_source(
        first_client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}]
    )
    config = create_config_for_sources(first_client, csrf, source_ids=[inline["id"]])
    response = first_client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": str(uuid.uuid4())},
        json={"config_id": config["id"], "config_revision": config["revision"]},
    )
    assert response.status_code == 202, response.text
    task = wait_after_first_target(
        first_client, response.json()["data"]["id"], "preparing"
    )
    version = first_client.app.state.workspace.state["versions"][task["version_id"]]
    artifact = version["artifacts"][0]
    artifact_path = release_fs.resolve_artifact(
        first_client.app.state.workspace.run_dir,
        task["version_id"],
        artifact["_path"],
    )
    first_client.app.state.generation.abort()
    artifact_path.write_bytes(b"corrupt artifact")
    first_client.app.state.workspace.close()

    recovered_client = rig()
    login(recovered_client)
    recovered = recovered_client.get(f"/api/v1/generations/{task['id']}", headers=h())
    assert recovered.status_code == 200, recovered.text
    recovered_task = recovered.json()["data"]
    assert recovered_task["state"] == "interrupted", recovered_task
    assert any(
        diagnostic["code"] == "RECOVERY_ARTIFACT_CORRUPT"
        and diagnostic["target"] == "mihomo"
        for diagnostic in recovered_task["diagnostics"]
    ), recovered_task
    download = recovered_client.get(
        f"/api/v1/versions/{task['version_id']}/artifacts/{artifact['id']}", headers=h()
    )
    assert download.status_code == 422, download.text
    assert download.json()["error"]["code"] == "ARTIFACT_CORRUPT"


def test_restart_interrupts_task_after_all_targets_finish_before_finalization(rig) -> None:
    client = rig()
    csrf = login(client)
    inline = add_inline_source(
        client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}]
    )
    config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    response = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": str(uuid.uuid4())},
        json={
            "config_id": config["id"],
            "config_revision": config["revision"],
            "targets": ["mihomo", "node_links"],
        },
    )
    assert response.status_code == 202, response.text
    finished = wait_task(client, response.json()["data"]["id"])
    assert finished["state"] == "succeeded", finished
    assert all(target["state"] == "succeeded" for target in finished["targets"])

    workspace = client.app.state.workspace
    with workspace.transaction() as state:
        persisted_task = state["tasks"][finished["id"]]
        persisted_task["state"] = "running"
        persisted_task["stage"] = "publishing"
        persisted_task["_stage"] = "committing"
        state["versions"][finished["version_id"]]["state"] = "building"
    client.app.state.generation.abort()
    workspace.close()

    recovered_client = rig()
    login(recovered_client)
    recovered_response = recovered_client.get(
        f"/api/v1/generations/{finished['id']}", headers=h()
    )
    assert recovered_response.status_code == 200, recovered_response.text
    recovered_task = recovered_response.json()["data"]
    assert recovered_task["state"] == "interrupted", recovered_task
    assert any(
        diagnostic["code"] == "INTERRUPTED" and diagnostic.get("target") is None
        for diagnostic in recovered_task["diagnostics"]
    ), recovered_task
    assert [target["state"] for target in recovered_task["targets"]] == [
        "succeeded",
        "succeeded",
    ]

    version_response = recovered_client.get(
        f"/api/v1/versions/{finished['version_id']}", headers=h()
    )
    assert version_response.status_code == 200, version_response.text
    version = version_response.json()["data"]
    assert version["state"] == "complete"
    for artifact in version["artifacts"]:
        download = recovered_client.get(
            f"/api/v1/versions/{version['id']}/artifacts/{artifact['id']}", headers=h()
        )
        assert download.status_code == 200, download.text
        assert hashlib.sha256(download.content).hexdigest() == artifact["sha256"]

"""Issue #40: configuration-bound, device-independent Mihomo delivery."""
from __future__ import annotations

from uuid import uuid4

import yaml

from conftest import SYNTH_NODE_URI, SYNTH_NODE_URI_2, h, hw
from proxy_converter.core.regions import region_filter
from test_generation import add_inline_source, login, wait_task


def test_config_generation_pins_inputs_and_downloads_mihomo(session) -> None:
    client, csrf = session
    inline = add_inline_source(
        client,
        csrf,
        [
            {"alias": "JP-inline", "uri": SYNTH_NODE_URI},
            {"alias": "SG-inline", "uri": SYNTH_NODE_URI_2},
        ],
        name="inline-source",
    )
    updated_inline = client.patch(
        f"/api/v1/sources/{inline['id']}",
        headers=hw(csrf),
        json={"expected_revision": inline["revision"], "regions": ["JP"]},
    )
    assert updated_inline.status_code == 200, updated_inline.text

    subscription_response = client.post(
        "/api/v1/sources",
        headers=hw(csrf),
        json={
            "kind": "subscription",
            "name": "dynamic-source",
            "url": "https://provider.example.invalid/subscription.yaml",
        },
    )
    assert subscription_response.status_code == 201, subscription_response.text
    subscription = subscription_response.json()["data"]
    updated_subscription = client.patch(
        f"/api/v1/sources/{subscription['id']}",
        headers=hw(csrf),
        json={
            "expected_revision": subscription["revision"],
            "regions": ["JP"],
            "excluded": ["source-exclusion"],
        },
    )
    assert updated_subscription.status_code == 200, updated_subscription.text

    policy = client.get("/api/v1/policies/current", headers=h())
    assert policy.status_code == 200, policy.text
    policy_revision = policy.json()["data"]["revision"]
    config_response = client.post(
        "/api/v1/configs",
        headers=hw(csrf),
        json={
            "name": "mihomo-config",
            "policy_revision": policy_revision,
            "sources": [
                {
                    "source_id": subscription["id"],
                    "regions": ["SG"],
                    "excluded": ["config-exclusion"],
                },
                {"source_id": inline["id"], "regions": ["SG"]},
            ],
        },
    )
    assert config_response.status_code == 201, config_response.text
    config = config_response.json()["data"]

    response = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": str(uuid4())},
        json={
            "config_id": config["id"],
            "config_revision": config["revision"],
            "targets": ["mihomo"],
            "retry_of": None,
        },
    )
    assert response.status_code == 202, response.text
    task = wait_task(client, response.json()["data"]["id"])
    assert task["state"] == "succeeded", task
    assert task["snapshot_revisions"]["config_id"] == config["id"]
    assert task["snapshot_revisions"]["config_revision"] == config["revision"]
    version_id = task["version_id"]
    assert version_id

    version_response = client.get(f"/api/v1/versions/{version_id}", headers=h())
    assert version_response.status_code == 200, version_response.text
    version = version_response.json()["data"]
    assert version["config_id"] == config["id"]
    assert version["config_revision"] == config["revision"]
    artifact = next(item for item in version["artifacts"] if item["kind"] == "mihomo_yaml")
    download = client.get(
        f"/api/v1/versions/{version_id}/artifacts/{artifact['id']}", headers=h()
    )
    assert download.status_code == 200, download.text
    assert download.headers["cache-control"] == "no-store"
    document = yaml.safe_load(download.content)
    provider = document["proxy-providers"][subscription["id"]]
    assert provider["filter"] == region_filter(["SG"])
    assert provider["exclude-filter"] == r"^(?:config\-exclusion)$"
    assert provider["override"]["additional-prefix"].startswith("[dynamic-source]")
    assert [proxy["name"] for proxy in document["proxies"]] == ["SG-inline"]
    assert document["rules"][-1] == "MATCH,REJECT"
    assert all(group.get("empty-fallback") == "REJECT" for group in document["proxy-groups"])

    assert client.delete(
        f"/api/v1/configs/{config['id']}", headers=hw(login(client))
    ).status_code == 409


def test_generation_rejects_stale_config_revision(session) -> None:
    client, csrf = session
    policy = client.get("/api/v1/policies/current", headers=h()).json()["data"]
    created = client.post(
        "/api/v1/configs",
        headers=hw(csrf),
        json={"name": "revision-check", "policy_revision": policy["revision"], "sources": []},
    )
    assert created.status_code == 201, created.text
    config = created.json()["data"]
    updated = client.patch(
        f"/api/v1/configs/{config['id']}",
        headers=hw(csrf),
        json={"expected_revision": config["revision"], "name": "revision-check-updated"},
    )
    assert updated.status_code == 200, updated.text
    assert updated.json()["data"]["revision"] == config["revision"] + 1

    stale = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": str(uuid4())},
        json={
            "config_id": config["id"],
            "config_revision": config["revision"],
            "targets": ["mihomo"],
            "retry_of": None,
        },
    )
    assert stale.status_code == 409, stale.text
    assert stale.json()["error"]["code"] == "REVISION_CONFLICT"

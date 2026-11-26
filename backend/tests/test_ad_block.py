"""Saved policies retain the legacy flag and receive a generation warning."""
import copy

import pytest
import yaml

from conftest import h
from test_generation import gen_body, get_version, post_gen, source_with_nodes, wait_task
from test_policy import save_doc


def _generate(client, csrf, policy_revision: int) -> tuple[dict, dict]:
    """Run one generation and return ``(task, mihomo config)``."""
    device = source_with_nodes(client, csrf)
    resp = post_gen(client, csrf, gen_body([device], policy_revision=policy_revision))
    assert resp.status_code == 202, resp.text
    task = wait_task(client, resp.json()["data"]["id"])
    assert task["state"] == "succeeded", task
    release = get_version(client, task["version_id"])
    artifact = next(a for a in release["artifacts"] if a["kind"] == "mihomo_yaml")
    resp = client.get(
        f"/api/v1/versions/{release['id']}/artifacts/{artifact['id']}", headers=h()
    )
    assert resp.status_code == 200, resp.text
    return task, yaml.safe_load(resp.content)



@pytest.mark.parametrize("enabled", [False, True])
def test_legacy_ad_block_flag_does_not_inject_rules(session, enabled):
    client, csrf = session
    current = client.get("/api/v1/policies/current", headers=h()).json()["data"]
    assert current["document"]["ad_block"] is False
    document = copy.deepcopy(current["document"])
    document["ad_block"] = enabled
    document["ordered_rules"].insert(0, {
        "type": "domain", "value": "blocked.example.invalid", "target": "REJECT",
    })
    saved = save_doc(client, csrf, current["revision"], document)
    assert saved.status_code == 200, saved.text
    reread = client.get("/api/v1/policies/current", headers=h()).json()["data"]
    assert reread["document"]["ad_block"] is enabled

    task, config = _generate(client, csrf, reread["revision"])
    notices = [item for item in task["diagnostics"] if item["code"] == "AD_BLOCK_RETIRED"]
    assert len(notices) == int(enabled)
    assert "DOMAIN,blocked.example.invalid,REJECT" in config["rules"]
    assert "DOMAIN-KEYWORD,admarvel,REJECT" not in config["rules"]

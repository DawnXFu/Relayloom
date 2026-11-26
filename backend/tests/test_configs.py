"""Issue #40: saved configuration records survive backend restarts."""
from __future__ import annotations

from conftest import SYNTH_NODE_URI, h, hw
from test_generation import add_inline_source, login


def test_config_crud_preserves_order_and_reopens(rig) -> None:
    first = rig()
    with first as client:
        csrf = login(client)
        source_a = add_inline_source(
            client, csrf, [{"alias": "a", "uri": SYNTH_NODE_URI}], name="source-a"
        )
        source_b = add_inline_source(
            client, csrf, [{"alias": "b", "uri": SYNTH_NODE_URI}], name="source-b"
        )

        created = client.post(
            "/api/v1/configs",
            headers=hw(csrf),
            json={
                "name": "work",
                "policy_revision": 1,
                "sources": [
                    {
                        "source_id": source_b["id"],
                        "regions": ["JP"],
                        "excluded": ["config-owned-exclusion"],
                    },
                    {"source_id": source_a["id"]},
                ],
            },
        )
        assert created.status_code == 201, created.text
        config = created.json()["data"]
        config_id = config["id"]
        assert config["revision"] == 1
        assert [item["source_id"] for item in config["sources"]] == [
            source_b["id"], source_a["id"]
        ]
        assert config["sources"][0]["regions"] == ["JP"]
        assert config["sources"][0]["excluded"] == ["config-owned-exclusion"]

        updated = client.patch(
            f"/api/v1/configs/{config_id}",
            headers=hw(csrf),
            json={"expected_revision": 1, "name": "work-updated"},
        )
        assert updated.status_code == 200, updated.text
        assert updated.json()["data"]["revision"] == 2
        client.close()

    reopened = rig()
    with reopened as client:
        csrf = login(client)
        read_back = client.get(f"/api/v1/configs/{config_id}", headers=h())
        assert read_back.status_code == 200, read_back.text
        data = read_back.json()["data"]
        assert data["name"] == "work-updated"
        assert data["revision"] == 2
        assert [item["source_id"] for item in data["sources"]] == [
            source_b["id"], source_a["id"]
        ]
        deleted = client.delete(f"/api/v1/configs/{config_id}", headers=hw(login(client)))
        assert deleted.status_code == 204, deleted.text
        assert client.get(f"/api/v1/configs/{config_id}", headers=h()).status_code == 404

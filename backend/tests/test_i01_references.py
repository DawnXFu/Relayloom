"""I01: the object/reference model and the deletion guards built on it.

The pure cases pin the extractor contract (objects, edges, dangling edges,
stability); the service cases pin what a user sees — a source that a saved
configuration still names cannot be deleted, while an unreferenced one can, and
the 409 leaves the record and its sealed URL in place.
"""
from __future__ import annotations

import copy
import json

import pytest

from relayloom.core.references import (
    KIND_CONFIG,
    KIND_POLICY_REVISION,
    KIND_SOURCE,
    KIND_TASK,
    KIND_VERSION,
    ObjectRef,
    counts,
    dangling_references,
    is_referenced,
    object_refs,
    referrers,
    references,
    snapshot,
)
from relayloom.storage.workspace import Workspace
from conftest import SYNTH_NODE_URI, h, hw


def _state(**overrides) -> dict:
    """A minimal state document with one of every object (shapes only)."""
    state = {
        "schema": 2,
        "policy": {
            "revision": 2,
            "document": {"version": "synth"},
            "updated_at": "2026-01-01T00:00:00Z",
            "versions": [
                {"revision": 1, "is_current": False, "created_at": "2026-01-01T00:00:00Z"},
                {"revision": 2, "is_current": True, "created_at": "2026-01-01T00:00:00Z"},
            ],
        },
        "source_book": {
            "revision": 3,
            "items": [{"id": "s1", "kind": "inline", "revision": 1}],
        },
        "configs": {
            "c1": {
                "id": "c1",
                "revision": 1,
                "policy_revision": 1,
                "sources": [{"source_id": "s1"}],
            }
        },
        "versions": {
            "v1": {
                "id": "v1",
                "task_id": "t1",
                "config_id": "c1",
                "policy_revision": 1,
                "artifacts": [{"id": "a1", "sha256": "00", "_path": "x.yaml"}],
            }
        },
        "tasks": {
            "t1": {
                "id": "t1",
                "state": "succeeded",
                "version_id": "v1",
                "_config_id": "c1",
            }
        },
    }
    state.update(overrides)
    return state


# ---------------------------------------------------------------- pure model


def test_snapshot_lists_every_object_and_edge() -> None:
    state = _state()
    assert counts(state) == {
        KIND_SOURCE: 1,
        KIND_CONFIG: 1,
        KIND_POLICY_REVISION: 2,
        KIND_VERSION: 1,
        KIND_TASK: 1,
    }
    edges = {(edge.source.kind, edge.source.id, edge.field, edge.target.kind, edge.target.id)
             for edge in references(state)}
    assert edges == {
        ("config", "c1", "sources", "source", "s1"),
        ("config", "c1", "policy_revision", "policy_revision", "1"),
        ("version", "v1", "config_id", "config", "c1"),
        ("version", "v1", "policy_revision", "policy_revision", "1"),
        ("version", "v1", "task_id", "task", "t1"),
        ("task", "t1", "config_id", "config", "c1"),
        ("task", "t1", "version_id", "version", "v1"),
    }
    assert dangling_references(state) == []


def test_snapshot_omits_absent_optional_fields() -> None:
    """A queued task has no version, a config may hold no sources."""
    state = _state()
    state["tasks"]["t1"]["version_id"] = None
    state["configs"]["c1"]["sources"] = []
    edges = {(edge.source.id, edge.field) for edge in references(state)}
    assert ("t1", "version_id") not in edges
    assert ("c1", "sources") not in edges
    assert ("t1", "config_id") in edges


def test_task_reference_falls_back_to_snapshot_revisions() -> None:
    """Migrated tasks carry the config link only in snapshot_revisions."""
    state = _state()
    task = state["tasks"]["t1"]
    task.pop("_config_id")
    task["snapshot_revisions"] = {"config_id": "c1", "policy_revision": 1}
    assert ("task", "t1", "config_id", "config", "c1") in {
        (edge.source.kind, edge.source.id, edge.field, edge.target.kind, edge.target.id)
        for edge in references(state)
    }


def test_missing_target_is_reported_as_dangling() -> None:
    state = _state()
    state["configs"]["c1"]["sources"] = [{"source_id": "s-gone"}]
    dangling = dangling_references(state)
    assert [edge.as_dict() for edge in dangling] == [
        {
            "from": {"kind": KIND_CONFIG, "id": "c1"},
            "field": "sources",
            "to": {"kind": KIND_SOURCE, "id": "s-gone"},
        }
    ]


def test_referrers_and_is_referenced_agree() -> None:
    state = _state()
    edges = referrers(state, ObjectRef(KIND_SOURCE, "s1"))
    assert [(edge.source.kind, edge.source.id) for edge in edges] == [(KIND_CONFIG, "c1")]
    assert is_referenced(state, KIND_SOURCE, "s1")
    assert not is_referenced(state, KIND_SOURCE, "s2")
    # A version pins the policy revision it was built from.
    assert is_referenced(state, KIND_POLICY_REVISION, 1)
    assert not is_referenced(state, KIND_POLICY_REVISION, 2)
    assert is_referenced(state, KIND_VERSION, "v1")
    assert is_referenced(state, KIND_CONFIG, "c1")


def test_snapshot_is_deterministic_across_key_order() -> None:
    """Evidence must compare equal after a JSON round-trip reorders keys."""
    state = _state()
    reordered = json.loads(json.dumps(state, sort_keys=True))
    reordered = {key: reordered[key] for key in reversed(list(reordered))}
    assert snapshot(state) == snapshot(reordered)
    assert snapshot(copy.deepcopy(state)) == snapshot(state)


def test_snapshot_holds_no_secrets_or_paths() -> None:
    """The evidence document is reportable: ids only, never payload."""
    state = _state()
    state["source_book"]["items"][0]["url_sealed"] = "v1.c2VhbGVk"
    state["source_book"]["items"][0]["masked_url"] = "https://a.example.invalid/…"
    rendered = json.dumps(snapshot(state))
    assert "v1." not in rendered
    assert "example.invalid" not in rendered
    assert "releases" not in rendered


def test_empty_state_has_no_objects() -> None:
    assert object_refs({}) == []
    assert references({}) == []
    assert snapshot({}) == {"objects": [], "references": [], "dangling": []}


# ------------------------------------------------------------- HTTP surface


def _create_inline(client, csrf, name: str = "i01-inline") -> dict:
    resp = client.post(
        "/api/v1/sources",
        headers=hw(csrf),
        json={"kind": "inline", "name": name, "nodes": [{"alias": "n1", "uri": SYNTH_NODE_URI}]},
    )
    assert resp.status_code == 201, resp.text
    return resp.json()["data"]


def _create_config(client, csrf, source_id: str, policy_revision: int) -> dict:
    resp = client.post(
        "/api/v1/configs",
        headers=hw(csrf),
        json={
            "name": "i01-config",
            "policy_revision": policy_revision,
            "sources": [{"source_id": source_id}],
        },
    )
    assert resp.status_code == 201, resp.text
    return resp.json()["data"]


def test_delete_referenced_source_conflicts_and_keeps_the_record(session) -> None:
    client, csrf = session
    source = _create_inline(client, csrf)
    policy = client.get("/api/v1/policies/current", headers=h()).json()["data"]
    config = _create_config(client, csrf, source["id"], policy["revision"])
    before = client.get(f"/api/v1/sources/{source['id']}", headers=h()).json()["data"]

    resp = client.delete(
        f"/api/v1/sources/{source['id']}?expected_revision={source['revision']}",
        headers=hw(csrf),
    )

    assert resp.status_code == 409, resp.text
    error = resp.json()["error"]
    assert error["code"] == "SOURCE_IN_USE"
    assert error["details"][0]["message"].endswith(config["id"] + ".")
    # Nothing was removed and the sealed URL was not rotated.
    assert client.get(f"/api/v1/sources/{source['id']}", headers=h()).status_code == 200
    after = client.get(f"/api/v1/sources/{source['id']}", headers=h()).json()["data"]
    assert after == before


def test_config_deleted_then_source_can_be_deleted(session) -> None:
    """The guard tracks the live reference set, not history."""
    client, csrf = session
    source = _create_inline(client, csrf)
    policy = client.get("/api/v1/policies/current", headers=h()).json()["data"]
    config = _create_config(client, csrf, source["id"], policy["revision"])
    assert client.delete(f"/api/v1/configs/{config['id']}", headers=hw(csrf)).status_code == 204

    current = client.get(f"/api/v1/sources/{source['id']}", headers=h()).json()["data"]
    resp = client.delete(
        f"/api/v1/sources/{source['id']}?expected_revision={current['revision']}",
        headers=hw(csrf),
    )
    assert resp.status_code == 204, resp.text
    assert client.get(f"/api/v1/sources/{source['id']}", headers=h()).status_code == 404


def test_policy_revision_pinned_by_a_version_cannot_be_deleted(session) -> None:
    """A published version records the revision it was built from."""
    client, csrf = session
    body = {
        "expected_revision": 1,
        "document": {
            "version": "synth-v2",
            "groups": [],
            "ordered_rules": [{"type": "match", "target": "DIRECT"}],
            "dns_intent": {
                "default_resolvers": ["https://dns.example.invalid/resolve"],
                "private_domains": ["lan.example.invalid"],
                "proxy_resolution": "client_supported_proxy",
                "ipv6": False,
            },
            "rule_sources": [],
        },
    }
    saved = client.put("/api/v1/policies/current", headers=hw(csrf), json=body)
    assert saved.status_code == 200, saved.text

    workspace: Workspace = client.app.state.workspace
    with workspace.transaction() as state:
        state.setdefault("versions", {})["v-i01"] = {
            "id": "v-i01",
            "task_id": None,
            "config_id": "c-absent",
            "policy_revision": 1,
            "state": "complete",
            "targets": {},
            "artifacts": [],
            "created_at": "2026-01-01T00:00:00Z",
        }

    resp = client.delete("/api/v1/policies/versions/1", headers=hw(csrf))
    assert resp.status_code == 409, resp.text
    assert resp.json()["error"]["code"] == "REVISION_CONFLICT"
    revisions = {
        version["revision"]
        for version in client.get("/api/v1/policies/versions", headers=h()).json()["data"]["items"]
    }
    assert revisions == {1, 2}

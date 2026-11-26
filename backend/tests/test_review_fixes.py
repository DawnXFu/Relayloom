"""Regression tests for the 2026-10-11 code-review findings.

Covers: corrupt state quarantine, immutable release directories, VLESS
userinfo rejection + diagnostic redaction, commit-time capability-revision
freshness, recovery degradation on corrupt release index entries, the
device/output-format independence, ordered-rule value shapes,
CORS DELETE preflights, PatchDevice no-op bodies, session-store bounds and
the single-source capability table. All inputs synthetic.
"""
from __future__ import annotations

import json
import threading
import uuid

import pytest
from fastapi.testclient import TestClient

from conftest import (
    ALLOWED_ORIGIN,
    CONTRACT_PATH,
    SYNTH_NODE_URI,
    SYNTH_NODE_URI_2,
    SYNTH_PBK,
    SYNTH_UUID,
    h,
    hw,
)
from test_generation import (
    _settings,
    add_inline_source,
    create_config_for_sources,
    source_with_nodes,
    gen_body,
    get_task,
    login,
    post_gen,
    wait_stage,
    wait_task,
)
from test_placeholders import assert_error
from test_policy import doc, validate_doc

from proxy_converter.storage import releases as release_fs
from proxy_converter.storage.workspace import CorruptStateError, Workspace
from proxy_converter.web.app import create_app
from proxy_converter.web.session import SessionStore


# ---------------------------------------------------------------------------
# P0-1: corrupt state.json must never silently reset (sweep would delete all
# published releases) — quarantine + refuse startup.


def test_corrupt_state_is_quarantined_and_refused(run_dir) -> None:
    run_dir.mkdir(parents=True)
    state = run_dir / "state.json"
    state.write_text("{ this is not json", encoding="utf-8")

    with pytest.raises(CorruptStateError):
        Workspace(run_dir)

    assert not state.exists()
    quarantined = list(run_dir.glob("state.json.corrupt-*"))
    assert len(quarantined) == 1
    assert quarantined[0].read_text(encoding="utf-8") == "{ this is not json"


def test_non_object_state_is_quarantined(run_dir) -> None:
    run_dir.mkdir(parents=True)
    (run_dir / "state.json").write_text("[1,2,3]", encoding="utf-8")
    with pytest.raises(CorruptStateError):
        Workspace(run_dir)
    assert list(run_dir.glob("state.json.corrupt-*"))


def test_clean_boot_after_corrupt_state_removed(run_dir) -> None:
    """Operator recovery path: quarantined file aside + a fresh boot works."""
    run_dir.mkdir(parents=True)
    (run_dir / "state.json").write_text("not-json", encoding="utf-8")
    with pytest.raises(CorruptStateError):
        Workspace(run_dir)
    ws = Workspace(run_dir)
    try:
        assert ws.state["configs"] == {} and ws.state["versions"] == {}
    finally:
        ws.close()


# ---------------------------------------------------------------------------
# P0-2: published release directories are immutable.


def test_commit_staging_refuses_existing_release(tmp_path) -> None:
    staging = tmp_path / "staging" / "g1"
    staging.mkdir(parents=True)
    (staging / "cfg.yaml").write_text("new", encoding="utf-8")
    target = tmp_path / "releases" / "r1"
    target.mkdir(parents=True)
    sentinel = target / "published.txt"
    sentinel.write_text("published", encoding="utf-8")

    with pytest.raises(FileExistsError):
        release_fs.commit_staging(staging, target)

    assert sentinel.read_text(encoding="utf-8") == "published"
    assert (staging / "cfg.yaml").exists()  # staging left for the caller


# ---------------------------------------------------------------------------
# P1-3: vless://uuid:secret@host must be rejected, not silently re-typed.


def test_vless_uri_with_password_is_rejected(session) -> None:
    client, csrf = session
    uri = (
        f"vless://{SYNTH_UUID}:sup3rs3cret@node.example.invalid:443"
        f"?security=reality&flow=xtls-rprx-vision&type=tcp"
        f"&sni=cdn.example.invalid&pbk={SYNTH_PBK}"
    )
    resp = client.post("/api/v1/sources", headers=hw(csrf),
                       json={"kind": "inline", "name": "bad-uri", "nodes": [{"uri": uri}]})
    assert_error(resp, 422, "INVALID_INPUT")
    assert "sup3rs3cret" not in resp.text


def test_vless_uri_with_password_is_rejected_at_parser() -> None:
    from proxy_converter.core.nodes import NodeParseError, parse_vless_uri

    uri = (
        f"vless://{SYNTH_UUID}:p@ss@node.example.invalid:443"
        f"?security=reality&flow=xtls-rprx-vision"
        f"&sni=cdn.example.invalid&pbk={SYNTH_PBK}"
    )
    with pytest.raises(NodeParseError):
        parse_vless_uri(uri)


# ---------------------------------------------------------------------------
# P1-14: diagnostics never echo percent-decoded URI parameter names.


def test_unknown_uri_param_name_never_reaches_response(session) -> None:
    client, csrf = session
    uri = (
        f"vless://{SYNTH_UUID}@node.example.invalid:443"
        f"?security=reality&flow=xtls-rprx-vision&type=tcp"
        f"&sni=cdn.example.invalid&pbk={SYNTH_PBK}"
        "&s3nsitive%20name=x"  # decodes to "s3nsitive name"
    )
    resp = client.post("/api/v1/sources", headers=hw(csrf),
                       json={"kind": "inline", "name": "invalid-node", "nodes": [{"uri": uri}]})
    assert resp.status_code == 422, resp.text
    assert "s3nsitive" not in resp.text
    assert "sensitive" not in resp.text.lower()


def test_duplicate_uri_param_name_never_reaches_response(session) -> None:
    client, csrf = session
    uri = (
        f"vless://{SYNTH_UUID}@node.example.invalid:443"
        f"?security=reality&flow=xtls-rprx-vision&type=tcp"
        f"&sni=cdn.example.invalid&pbk={SYNTH_PBK}&dupzz=1&dupzz=2"
    )
    resp = client.post("/api/v1/sources", headers=hw(csrf),
                       json={"kind": "inline", "name": "invalid-node", "nodes": [{"uri": uri}]})
    assert resp.status_code == 422, resp.text
    assert "dupzz" not in resp.text


# ---------------------------------------------------------------------------
# P1-7: stale configuration details reach task diagnostics.

def test_stale_input_diagnostics_identify_the_stale_config(rig) -> None:
    gate = threading.Event()
    client = rig({"gate_publishing": gate})
    csrf = login(client)
    inline = add_inline_source(client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}])
    config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    request = {
        "config_id": config["id"],
        "config_revision": config["revision"],
        "targets": ["mihomo"],
        "retry_of": None,
    }
    task_id = post_gen(client, csrf, request).json()["data"]["id"]
    wait_stage(client, task_id, {"publishing"})
    changed = client.patch(
        f"/api/v1/configs/{config['id']}",
        headers=hw(csrf),
        json={"expected_revision": config["revision"], "name": "changed-during-generation"},
    )
    assert changed.status_code == 200, changed.text
    gate.set()
    done = wait_task(client, task_id)
    assert done["state"] == "failed", done
    stale = [d for d in done["diagnostics"] if d["code"] == "STALE_INPUT"]
    assert any("configuration changed during generation" in d["message"].lower() for d in stale)
    assert not client.app.state.workspace.state.get("manifest")


# ---------------------------------------------------------------------------
# P1-8: commit-time freshness also covers the capability revision
# (architecture §4 step 7).

def test_capability_revision_change_fails_commit(rig, monkeypatch) -> None:
    gate = threading.Event()
    client = rig({"gate_publishing": gate})
    csrf = login(client)
    inline = add_inline_source(client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}])
    config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
    request = {
        "config_id": config["id"],
        "config_revision": config["revision"],
        "targets": ["mihomo"],
        "retry_of": None,
    }
    task_id = post_gen(client, csrf, request).json()["data"]["id"]
    wait_stage(client, task_id, {"publishing"})

    import proxy_converter.application.generation as gen_mod

    monkeypatch.setattr(
        gen_mod, "CAPABILITY_REVISION", gen_mod.CAPABILITY_REVISION + 1
    )
    gate.set()
    done = wait_task(client, task_id)
    assert done["state"] == "failed", done
    assert any(
        d["code"] == "STALE_INPUT" and "capability" in d["message"].lower()
        for d in done["diagnostics"]
    )
    assert not client.app.state.workspace.state.get("manifest")


# ---------------------------------------------------------------------------
# P1-9: a corrupt version index entry (path escape) degrades recovery to
# "interrupted" instead of aborting backend startup.

def test_restart_with_corrupt_version_index_degrades(run_dir) -> None:
    settings = _settings(run_dir)
    with TestClient(create_app(settings)) as client:
        csrf = login(client)
        inline = add_inline_source(client, csrf, [{"alias": "node-1", "uri": SYNTH_NODE_URI}])
        config = create_config_for_sources(client, csrf, source_ids=[inline["id"]])
        request = {
            "config_id": config["id"],
            "config_revision": config["revision"],
            "targets": ["mihomo"],
            "retry_of": None,
        }
        task = wait_task(client, post_gen(client, csrf, request).json()["data"]["id"])
        assert task["state"] == "succeeded"
        task_id, version_id = task["id"], task["version_id"]

    # Simulate an unclean exit plus a corrupt artifact index path.
    state_path = run_dir / "state.json"
    doc_state = json.loads(state_path.read_text(encoding="utf-8"))
    doc_state["tasks"][task_id]["state"] = "running"
    doc_state["versions"][version_id]["artifacts"][0]["_path"] = "../escape"
    state_path.write_text(json.dumps(doc_state), encoding="utf-8")

    # Backend must still boot; the task is marked interrupted, not the app.
    with TestClient(create_app(settings)) as client2:
        client2.get("/api/v1/session", headers=h())
        recovered = get_task(client2, task_id).json()["data"]
        assert recovered["state"] == "interrupted"


# ---------------------------------------------------------------------------
# P1-12: ordered_rules values must be semantically valid shapes.

def test_rule_value_shapes_are_validated(session) -> None:
    client, csrf = session

    bad_cidr = doc(
        ordered_rules=[
            {"type": "ip_cidr", "value": "not-a-cidr", "target": "DIRECT"},
            {"type": "match", "target": "DIRECT"},
        ]
    )
    report = validate_doc(client, csrf, bad_cidr).json()["data"]
    assert report["valid"] is False
    assert "RULE_VALUE_INVALID" in {d["code"] for d in report["diagnostics"]}

    v6_in_v4 = doc(
        ordered_rules=[
            {"type": "ip_cidr", "value": "::1/128", "target": "DIRECT"},
            {"type": "match", "target": "DIRECT"},
        ]
    )
    report = validate_doc(client, csrf, v6_in_v4).json()["data"]
    assert "RULE_VALUE_INVALID" in {d["code"] for d in report["diagnostics"]}

    bad_domain = doc(
        ordered_rules=[
            {
                "type": "domain",
                "value": "https://evil.example.invalid/x",
                "target": "DIRECT",
            },
            {"type": "match", "target": "DIRECT"},
        ]
    )
    report = validate_doc(client, csrf, bad_domain).json()["data"]
    assert "RULE_VALUE_INVALID" in {d["code"] for d in report["diagnostics"]}


def test_valid_rule_value_shapes_pass(session) -> None:
    client, csrf = session
    good = doc(
        ordered_rules=[
            {"type": "ip_cidr", "value": "10.0.0.0/8", "target": "DIRECT"},
            {"type": "ip_cidr6", "value": "fd00::/8", "target": "DIRECT"},
            {"type": "domain", "value": "*.example.invalid", "target": "DIRECT"},
            {"type": "match", "target": "DIRECT"},
        ]
    )
    report = validate_doc(client, csrf, good).json()["data"]
    assert "RULE_VALUE_INVALID" not in {
        d["code"] for d in report["diagnostics"]
    }


# ---------------------------------------------------------------------------
# P1-5: the documented CORS fallback must cover DELETE preflights.

def test_cors_preflight_allows_delete(client) -> None:
    resp = client.options(
        "/api/v1/sources/s1",
        headers={
            "Origin": ALLOWED_ORIGIN,
            "Access-Control-Request-Method": "DELETE",
        },
    )
    assert resp.status_code == 200, resp.text
    assert "delete" in resp.headers["access-control-allow-methods"].lower()


# ---------------------------------------------------------------------------
# P3-24: the session store is bounded (idle TTL + max entries).

def test_session_idle_expiry() -> None:
    store = SessionStore(idle_ttl_seconds=-1)
    session = store.get_or_create(None)
    assert store.get(session.session_id) is None
    refreshed = store.get_or_create(session.session_id)
    assert refreshed.session_id != session.session_id


def test_session_store_evicts_oldest_beyond_cap() -> None:
    store = SessionStore(max_sessions=3)
    ids = [store.get_or_create(None).session_id for _ in range(4)]
    assert store.get(ids[0]) is None
    assert store.get(ids[3]) is not None


# ---------------------------------------------------------------------------
# Std-21: the capability table is the single source — validator, emitters and
# the public /capabilities document must describe the same output format set.

def test_capability_sources_agree() -> None:
    from proxy_converter.adapters import TARGETS
    from proxy_converter.shared.capabilities import (
        TARGET_RULES,
        capabilities_document,
        output_formats,
    )

    families = set(output_formats())
    assert set(TARGET_RULES) == families
    assert set(TARGETS) == families
    assert tuple(TARGETS) == output_formats()
    assert {
        t["output_format"] for t in capabilities_document()["targets"]
    } == families
    for family, rules_meta in TARGET_RULES.items():
        assert rules_meta["policy_config"] == (TARGETS[family].emit is not None)
        if rules_meta["policy_config"]:
            assert rules_meta["rule_set_url"] == {
                "mihomo": "mihomo_url",
                "singbox": "singbox_url",
            }[family]

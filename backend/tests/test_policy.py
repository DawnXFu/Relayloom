"""Shared policy: seed, read/validate/save with revisions, version history
and semantic checks (group graph, final match, private/AI ordering,
rule-source links, client capability) — issue #5.

All inputs are synthetic fixtures; no real node/subscription data is used.
Tests exercise the public HTTP seam.
"""
from __future__ import annotations

from copy import deepcopy

from conftest import (
    ALLOWED_ORIGIN,
    CONTRACT_PATH,
    VALID_POLICY_DOC,
    h,
    hw,
)
from test_placeholders import assert_error

from proxy_converter.web.app import create_app
from proxy_converter.web.settings import Settings
from fastapi.testclient import TestClient

# ---------------------------------------------------------------------------
# helpers


def get_current(client):
    return client.get("/api/v1/policies/current", headers=h())


def validate_doc(client, csrf, doc):
    return client.post("/api/v1/policies/validate", headers=hw(csrf), json=doc)


def save_doc(client, csrf, expected_revision, doc):
    return client.put(
        "/api/v1/policies/current",
        headers=hw(csrf),
        json={"expected_revision": expected_revision, "document": doc},
    )


def list_versions(client):
    return client.get("/api/v1/policies/versions", headers=h())


def get_version(client, revision):
    return client.get(f"/api/v1/policies/versions/{revision}", headers=h())


def delete_version(client, csrf, revision):
    return client.delete(
        f"/api/v1/policies/versions/{revision}", headers=hw(csrf)
    )


def doc(**overrides):
    d = deepcopy(VALID_POLICY_DOC)
    d.update(overrides)
    return d


def codes(report):
    return [d["code"] for d in report["diagnostics"]]


# ---------------------------------------------------------------------------
# seed + read + validate + save + revisions


def test_get_current_returns_seeded_revision_1(session) -> None:
    client, _ = session
    resp = get_current(client)
    assert resp.status_code == 200, resp.text
    data = resp.json()["data"]
    assert data["revision"] == 1
    assert data["document"]["version"]
    assert data["document"]["ordered_rules"][-1]["type"] == "match"
    assert data["updated_at"]


def test_seeded_document_is_valid(session) -> None:
    client, csrf = session
    data = get_current(client).json()["data"]
    report = validate_doc(client, csrf, data["document"]).json()["data"]
    assert report["valid"] is True, report


def test_validate_reports_check_names(session) -> None:
    client, csrf = session
    report = validate_doc(client, csrf, VALID_POLICY_DOC).json()["data"]
    assert report["valid"] is True
    assert set(report["checks"]) == {
        "group-graph",
        "rule-order",
        "rule-sources",
        "dns-intent",
        "client-capability",
    }


def test_save_bumps_revision_and_round_trips(session) -> None:
    client, csrf = session
    new_doc = doc(
        version="synth-v2",
        ordered_rules=[{"type": "match", "target": "DIRECT"}],
    )
    resp = save_doc(client, csrf, 1, new_doc)
    assert resp.status_code == 200, resp.text
    data = resp.json()["data"]
    assert data["revision"] == 2
    assert data["document"]["version"] == "synth-v2"
    again = get_current(client).json()["data"]
    assert again["revision"] == 2
    assert again["document"] == data["document"]


def test_save_stale_expected_revision_409(session) -> None:
    client, csrf = session
    assert save_doc(client, csrf, 1, doc()).status_code == 200
    stale = save_doc(client, csrf, 1, doc())
    assert_error(stale, 409, "REVISION_CONFLICT")


def test_save_invalid_document_422_and_not_persisted(session) -> None:
    client, csrf = session
    bad = doc(ordered_rules=[])  # no final match
    resp = save_doc(client, csrf, 1, bad)
    assert_error(resp, 422, "POLICY_INVALID")
    detail_codes = [d["code"] for d in resp.json()["error"]["details"]]
    assert "MATCH_FINAL_REQUIRED" in detail_codes
    # rejected save leaves the live revision untouched
    assert get_current(client).json()["data"]["revision"] == 1


def test_policy_persists_across_app_instances(run_dir) -> None:
    settings = Settings(
        allowed_origin=ALLOWED_ORIGIN,
        allowed_hosts=("testserver", "127.0.0.1"),
        contract_path=str(CONTRACT_PATH),
        run_dir=str(run_dir),
    )

    with TestClient(create_app(settings)) as c1:
        csrf = c1.get("/api/v1/session", headers=h()).json()["data"][
            "csrf_token"
        ]
        assert save_doc(c1, csrf, 1, doc(version="synth-v2")).status_code == 200

    with TestClient(create_app(settings)) as c2:
        c2.get("/api/v1/session", headers=h())
        data = get_current(c2).json()["data"]
        assert data["revision"] == 2
        assert data["document"]["version"] == "synth-v2"


# ---------------------------------------------------------------------------
# version history (same semantics as node versions)


def test_version_list_tracks_saves(session) -> None:
    client, csrf = session
    items = list_versions(client).json()["data"]["items"]
    assert [v["revision"] for v in items] == [1]
    assert items[0]["is_current"] is True
    assert items[0]["document_version"]

    save_doc(client, csrf, 1, doc(version="synth-v2"))
    items = list_versions(client).json()["data"]["items"]
    assert [v["revision"] for v in items] == [1, 2]
    assert [v["is_current"] for v in items] == [False, True]
    assert items[1]["document_version"] == "synth-v2"


def test_get_version_returns_full_document(session) -> None:
    client, csrf = session
    save_doc(client, csrf, 1, doc(version="synth-v2"))
    resp = get_version(client, 1)
    assert resp.status_code == 200
    data = resp.json()["data"]
    assert data["revision"] == 1
    assert data["document"]["version"] == "geo-split-mihomo-v5"  # smart default
    assert_error(get_version(client, 99), 404, "NOT_FOUND")


def test_delete_current_version_409_history_204(session) -> None:
    client, csrf = session
    save_doc(client, csrf, 1, doc(version="synth-v2"))
    assert_error(delete_version(client, csrf, 2), 409, "REVISION_CONFLICT")
    assert delete_version(client, csrf, 1).status_code == 204
    assert_error(get_version(client, 1), 404, "NOT_FOUND")
    assert_error(delete_version(client, csrf, 99), 404, "NOT_FOUND")


# ---------------------------------------------------------------------------
# public plan (adapter-facing seam, core.policy.build_plan)


def test_build_plan_exposes_groups_rules_sources() -> None:
    """The compiled PublicPlan is what mihomo / Shadowrocket adapters will
    consume: groups keep order, source_nodes stays symbolic, rule_set rules
    carry source links, the final rule is match."""
    from proxy_converter.core.policy import (
        SOURCE_NODES,
        build_plan,
        validate_policy,
    )
    from proxy_converter.core.policy_seed import default_policy_document

    document = default_policy_document()
    report = validate_policy(document)
    assert report["valid"] is True, report["diagnostics"]

    plan = build_plan(document)
    assert plan.version == document["version"]
    names = [g.name for g in plan.groups]
    # #35: the seed ships one group per purpose next to PROXY/AUTO; the
    # symbolic source_nodes placeholder stays the only node source.
    purpose = ("AI", "STREAMING", "SOCIAL", "DEV", "GAME")
    assert names == ["PROXY", "AUTO"] + [
        name for p in purpose for name in (p, f"{p}-AUTO")
    ]
    auto = plan.groups[names.index("AUTO")]
    assert auto.type == "url_test" and auto.members == (SOURCE_NODES,)
    for p in purpose:
        group = plan.groups[names.index(p)]
        assert group.type == "select" and group.members == (f"{p}-AUTO", SOURCE_NODES)
        sub = plan.groups[names.index(f"{p}-AUTO")]
        assert sub.type == "url_test" and sub.members == (SOURCE_NODES,)
    # #34: the catch-all is REJECT; proxy-intent traffic is carried by the
    # last rule that names a group (foreign-domain -> PROXY).
    assert plan.rules[-1].type == "match" and plan.rules[-1].target == "REJECT"
    group_names = {g.name for g in plan.groups}
    assert next(r.target for r in reversed(plan.rules) if r.target in group_names) == "PROXY"
    rule_set_rules = [r for r in plan.rules if r.type == "rule_set"]
    assert rule_set_rules and all(r.source_id for r in rule_set_rules)
    assert {s.id for s in plan.sources} == {
        r.source_id for r in rule_set_rules
    }
    assert plan.dns.default_resolvers and plan.dns.private_domains


# ---------------------------------------------------------------------------
# group reference graph


def test_dangling_member_and_target(session) -> None:
    client, csrf = session
    bad = doc(
        groups=[{"name": "G1", "type": "select", "members": ["GHOST"]}],
        ordered_rules=[{"type": "match", "target": "G1"}],
    )
    report = validate_doc(client, csrf, bad).json()["data"]
    assert report["valid"] is False
    assert "GROUP_MEMBER_DANGLING" in codes(report)


def test_group_target_dangling(session) -> None:
    client, csrf = session
    bad = doc(
        ordered_rules=[
            {"type": "domain", "value": "a.example.invalid", "target": "NOPE"},
            {"type": "match", "target": "DIRECT"},
        ]
    )
    report = validate_doc(client, csrf, bad).json()["data"]
    assert "RULE_TARGET_DANGLING" in codes(report)


def test_group_cycle_detected(session) -> None:
    client, csrf = session
    bad = doc(
        groups=[
            {"name": "A", "type": "select", "members": ["B"]},
            {"name": "B", "type": "select", "members": ["A"]},
        ],
        ordered_rules=[{"type": "match", "target": "A"}],
    )
    report = validate_doc(client, csrf, bad).json()["data"]
    assert report["valid"] is False
    assert "GROUP_CYCLE" in codes(report)


def test_duplicate_and_reserved_group_names(session) -> None:
    client, csrf = session
    dup = doc(
        groups=[
            {"name": "G", "type": "select", "members": ["DIRECT"]},
            {"name": "G", "type": "select", "members": ["DIRECT"]},
        ],
        ordered_rules=[{"type": "match", "target": "G"}],
    )
    assert "GROUP_NAME_DUPLICATED" in codes(
        validate_doc(client, csrf, dup).json()["data"]
    )
    reserved = doc(
        groups=[{"name": "DIRECT", "type": "select", "members": ["REJECT"]}],
        ordered_rules=[{"type": "match", "target": "DIRECT"}],
    )
    assert "GROUP_NAME_RESERVED" in codes(
        validate_doc(client, csrf, reserved).json()["data"]
    )


def test_default_member_must_be_in_members(session) -> None:
    client, csrf = session
    bad = doc(
        groups=[
            {
                "name": "G",
                "type": "select",
                "members": ["DIRECT"],
                "default_member": "REJECT",
            }
        ],
        ordered_rules=[{"type": "match", "target": "G"}],
    )
    assert "GROUP_DEFAULT_MISSING" in codes(
        validate_doc(client, csrf, bad).json()["data"]
    )


def test_url_test_group_requires_test_url(session) -> None:
    client, csrf = session
    bad = doc(
        groups=[{"name": "FAST", "type": "url_test", "members": ["DIRECT"]}],
        ordered_rules=[{"type": "match", "target": "FAST"}],
    )
    assert "URL_TEST_REQUIRES_URL" in codes(
        validate_doc(client, csrf, bad).json()["data"]
    )


def test_url_test_health_check_fields_compile_to_plan() -> None:
    """tolerance / timeout / max_failed_times ride on the url_test group."""
    from proxy_converter.core.policy import build_plan, validate_policy
    from proxy_converter.core.policy_seed import default_policy_document

    document = default_policy_document()
    auto = next(g for g in document["groups"] if g["name"] == "AUTO")
    auto.update({"tolerance": 50, "timeout": 5000, "max_failed_times": 3})
    assert validate_policy(document)["valid"] is True

    plan = build_plan(document)
    group = next(g for g in plan.groups if g.name == "AUTO")
    assert (group.tolerance, group.timeout, group.max_failed_times) == (
        50,
        5000,
        3,
    )


def test_health_check_fields_warn_on_select_group(session) -> None:
    """select groups have no health check; the fields are surfaced as ignored."""
    client, csrf = session
    bad = doc(
        groups=[
            {
                "name": "G",
                "type": "select",
                "members": ["DIRECT"],
                "tolerance": 50,
                "timeout": 5000,
                "max_failed_times": 3,
            }
        ],
        ordered_rules=[{"type": "match", "target": "G"}],
    )
    assert "GROUP_FIELD_IGNORED" in codes(
        validate_doc(client, csrf, bad).json()["data"]
    )


def test_source_nodes_placeholder_member_is_valid(session) -> None:
    client, csrf = session
    good = doc(
        groups=[
            {
                "name": "PICK",
                "type": "select",
                "members": ["source_nodes", "DIRECT"],
                "default_member": "source_nodes",
            }
        ],
        ordered_rules=[{"type": "match", "target": "PICK"}],
    )
    report = validate_doc(client, csrf, good).json()["data"]
    assert "GROUP_MEMBER_DANGLING" not in codes(report)
    assert report["valid"] is True, report


# ---------------------------------------------------------------------------
# final match and rule shape


def test_missing_final_match_is_error(session) -> None:
    client, csrf = session
    report = validate_doc(client, csrf, doc(ordered_rules=[])).json()["data"]
    assert report["valid"] is False
    assert "MATCH_FINAL_REQUIRED" in codes(report)


def test_match_not_last_is_error(session) -> None:
    client, csrf = session
    bad = doc(
        ordered_rules=[
            {"type": "match", "target": "DIRECT"},
            {"type": "domain", "value": "x.example.invalid", "target": "DIRECT"},
        ]
    )
    report = validate_doc(client, csrf, bad).json()["data"]
    assert "RULE_UNREACHABLE" in codes(report)


def test_rule_value_required_and_no_resolve_ignored(session) -> None:
    client, csrf = session
    bad = doc(
        ordered_rules=[
            {"type": "domain_suffix", "target": "DIRECT"},
            {"type": "domain", "value": "x.example.invalid",
             "target": "DIRECT", "no_resolve": True},
            {"type": "match", "target": "DIRECT"},
        ]
    )
    report = validate_doc(client, csrf, bad).json()["data"]
    assert "RULE_VALUE_REQUIRED" in codes(report)
    assert "NO_RESOLVE_IGNORED" in codes(report)
    assert report["valid"] is False


# ---------------------------------------------------------------------------
# private-network and AI/Gemini ordering (legacy user rules, recorded)


def _private_rule():
    return {"type": "ip_cidr", "value": "10.0.0.0/8",
            "target": "DIRECT", "no_resolve": True}


def test_private_rule_after_rule_set_is_order_error(session) -> None:
    client, csrf = session
    bad = doc(
        rule_sources=[
            {
                "id": "lan",
                "behavior": "classical",
                "mihomo_url": "https://rules.example.invalid/lan.yaml",
                "update_seconds": 86400,
                "source_ref": "synthetic/lan",
            }
        ],
        ordered_rules=[
            {"type": "rule_set", "value": "lan", "target": "DIRECT"},
            _private_rule(),
            {"type": "match", "target": "DIRECT"},
        ],
    )
    report = validate_doc(client, csrf, bad).json()["data"]
    assert report["valid"] is False
    assert "PRIVATE_RULE_ORDER" in codes(report)


def test_private_rule_must_go_direct(session) -> None:
    client, csrf = session
    bad = doc(
        ordered_rules=[
            {"type": "ip_cidr", "value": "192.168.0.0/16",
             "target": "REJECT", "no_resolve": True},
            {"type": "match", "target": "DIRECT"},
        ]
    )
    assert "PRIVATE_RULE_TARGET" in codes(
        validate_doc(client, csrf, bad).json()["data"]
    )


def test_ai_host_rule_after_rule_set_is_order_error(session) -> None:
    """Gemini host rules must precede opaque rule_sets or they never fire
    (legacy fix: gemini/aistudio hosts before the google ruleset)."""
    client, csrf = session
    bad = doc(
        groups=[{"name": "AI", "type": "select", "members": ["DIRECT"]}],
        rule_sources=[
            {
                "id": "google",
                "behavior": "classical",
                "mihomo_url": "https://rules.example.invalid/google.yaml",
                "update_seconds": 86400,
                "source_ref": "synthetic/google",
            }
        ],
        ordered_rules=[
            {"type": "rule_set", "value": "google", "target": "DIRECT"},
            {"type": "domain", "value": "gemini.google.com", "target": "AI"},
            {"type": "match", "target": "DIRECT"},
        ],
    )
    report = validate_doc(client, csrf, bad).json()["data"]
    assert report["valid"] is False
    assert "AI_RULE_ORDER" in codes(report)


def test_literal_shadowed_by_earlier_suffix(session) -> None:
    client, csrf = session
    bad = doc(
        ordered_rules=[
            {"type": "domain_suffix", "value": "example.invalid",
             "target": "DIRECT"},
            {"type": "domain", "value": "api.example.invalid", "target": "DIRECT"},
            {"type": "match", "target": "DIRECT"},
        ]
    )
    assert "RULE_SHADOWED" in codes(
        validate_doc(client, csrf, bad).json()["data"]
    )


# ---------------------------------------------------------------------------
# rule sources


def _source(source_id, **kw):
    s = {
        "id": source_id,
        "behavior": "classical",
        "mihomo_url": "https://rules.example.invalid/x.yaml",
        "shadowrocket_url": "https://rules.example.invalid/x.list",
        "update_seconds": 86400,
        "source_ref": "synthetic/x",
    }
    s.update(kw)
    # optional URL fields are absent-or-value in the contract: null is 422
    return {k: v for k, v in s.items() if v is not None}


def test_rule_set_requires_known_source_and_urls(session) -> None:
    client, csrf = session
    bad = doc(
        rule_sources=[_source("declared")],
        ordered_rules=[
            {"type": "rule_set", "value": "ghost", "target": "DIRECT"},
            {"type": "rule_set", "value": "declared", "target": "DIRECT"},
            {"type": "match", "target": "DIRECT"},
        ],
    )
    report = validate_doc(client, csrf, bad).json()["data"]
    assert report["valid"] is False
    assert "RULE_SOURCE_DANGLING" in codes(report)


def test_unused_source_warns_and_duplicate_source_errors(session) -> None:
    client, csrf = session
    dup = doc(
        rule_sources=[_source("a"), _source("a")],
        ordered_rules=[{"type": "match", "target": "DIRECT"}],
    )
    report = validate_doc(client, csrf, dup).json()["data"]
    assert "RULE_SOURCE_DUPLICATED" in codes(report)
    assert "RULE_SOURCE_UNUSED" in codes(report)


# ---------------------------------------------------------------------------
# DNS intent + client capability


def test_dns_shape_checks(session) -> None:
    client, csrf = session
    bad = doc(
        dns_intent={
            "default_resolvers": [],
            "private_domains": ["https://bad.invalid/x"],
            "proxy_resolution": "client_default",
            "ipv6": False,
        }
    )
    report = validate_doc(client, csrf, bad).json()["data"]
    assert "DNS_RESOLVERS_EMPTY" in codes(report)
    assert "DNS_DOMAIN_INVALID" in codes(report)


def test_mihomo_policy_is_not_blocked_by_shadowrocket(session) -> None:
    """Shadowrocket receives nodes only, so its rule/DNS capabilities do not apply."""
    client, csrf = session
    bad = doc(
        rule_sources=[_source("mihomo-only", shadowrocket_url=None)],
        ordered_rules=[
            {"type": "rule_set", "value": "mihomo-only", "target": "DIRECT"},
            {"type": "match", "target": "DIRECT"},
        ],
    )
    report = validate_doc(client, csrf, bad).json()["data"]
    caps = [d for d in report["diagnostics"]
            if d["code"] == "CAPABILITY_UNSUPPORTED"]
    assert len(caps) == 1
    assert caps[0]["target"] == "singbox"
    assert report["valid"] is True
    assert "CAPABILITY_LIMITED" not in codes(report)
    assert save_doc(client, csrf, 1, bad).status_code == 200


def test_mihomo_only_sources_do_not_warn_about_shadowrocket(session) -> None:
    bad = doc(
        rule_sources=[_source("mihomo-only", shadowrocket_url=None)],
        ordered_rules=[
            {"type": "rule_set", "value": "mihomo-only", "target": "DIRECT"},
            {"type": "match", "target": "DIRECT"},
        ],
    )
    client, csrf = session
    report = validate_doc(client, csrf, bad).json()["data"]
    caps = [d for d in report["diagnostics"]
            if d["code"] == "CAPABILITY_UNSUPPORTED"]
    assert len(caps) == 1
    assert caps[0]["target"] == "singbox"
    assert report["valid"] is True


def test_shadowrocket_does_not_limit_policy_dns_or_rule_behavior(session) -> None:
    """Rule behavior and private DNS belong to Mihomo configuration only."""
    client, csrf = session
    draft = doc(
        rule_sources=[_source("domainkind", behavior="domain")],
        ordered_rules=[
            {"type": "rule_set", "value": "domainkind", "target": "DIRECT"},
            {"type": "match", "target": "DIRECT"},
        ],
    )
    report = validate_doc(client, csrf, draft).json()["data"]
    assert "CAPABILITY_LIMITED" not in codes(report)
    assert report["valid"] is True
    assert save_doc(client, csrf, 1, draft).status_code == 200


def test_missing_mihomo_source_still_blocks_mihomo_policy(session) -> None:
    client, csrf = session
    draft = doc(
        rule_sources=[_source("missing-mihomo", mihomo_url=None)],
        ordered_rules=[
            {"type": "rule_set", "value": "missing-mihomo", "target": "DIRECT"},
            {"type": "match", "target": "DIRECT"},
        ],
    )
    report = validate_doc(client, csrf, draft).json()["data"]
    assert not report["valid"]
    assert any(d["code"] == "CAPABILITY_UNSUPPORTED" and d["severity"] == "error"
               for d in report["diagnostics"])
    assert_error(save_doc(client, csrf, 1, draft), 422, "POLICY_INVALID")

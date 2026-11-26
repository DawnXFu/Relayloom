"""Pre-export scenario rehearsal (issue #37, spec L62).

Unit tests run the pure ``rehearse`` engine over hand-built configs; the
integration tests drive a real generation through the HTTP API and assert
that (a) the rehearsal lands on the task view, (b) a structurally broken
rule blocks the export with SCENARIO_REHEARSAL_FAILED, and (c) a personal
conflict smuggled in through the toggle path is caught at generation time.

No real kernel, no network, no user data directory.
"""
from __future__ import annotations

import yaml

from conftest import h
from proxy_converter.core.rehearsal import (
    personal_rule_keys,
    rehearse,
    rehearsal_failure_message,
)
from test_generation import source_with_nodes, gen_body, post_gen, wait_task
from test_policy import get_current, save_doc


def base_config() -> dict:
    """A seed-like artifact: literals for the direct/AI/game scenarios,
    opaque rule-sets for the dynamic ones, MATCH,REJECT fallback."""
    return {
        "proxy-groups": [
            {"name": "AI", "type": "select", "proxies": ["AI-AUTO"]},
            {"name": "AI-AUTO", "type": "url_test", "proxies": ["n1"]},
            {"name": "GAME", "type": "select", "proxies": ["GAME-AUTO"]},
            {"name": "GAME-AUTO", "type": "url_test", "proxies": ["n1"]},
            {"name": "PROXY", "type": "select", "proxies": ["PROXY-AUTO"]},
            {"name": "PROXY-AUTO", "type": "url_test", "proxies": ["n1"]},
        ],
        "rules": [
            # Mirrors the seed's private preamble (policy_seed L100-104): the
            # campus suffix row is the academic scenario's real landing rule.
            "DOMAIN-SUFFIX,cug.edu.cn,DIRECT",
            "DOMAIN-SUFFIX,sciencedirect.com,DIRECT",
            "DOMAIN-SUFFIX,oray.com,DIRECT",
            "DOMAIN-KEYWORD,sunlogin,DIRECT",
            "DOMAIN-SUFFIX,chatgpt.com,AI",
            "DOMAIN-SUFFIX,openai.com,AI",
            "DOMAIN-KEYWORD,zhehentiaohe,PROXY",
            "DOMAIN-SUFFIX,steampowered.com,GAME",
            "RULE-SET,foreign-domain,PROXY",
            "RULE-SET,cn-domain,DIRECT",
            "RULE-SET,cn-ip,DIRECT",
            "MATCH,REJECT",
        ],
    }


def run(config: dict, keys: set[tuple[str, str]] | None = None) -> dict:
    return rehearse(config, keys if keys is not None else set())


# ---------------------------------------------------------------------------
# unit: the happy seed-like artifact passes every scenario
# ---------------------------------------------------------------------------


def test_seed_like_config_passes_all_scenarios() -> None:
    result = run(base_config())
    by_id = {row["scenario"]: row for row in result["scenarios"]}
    assert set(by_id) == {
        "ai-proxy",
        "academic-direct",
        "feishu-direct",
        "sunlogin-direct",
        "steam-store",
        "unknown-ip",
        "empty-groups",
    }
    assert result["error_count"] == 0
    assert result["warning_count"] == 0
    assert by_id["ai-proxy"]["exit_target"] == "AI"
    assert by_id["ai-proxy"]["matched_line"] == 5
    assert by_id["academic-direct"]["exit_target"] == "DIRECT"
    assert by_id["academic-direct"]["matched_line"] == 1  # campus suffix row
    assert by_id["sunlogin-direct"]["exit_target"] == "DIRECT"
    assert by_id["steam-store"]["exit_target"] == "GAME"
    # feishu has no literal: falls through the opaque chain to MATCH,REJECT.
    assert by_id["feishu-direct"]["verdict"] == "ok"
    assert by_id["feishu-direct"]["matched_origin"] == "fallback"
    assert "foreign-domain→PROXY" in by_id["feishu-direct"]["opaque_rule_sets"]
    assert "cn-domain→DIRECT" in by_id["feishu-direct"]["opaque_rule_sets"]
    assert by_id["unknown-ip"]["exit_target"] == "REJECT"


def test_rehearsal_failure_message_is_actionable() -> None:
    config = base_config()
    config["rules"][-1] = "MATCH,DIRECT"
    result = run(config)
    message = rehearsal_failure_message(result)
    assert message is not None
    # ai-proxy and steam-store keep their literal landings; the first error
    # in scenario order is feishu, whose traffic is unidentified (L63).
    assert "飞书直连" in message
    assert "兜底为直连" in message


def test_fallback_direct_is_structural_error() -> None:
    config = base_config()
    config["rules"][-1] = "MATCH,DIRECT"
    result = run(config)
    # Only the scenarios that actually reach the MATCH row break: the
    # AI/steam hosts still hit their literal rules, so the structural
    # damage is confined to unidentified traffic (feishu + unknown-ip).
    assert result["error_count"] == 2
    by_id = {row["scenario"]: row for row in result["scenarios"]}
    assert by_id["feishu-direct"]["verdict"] == "error"
    assert by_id["unknown-ip"]["verdict"] == "error"
    assert by_id["ai-proxy"]["verdict"] == "ok"
    assert by_id["steam-store"]["verdict"] == "ok"
    assert by_id["academic-direct"]["verdict"] == "ok"


def test_personal_redirect_is_warning_never_error() -> None:
    """A personal exception that breaks the AI scenario is the user's own
    choice (L56): warn, name the origin, do not block the export."""
    config = base_config()
    config["rules"].insert(3, "DOMAIN,chatgpt.com,DIRECT")
    keys = {("DOMAIN", "chatgpt.com")}
    result = run(config, keys)
    by_id = {row["scenario"]: row for row in result["scenarios"]}
    assert by_id["ai-proxy"]["verdict"] == "warning"
    assert by_id["ai-proxy"]["matched_origin"] == "personal"
    assert result["error_count"] == 0
    assert rehearsal_failure_message(result) is None


def test_document_redirect_is_error() -> None:
    config = base_config()
    config["rules"].insert(3, "DOMAIN,chatgpt.com,DIRECT")
    result = run(config)
    by_id = {row["scenario"]: row for row in result["scenarios"]}
    assert by_id["ai-proxy"]["verdict"] == "error"
    assert by_id["ai-proxy"]["matched_origin"] == "document"


def test_empty_group_without_reject_shell_is_error() -> None:
    config = base_config()
    next(g for g in config["proxy-groups"] if g["name"] == "GAME-AUTO")[
        "proxies"
    ] = []
    result = run(config)
    by_id = {row["scenario"]: row for row in result["scenarios"]}
    assert by_id["empty-groups"]["verdict"] == "error"
    assert "GAME-AUTO" in by_id["empty-groups"]["reason"]


def test_empty_group_reject_shell_is_ok() -> None:
    config = base_config()
    next(g for g in config["proxy-groups"] if g["name"] == "GAME-AUTO")[
        "proxies"
    ] = ["REJECT"]
    result = run(config)
    by_id = {row["scenario"]: row for row in result["scenarios"]}
    assert by_id["empty-groups"]["verdict"] == "ok"
    assert "REJECT" in by_id["empty-groups"]["reason"]


def test_ip_cidr_capturing_unknown_ip_is_error() -> None:
    config = base_config()
    config["rules"].insert(-1, "IP-CIDR,203.0.113.0/24,PROXY,no-resolve")
    result = run(config)
    by_id = {row["scenario"]: row for row in result["scenarios"]}
    assert by_id["unknown-ip"]["verdict"] == "error"
    assert by_id["unknown-ip"]["matched_rule"] == (
        "IP-CIDR,203.0.113.0/24,PROXY,no-resolve"
    )


def test_rule_targeting_missing_group_is_error() -> None:
    config = base_config()
    config["rules"].insert(3, "DOMAIN-SUFFIX,chatgpt.com,NOPE")
    result = run(config)
    by_id = {row["scenario"]: row for row in result["scenarios"]}
    assert by_id["ai-proxy"]["verdict"] == "error"
    assert "NOPE" in by_id["ai-proxy"]["reason"]


def test_process_name_rules_do_not_catch_host_scenarios() -> None:
    config = base_config()
    config["rules"].insert(0, "PROCESS-NAME,AweSun.exe,DIRECT")
    result = run(config)
    by_id = {row["scenario"]: row for row in result["scenarios"]}
    assert by_id["sunlogin-direct"]["verdict"] == "ok"
    assert by_id["sunlogin-direct"]["matched_line"] == 4  # oray.com suffix row


def test_reason_stays_inside_the_contract_limit() -> None:
    config = base_config()
    config["rules"] = [f"RULE-SET,rs{i},PROXY" for i in range(40)] + ["MATCH,REJECT"]
    result = run(config)
    for row in result["scenarios"]:
        assert len(row["reason"]) <= 256, row["scenario"]


def test_personal_rule_keys_skip_disabled_rows() -> None:
    items = [
        {"type": "domain", "value": "chatgpt.com", "enabled": True},
        {"type": "domain_suffix", "value": "Feishu.cn", "enabled": False},
        {"type": "nonsense", "value": "x", "enabled": True},
        {"type": "ip_cidr", "value": "10.0.0.0/8", "enabled": True},
    ]
    assert personal_rule_keys(items) == {
        ("DOMAIN", "chatgpt.com"),
        ("IP-CIDR", "10.0.0.0/8"),
    }


# ---------------------------------------------------------------------------
# integration: the rehearsal rides on real generations
# ---------------------------------------------------------------------------


def test_generation_task_carries_rehearsal(session) -> None:
    client, csrf = session
    device = source_with_nodes(client, csrf)
    revision = get_current(client).json()["data"]["revision"]
    resp = post_gen(client, csrf, gen_body([device], policy_revision=revision))
    assert resp.status_code == 202, resp.text
    task = wait_task(client, resp.json()["data"]["id"])
    assert task["state"] == "succeeded", task
    rehearsal = task["rehearsal"]
    assert rehearsal is not None
    by_id = {row["scenario"]: row for row in rehearsal["scenarios"]}
    assert set(by_id) == {
        "ai-proxy",
        "academic-direct",
        "feishu-direct",
        "sunlogin-direct",
        "steam-store",
        "unknown-ip",
        "empty-groups",
    }
    assert rehearsal["error_count"] == 0
    assert all(row["verdict"] == "ok" for row in rehearsal["scenarios"])


def test_rehearsal_failure_blocks_export(session) -> None:
    """A document rule capturing the unknown-IP scenario must stop the
    export: task failed with SCENARIO_REHEARSAL_FAILED, rehearsal still on
    the task so the panel can show exactly which scenario broke."""
    client, csrf = session
    current = get_current(client).json()["data"]
    document = current["document"]
    # Insert at the top: the shipped policy already rejects 203.0.113.0/24
    # explicitly, so a later PROXY rule would be shadowed and prove nothing.
    document["ordered_rules"].insert(
        0, {"type": "ip_cidr", "value": "203.0.113.0/24", "target": "PROXY"}
    )
    saved = save_doc(client, csrf, current["revision"], document)
    assert saved.status_code == 200, saved.text

    device = source_with_nodes(client, csrf)
    revision = get_current(client).json()["data"]["revision"]
    resp = post_gen(client, csrf, gen_body([device], policy_revision=revision))
    assert resp.status_code == 202, resp.text
    task = wait_task(client, resp.json()["data"]["id"])
    assert task["state"] == "failed", task
    assert task["version_id"] is None
    codes = [d["code"] for d in task["diagnostics"]]
    assert "SCENARIO_REHEARSAL_FAILED" in codes
    rehearsal = task["rehearsal"]
    assert rehearsal is not None and rehearsal["error_count"] >= 1
    unknown = next(
        row for row in rehearsal["scenarios"] if row["scenario"] == "unknown-ip"
    )
    assert unknown["verdict"] == "error"


def test_personal_conflict_paths_both_refuse(session) -> None:
    """Both reachable persistence paths refuse a blocking conflict (L56):
    creating a second row for the same key with a different target, and
    enabling a disabled row that would complete the conflict, each 422 with
    an actionable detail naming both sides."""
    from test_personal_rules import create, patch

    client, csrf = session
    first = create(
        client, csrf, type="domain", value="chatgpt.com", target="PROXY"
    )
    assert first.status_code == 201, first.text
    second = create(
        client, csrf, type="domain", value="chatgpt.com", target="DIRECT"
    )
    assert second.status_code == 422, second.text
    details = second.json()["error"]["details"]
    assert any(d["code"] == "PERSONAL_RULE_CONFLICT" for d in details)
    # The two-sided naming lives on the detail row, not the summary message.
    named = any(
        "PROXY" in d["message"] and "DIRECT" in d["message"] for d in details
    )
    assert named

    # A disabled conflicting row may exist (it cannot fire), but enabling it
    # is refused on the toggle path too.
    disabled = create(
        client,
        csrf,
        type="domain",
        value="chatgpt.com",
        target="DIRECT",
        enabled=False,
    )
    assert disabled.status_code == 201, disabled.text
    toggled = patch(client, csrf, disabled.json()["data"], enabled=True)
    assert toggled.status_code == 422, toggled.text


def test_generation_stage_conflict_check_raises() -> None:
    """Defence in depth (L62): if a conflicting table somehow persists (old
    data, a future writer bug), the validating stage blocks the export with
    PERSONAL_RULE_CONFLICT. The API paths above refuse to persist such a
    state, so the stage check is exercised on constructed input directly;
    _stage_validate touches no instance state, hence the None self."""
    import pytest

    from proxy_converter.adapters.models import ArtifactFailure
    from proxy_converter.application.generation import GenerationService
    from proxy_converter.core.policy import build_plan
    from test_personal_rules import generation_doc

    items = [
        {
            "type": "domain",
            "value": "chatgpt.com",
            "target": "PROXY",
            "source": "personal",
            "enabled": True,
        },
        {
            "type": "domain",
            "value": "chatgpt.com",
            "target": "DIRECT",
            "source": "personal",
            "enabled": True,
        },
    ]
    plan = build_plan(generation_doc())
    with pytest.raises(ArtifactFailure) as exc:
        GenerationService._stage_validate(None, plan, items)
    assert exc.value.code == "PERSONAL_RULE_CONFLICT"


# ---------------------------------------------------------------------------
# scope: the unified scheme only
# ---------------------------------------------------------------------------


def test_rehearsal_stage_skips_non_unified_shell() -> None:
    """The gate keys on the rendered shell (provider trio + ``MATCH,REJECT``),
    not on ``document.version``: the pre-unified document carries the same three
    rule sources yet must not be judged against unified-scheme expectations."""
    from proxy_converter.adapters.models import RenderedArtifact
    from proxy_converter.application.generation import GenerationService

    legacy = base_config()
    legacy["rule-providers"] = {
        "foreign-domain": {},
        "cn-domain": {},
        "cn-ip": {},
    }
    legacy["rules"][-1] = "MATCH,PROXY"
    legacy["proxy-groups"].append({"name": "PROXY", "type": "select", "proxies": ["n1"]})
    artifact = RenderedArtifact(
        rel_path="d/mihomo.yaml",
        filename="mihomo.yaml",
        kind="mihomo_yaml",
        media_type="application/yaml",
        content=yaml.safe_dump(legacy).encode("utf-8"),
    )
    snapshot = {"personal_items": []}
    assert GenerationService._stage_rehearse([artifact], snapshot) is None
    unified = GenerationService._stage_rehearse([base_artifact()], snapshot)
    assert unified is not None


def base_artifact():
    from proxy_converter.adapters.models import RenderedArtifact

    config = base_config()
    config["rule-providers"] = {
        "foreign-domain": {"type": "domain", "behavior": "domain", "path": "./r/f.mrs"},
        "cn-domain": {"type": "domain", "behavior": "domain", "path": "./r/c.mrs"},
        "cn-ip": {"type": "ipcidr", "behavior": "ipcidr", "path": "./r/i.mrs"},
    }
    return RenderedArtifact(
        rel_path="d/mihomo.yaml",
        filename="mihomo.yaml",
        kind="mihomo_yaml",
        media_type="application/yaml",
        content=yaml.safe_dump(config).encode("utf-8"),
    )


def test_pre_unified_document_keeps_exporting_without_rehearsal(session) -> None:
    """End to end: a saved pre-unified document (v4 shape, MATCH,PROXY) keeps
    generating. The five-device migration copy is the real-world case — the
    unified-scheme rehearsal must not block that export."""
    client, csrf = session
    current = get_current(client).json()["data"]
    document = current["document"]
    document["version"] = "geo-split-mihomo-v4"
    for rule in document["ordered_rules"]:
        if rule["type"] == "match":
            rule["target"] = "PROXY"
    saved = save_doc(client, csrf, current["revision"], document)
    assert saved.status_code == 200, saved.text

    device = source_with_nodes(client, csrf)
    revision = get_current(client).json()["data"]["revision"]
    resp = post_gen(client, csrf, gen_body([device], policy_revision=revision))
    assert resp.status_code == 202, resp.text
    task = wait_task(client, resp.json()["data"]["id"])
    assert task["state"] == "succeeded", task
    assert task["rehearsal"] is None


def test_renamed_document_version_still_rehearses(session) -> None:
    """Regression: ``document.version`` is a free-text label the panel lets the
    user rename. A unified document under a custom label must still be rehearsed
    — gating on the label made the pre-export preview silently vanish for any
    renamed policy (found by ``generation-rehearsal-visible-on-task-card``)."""
    client, csrf = session
    current = get_current(client).json()["data"]
    document = current["document"]
    document["version"] = "selfcheck-conflict-1"
    saved = save_doc(client, csrf, current["revision"], document)
    assert saved.status_code == 200, saved.text

    device = source_with_nodes(client, csrf)
    revision = get_current(client).json()["data"]["revision"]
    resp = post_gen(client, csrf, gen_body([device], policy_revision=revision))
    assert resp.status_code == 202, resp.text
    task = wait_task(client, resp.json()["data"]["id"])
    assert task["state"] == "succeeded", task
    assert task["rehearsal"] is not None
    assert task["rehearsal"]["scenarios"]

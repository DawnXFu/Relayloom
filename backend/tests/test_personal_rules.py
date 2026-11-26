"""Personal exceptions (issue #31 follow-up): migration, CRUD, conflicts and
the generation splice point.

All storage is an isolated ``tmp_path`` run dir; the user's live data directory
is never opened.
"""
from __future__ import annotations

import json
import threading

import yaml


from conftest import REPO_ROOT, VALID_POLICY_DOC, h, hw
from test_generation import (
    source_with_nodes,
    gen_body,
    get_version,
    post_gen,
    wait_task,
)
from test_policy import save_doc

from proxy_converter.core.personal import (
    DEFAULT_PERSONAL_RULES,
    compose_personal,
    conflicts_for,
    generation_shadow_rewording,
    target_fallbacks_for,
)

PERSONAL_JSON = REPO_ROOT / "desktop/src/features/policy/templates/personal.json"


def generation_doc() -> dict:
    """VALID_POLICY_DOC plus the groups the default table targets.

    #35 moved the three Steam store/community rows from PROXY to the purpose
    group GAME, so a generation document must declare both or the spliced
    rows would dangle (RULE_TARGET_DANGLING).
    """
    return {
        **VALID_POLICY_DOC,
        "groups": [
            {"name": "PROXY", "type": "select", "members": ["DIRECT"]},
            {"name": "GAME", "type": "select", "members": ["DIRECT"]},
        ],
    }


def rules(client) -> dict:
    resp = client.get("/api/v1/personal-rules", headers=h())
    assert resp.status_code == 200, resp.text
    return resp.json()["data"]


def create(client, csrf, **body):
    payload = {"type": "domain_suffix", "target": "DIRECT"}
    payload.update(body)
    return client.post("/api/v1/personal-rules", headers=hw(csrf), json=payload)


def patch(client, csrf, rule, **body):
    payload = {"expected_revision": rule["revision"]}
    payload.update(body)
    return client.patch(
        f"/api/v1/personal-rules/{rule['id']}", headers=hw(csrf), json=payload
    )


def delete(client, csrf, rule):
    return client.delete(
        f"/api/v1/personal-rules/{rule['id']}?expected_revision={rule['revision']}",
        headers=hw(csrf),
    )


# ---------------------------------------------------------------------------
# migration + default set


def test_fresh_schema_two_workspace_seeds_personal_defaults_without_backup(session):
    client, _ = session
    state = rules(client)
    stored = client.app.state.workspace.state["personal_rules"]
    assert set(stored) == {"revision", "items"}
    assert len(state["items"]) == len(DEFAULT_PERSONAL_RULES) == 44
    assert all(item["source"] == "builtin" for item in state["items"])
    assert all(item["revision"] == 1 for item in state["items"])
    run_dir = client.app.state.workspace.run_dir
    assert not (run_dir / "state.json.pre-personal-rules-backup").exists()
    assert json.loads((run_dir / "state.json").read_text(encoding="utf-8"))["schema"] == 2


def test_default_table_keeps_the_nine_legacy_rows():
    legacy = json.loads(PERSONAL_JSON.read_text(encoding="utf-8"))["rules"]
    by_key = {
        (rule["type"], rule["value"]): rule for rule in DEFAULT_PERSONAL_RULES
    }
    for rule in legacy:
        match = by_key[(rule["type"], rule["value"])]
        assert match["target"] == rule["target"]
        assert match["source"] == "builtin"


def test_default_table_covers_the_2026_11_17_scope():
    values = {(rule["type"], rule["value"]) for rule in DEFAULT_PERSONAL_RULES}
    direct = {
        value
        for rule_type, value in values
        if rule_type == "domain_suffix"
        and next(
            rule["target"]
            for rule in DEFAULT_PERSONAL_RULES
            if rule["value"] == value and rule["type"] == rule_type
        )
        == "DIRECT"
    }
    for value in (
        "feishu.cn",
        "larksuite.com",
        "modelscope.cn",
        "deepseek.com",
        "kling.ai",
        "vidu.com",
        "ieee.org",
        "arxiv.org",
        "steamstatic.com",
        "akamaihd.net",
    ):
        assert value in direct, value
    for value in ("openai.com", "chatgpt.com", "anthropic.com", "claude.ai",
                  "gemini.google.com", "huggingface.co", "perplexity.ai"):
        assert value not in direct, value
    for banned in ("aliyun.com", "tencent.com", "baidu.com", "google.com"):
        assert banned not in direct, banned
    proxy = {
        rule["value"]
        for rule in DEFAULT_PERSONAL_RULES
        if rule["target"] == "PROXY"
    }
    # #35: the Steam store/community rows belong to the game purpose group;
    # only the download CDN rows above stay DIRECT.
    game = {
        rule["value"]
        for rule in DEFAULT_PERSONAL_RULES
        if rule["target"] == "GAME"
    }
    assert {"steamcommunity.com", "store.steampowered.com", "steampowered.com"} <= game
    assert "zhehentiaohe" in proxy


# ---------------------------------------------------------------------------
# CRUD + conflicts


def test_get_list_shape_and_clean_defaults(session):
    client, _ = session
    data = rules(client)
    assert data["revision"] >= 1
    assert data["conflicts"] == []
    first = data["items"][0]
    assert set(first) == {
        "id", "type", "value", "target", "note", "enabled", "source",
        "revision", "created_at", "updated_at",
    }
    assert first["id"].startswith("p")


def test_crud_enable_disable_retarget_delete(session):
    client, csrf = session
    created = create(
        client, csrf, type="domain_suffix", value="selfcheck-personal.example",
        target="DIRECT", note="created by test",
    )
    assert created.status_code == 201, created.text
    rule = created.json()["data"]
    assert rule["source"] == "user" and rule["enabled"] is True
    assert rule["id"] in {item["id"] for item in rules(client)["items"]}

    disabled = patch(client, csrf, rule, enabled=False)
    assert disabled.status_code == 200, disabled.text
    rule = disabled.json()["data"]
    assert rule["enabled"] is False and rule["revision"] == 2

    retargeted = patch(client, csrf, rule, target="PROXY")
    assert retargeted.status_code == 200, retargeted.text
    rule = retargeted.json()["data"]
    assert rule["target"] == "PROXY" and rule["revision"] == 3

    stale = patch(client, csrf, rule, expected_revision=1, target="DIRECT")
    assert stale.status_code == 409, stale.text

    removed = delete(client, csrf, rule)
    assert removed.status_code == 204, removed.text
    assert rule["id"] not in {item["id"] for item in rules(client)["items"]}
    missing = delete(client, csrf, rule)
    assert missing.status_code == 404, missing.text


def test_reorder_requires_a_full_permutation(session):
    client, csrf = session
    data = rules(client)
    ids = [item["id"] for item in data["items"]]
    resp = client.put(
        "/api/v1/personal-rules/order",
        headers=hw(csrf),
        json={"expected_revision": data["revision"], "ids": list(reversed(ids))},
    )
    assert resp.status_code == 200, resp.text
    reordered = resp.json()["data"]
    assert [item["id"] for item in reordered["items"]] == list(reversed(ids))
    assert rules(client)["revision"] == reordered["revision"]

    bad = client.put(
        "/api/v1/personal-rules/order",
        headers=hw(csrf),
        json={"expected_revision": reordered["revision"], "ids": ids[:3]},
    )
    assert bad.status_code == 422, bad.text

    stale = client.put(
        "/api/v1/personal-rules/order",
        headers=hw(csrf),
        json={"expected_revision": 1, "ids": ids},
    )
    assert stale.status_code == 409, stale.text


def test_blocking_conflict_is_rejected_not_silently_overwritten(session):
    client, csrf = session
    first = create(client, csrf, type="domain", value="dup.example", target="DIRECT")
    assert first.status_code == 201, first.text
    try:
        second = create(client, csrf, type="domain", value="dup.example", target="PROXY")
        assert second.status_code == 422, second.text
        diagnostics = second.json()["error"]["details"]
        assert any(d["code"] == "PERSONAL_RULE_CONFLICT" for d in diagnostics)
        assert any(d["severity"] == "error" for d in diagnostics)
        values = [
            item["value"]
            for item in rules(client)["items"]
            if item["value"] == "dup.example"
        ]
        assert values == ["dup.example"], "the conflicting row must not be persisted"
    finally:
        delete(client, csrf, first.json()["data"])


def test_same_target_duplicate_is_a_warning(session):
    client, csrf = session
    first = create(client, csrf, type="domain_keyword", value="warn-dup", target="DIRECT")
    assert first.status_code == 201, first.text
    try:
        second = create(
            client, csrf, type="domain_keyword", value="warn-dup", target="DIRECT"
        )
        assert second.status_code == 201, second.text
        codes = {d["code"] for d in rules(client)["conflicts"]}
        assert "PERSONAL_RULE_DUPLICATE" in codes
    finally:
        for item in list(rules(client)["items"]):
            if item["value"] == "warn-dup":
                delete(client, csrf, item)


def test_shadowed_suffix_is_reported_as_warning(session):
    client, csrf = session
    suffix = create(
        client, csrf, type="domain_suffix", value="shadow.example", target="DIRECT"
    )
    assert suffix.status_code == 201, suffix.text
    literal = create(
        client, csrf, type="domain", value="a.shadow.example", target="PROXY"
    )
    assert literal.status_code == 201, literal.text
    try:
        conflicts = rules(client)["conflicts"]
        assert any(d["code"] == "PERSONAL_RULE_SHADOWED" for d in conflicts)
        assert all(d["severity"] == "warning" for d in conflicts)
    finally:
        delete(client, csrf, literal.json()["data"])
        delete(client, csrf, suffix.json()["data"])


# ---------------------------------------------------------------------------
# shadowing coverage (t_d1f5f5ac): every containment relation, in table order


def row(type_, value, target, source="builtin", enabled=True) -> dict:
    return {
        "type": type_,
        "value": value,
        "target": target,
        "source": source,
        "enabled": enabled,
    }


def shadow_messages(table) -> list[str]:
    return [
        diagnostic["message"]
        for diagnostic in conflicts_for({}, table)
        if diagnostic["code"] == "PERSONAL_RULE_SHADOWED"
    ]


def test_equal_value_domain_inside_same_suffix_is_shadowed():
    """The #33 gap: DOMAIN-SUFFIX,feishu.cn also matches the bare apex."""
    messages = shadow_messages(
        [row("domain_suffix", "feishu.cn", "DIRECT"), row("domain", "feishu.cn", "PROXY", "user")]
    )
    assert len(messages) == 1, messages
    for needle in (
        "第 1 条", "domain_suffix", "feishu.cn", "target=DIRECT", "source=builtin",
        "第 2 条", "domain", "target=PROXY", "source=user", "DIRECT / PROXY",
    ):
        assert needle in messages[0], (needle, messages[0])


def test_subdomain_inside_a_suffix_is_shadowed():
    messages = shadow_messages(
        [
            row("domain_suffix", "feishu.cn", "DIRECT"),
            row("domain", "open.feishu.cn", "PROXY", "user"),
        ]
    )
    assert len(messages) == 1, messages
    assert "open.feishu.cn" in messages[0] and "feishu.cn" in messages[0]


def test_keyword_shadows_a_domain_literal():
    messages = shadow_messages(
        [row("domain_keyword", "feishu", "PROXY"), row("domain", "feishu.cn", "DIRECT", "user")]
    )
    assert len(messages) == 1, messages
    assert "domain_keyword feishu" in messages[0]
    assert "PROXY / DIRECT" in messages[0]


def test_keyword_shadows_a_domain_suffix():
    messages = shadow_messages(
        [
            row("domain_keyword", "feishu", "PROXY"),
            row("domain_suffix", "feishu.cn", "DIRECT", "user"),
        ]
    )
    assert len(messages) == 1, messages
    assert "domain_suffix feishu.cn" in messages[0]


def test_suffix_shadows_a_narrower_suffix():
    messages = shadow_messages(
        [
            row("domain_suffix", "feishu.cn", "DIRECT"),
            row("domain_suffix", "open.feishu.cn", "PROXY", "user"),
        ]
    )
    assert len(messages) == 1, messages
    assert "domain_suffix open.feishu.cn" in messages[0]


def test_keyword_shadows_a_narrower_keyword():
    messages = shadow_messages(
        [
            row("domain_keyword", "feishu", "PROXY"),
            row("domain_keyword", "feishu.cn", "DIRECT", "user"),
        ]
    )
    assert len(messages) == 1, messages
    assert "domain_keyword feishu.cn" in messages[0]


def test_disabled_row_never_shadows():
    assert shadow_messages(
        [
            row("domain_suffix", "feishu.cn", "DIRECT", enabled=False),
            row("domain", "feishu.cn", "PROXY", "user"),
        ]
    ) == []


def test_same_target_overlap_is_not_reported():
    assert shadow_messages(
        [row("domain_suffix", "feishu.cn", "DIRECT"), row("domain", "feishu.cn", "DIRECT", "user")]
    ) == []


def test_reverse_order_is_not_reported():
    """Only the earlier row can shadow: the later row is never reached first."""
    assert shadow_messages(
        [row("domain", "feishu.cn", "PROXY", "user"), row("domain_suffix", "feishu.cn", "DIRECT")]
    ) == []


def test_shadow_message_stays_inside_the_contract_limit():
    """Diagnostic.message is capped at 256 characters by the contract."""
    long_value = "a" * 1024
    messages = shadow_messages(
        [row("domain_suffix", long_value, "DIRECT"), row("domain", long_value, "PROXY", "user")]
    )
    assert len(messages) == 1, messages
    assert len(messages[0]) <= 256, len(messages[0])


def test_default_table_ordinals_match_the_generated_block():
    """The ordinal in the message is the row's position inside the block."""
    table = [dict(rule) for rule in DEFAULT_PERSONAL_RULES]
    table.append(row("domain", "feishu.cn", "PROXY", "user"))
    composed = compose_personal(generation_doc(), table)
    lines = [
        f"{rule['type'].upper().replace('_', '-')},{rule.get('value')},"
        f"{rule.get('target')}"
        if rule.get("value")
        else f"{rule['type'].upper()},{rule.get('target')}"
        for rule in composed["ordered_rules"]
    ]
    personal_start = lines.index("DOMAIN-SUFFIX,feishu.cn,DIRECT") - 9
    block = lines[personal_start:]
    assert block.index("DOMAIN-SUFFIX,feishu.cn,DIRECT") + 1 == 10
    assert block.index("DOMAIN,feishu.cn,PROXY") + 1 == 45
    messages = shadow_messages(table)
    assert len(messages) == 1, messages
    assert "personal 块第 10 条" in messages[0]
    assert "personal 块第 45 条" in messages[0]


def test_api_reports_the_equal_value_shadow_without_blocking_the_save(session):
    """The card's repro: adding domain feishu.cn → PROXY must warn, not vanish."""
    client, csrf = session
    created = create(client, csrf, type="domain", value="feishu.cn", target="PROXY")
    assert created.status_code == 201, created.text
    try:
        shadowed = [
            diagnostic
            for diagnostic in rules(client)["conflicts"]
            if diagnostic["code"] == "PERSONAL_RULE_SHADOWED"
        ]
        assert len(shadowed) == 1, shadowed
        message = shadowed[0]["message"]
        assert shadowed[0]["severity"] == "warning"
        for needle in (
            "personal 块第 10 条", "domain_suffix feishu.cn", "source=builtin",
            "personal 块第 45 条", "domain feishu.cn", "source=user", "DIRECT / PROXY",
        ):
            assert needle in message, (needle, message)
        assert len(message) <= 256
    finally:
        delete(client, csrf, created.json()["data"])


# ---------------------------------------------------------------------------
# composition + generation


def test_compose_inserts_after_the_private_preamble():
    document = {
        "version": "t",
        "groups": [],
        "ordered_rules": [
            {"type": "domain", "value": "localhost", "target": "DIRECT"},
            {"type": "domain_suffix", "value": "lan", "target": "DIRECT"},
            {"type": "ip_cidr", "value": "10.0.0.0/8", "target": "DIRECT",
             "no_resolve": True},
            {"type": "rule_set", "value": "foreign-domain", "target": "PROXY"},
            {"type": "match", "target": "PROXY"},
        ],
        "dns_intent": {
            "default_resolvers": ["https://dns.example.invalid/resolve"],
            "private_domains": [],
            "proxy_resolution": "client_supported_proxy",
            "ipv6": False,
        },
        "rule_sources": [],
    }
    table = [
        {"type": "domain_suffix", "value": "a.example", "target": "DIRECT",
         "enabled": True},
        {"type": "domain_suffix", "value": "off.example", "target": "PROXY",
         "enabled": False},
        {"type": "process_name", "value": "x.exe", "target": "DIRECT",
         "enabled": True},
    ]
    composed = compose_personal(document, table)
    rules_ = composed["ordered_rules"]
    assert rules_[0]["value"] == "localhost"
    assert rules_[3] == {"type": "domain_suffix", "value": "a.example",
                         "target": "DIRECT"}
    assert rules_[4] == {"type": "process_name", "value": "x.exe",
                         "target": "DIRECT"}
    assert rules_[5]["type"] == "rule_set"
    assert all(rule.get("value") != "off.example" for rule in rules_)
    # Idempotent and non-destructive to the input document.
    assert compose_personal(composed, table) == composed
    assert len(document["ordered_rules"]) == 5


def test_compose_removes_document_keys_and_suffix_covered_literals():
    document = {
        "version": "t",
        "groups": [],
        "ordered_rules": [
            {"type": "domain_suffix", "value": "old.example", "target": "PROXY"},
            {"type": "domain", "value": "a.old.example", "target": "PROXY"},
            {"type": "domain", "value": "keep.example", "target": "PROXY"},
            {"type": "match", "target": "PROXY"},
        ],
        "dns_intent": {},
        "rule_sources": [],
    }
    disabled = [
        {"type": "domain_suffix", "value": "old.example", "target": "DIRECT",
         "enabled": False},
    ]
    # A disabled row still removes its exact document key, nothing else.
    composed = compose_personal(document, disabled)
    assert [rule.get("value") for rule in composed["ordered_rules"]] == [
        "a.old.example",
        "keep.example",
        None,
    ]
    # Enabled, its suffix also covers the literal and is spliced in itself.
    enabled = [dict(disabled[0], enabled=True)]
    composed = compose_personal(document, enabled)
    assert [rule.get("value") for rule in composed["ordered_rules"]] == [
        "old.example",
        "keep.example",
        None,
    ]


def test_conflicts_ignore_disabled_rows():
    table = [
        {"type": "domain", "value": "same.example", "target": "DIRECT",
         "enabled": False},
        {"type": "domain", "value": "same.example", "target": "PROXY",
         "enabled": True},
    ]
    assert conflicts_for({}, table) == []


def _personal_in_artifact(client, release_id) -> list[str]:
    release = get_version(client, release_id)
    artifact = next(a for a in release["artifacts"] if a["kind"] == "mihomo_yaml")
    response = client.get(
        f"/api/v1/versions/{release_id}/artifacts/{artifact['id']}", headers=h()
    )
    assert response.status_code == 200, response.text
    return yaml.safe_load(response.content)["rules"]


def _generate(client, csrf, device):
    response = post_gen(client, csrf, gen_body([device], policy_revision=2))
    assert response.status_code == 202, response.text
    task = wait_task(client, response.json()["data"]["id"])
    assert task["state"] == "succeeded", task
    return task


def test_generation_reflects_create_disable_and_delete(session):
    client, csrf = session
    device = source_with_nodes(client, csrf)
    saved = save_doc(client, csrf, 1, generation_doc())
    assert saved.status_code == 200, saved.text

    created = create(
        client, csrf, type="domain_suffix", value="selfcheck-personal.example",
        target="DIRECT",
    )
    assert created.status_code == 201, created.text
    rule = created.json()["data"]
    target = "DOMAIN-SUFFIX,selfcheck-personal.example,DIRECT"
    rules_ = _personal_in_artifact(client, _generate(client, csrf, device)["version_id"])
    assert target in rules_
    assert rules_.index(target) < next(
        i for i, line in enumerate(rules_) if line.startswith("MATCH,")
    )

    disabled = patch(client, csrf, rule, enabled=False)
    assert disabled.status_code == 200, disabled.text
    rules_ = _personal_in_artifact(client, _generate(client, csrf, device)["version_id"])
    assert target not in rules_

    rule = disabled.json()["data"]
    enabled = patch(client, csrf, rule, enabled=True, target="PROXY")
    assert enabled.status_code == 200, enabled.text
    rules_ = _personal_in_artifact(client, _generate(client, csrf, device)["version_id"])
    assert "DOMAIN-SUFFIX,selfcheck-personal.example,PROXY" in rules_

    rule = enabled.json()["data"]
    assert delete(client, csrf, rule).status_code == 204
    rules_ = _personal_in_artifact(client, _generate(client, csrf, device)["version_id"])
    assert not any("selfcheck-personal.example" in line for line in rules_)


def test_generation_fails_when_the_table_moves_mid_flight(session):
    client, csrf = session
    device = source_with_nodes(client, csrf)
    saved = save_doc(client, csrf, 1, generation_doc())
    assert saved.status_code == 200, saved.text

    generation = client.app.state.generation
    generation.hooks["gate_rendering"] = threading.Event()
    try:
        response = post_gen(client, csrf, gen_body([device], policy_revision=2))
        assert response.status_code == 202, response.text
        task_id = response.json()["data"]["id"]
        created = create(
            client, csrf, type="domain_suffix", value="late.example", target="DIRECT"
        )
        assert created.status_code == 201, created.text
        generation.hooks["gate_rendering"].set()
        task = wait_task(client, task_id)
        assert task["state"] == "failed", task
        codes = {d["code"] for d in task["diagnostics"]}
        assert "STALE_INPUT" in codes
        assert any(
            "personal exception table changed" in d["message"]
            for d in task["diagnostics"]
        )
        delete(client, csrf, created.json()["data"])
    finally:
        generation.hooks.pop("gate_rendering", None)


def test_purpose_target_degrades_to_proxy_when_the_policy_lacks_the_group():
    """#35: a policy saved before the purpose groups must not go dangling.

    The builtin Steam rows point at the game group; a document that only
    declares PROXY/AUTO has no such group, so the row degrades to PROXY and the
    panel receives one warning per row.  With the #35 template the same rows
    reach the game group and no warning is raised.
    """
    legacy_document = {
        "version": "t",
        "groups": [
            {"name": "PROXY", "type": "select", "members": ["AUTO", "source_nodes"]},
            {"name": "AUTO", "type": "url_test", "members": ["source_nodes"]},
        ],
        "ordered_rules": [{"type": "match", "target": "PROXY"}],
        "dns_intent": {},
        "rule_sources": [],
    }
    steam = [
        {"type": "domain_suffix", "value": value, "target": "GAME", "enabled": True}
        for value in (
            "steamcommunity.com",
            "store.steampowered.com",
            "steampowered.com",
        )
    ]

    composed = compose_personal(legacy_document, steam)
    assert [(r["value"], r["target"]) for r in composed["ordered_rules"][:-1]] == [
        (r["value"], "PROXY") for r in steam
    ]
    warnings = target_fallbacks_for(legacy_document, steam)
    assert len(warnings) == 3
    assert {w["code"] for w in warnings} == {"PERSONAL_TARGET_FALLBACK"}
    assert all(w["severity"] == "warning" for w in warnings)
    assert "GAME" in warnings[0]["message"]
    assert "PROXY" in warnings[0]["message"]

    template = json.loads(
        (REPO_ROOT / "desktop/src/features/policy/templates/geo-split.json").read_text(
            encoding="utf-8"
        )
    )
    composed = compose_personal(template, steam)
    game = {r["value"] for r in composed["ordered_rules"] if r["target"] == "GAME"}
    assert game >= {r["value"] for r in steam}
    assert target_fallbacks_for(template, steam) == []


# ---------------------------------------------------------------------------
# generation-time RULE_SHADOWED wording (t_4bc95645): the generation page and
# the panel banner describe one shadow with the same nouns.

FEISHU_COMPOSED = [
    {"type": "domain_suffix", "value": "feishu.cn", "target": "DIRECT"},
    {"type": "domain", "value": "feishu.cn", "target": "PROXY"},
    {"type": "match", "target": "DIRECT"},
]


def test_generation_rewording_reuses_the_banner_verbatim():
    """The ticket scenario: a user domain literal shadowed by an earlier
    builtin suffix.  The generation-page message starts with the panel
    banner's Chinese wording (both rows named) and appends an executable
    next step, inside the same 256-character contract budget."""
    wider = {
        "type": "domain_suffix", "value": "feishu.cn",
        "target": "DIRECT", "source": "builtin",
    }
    narrow = {
        "type": "domain", "value": "feishu.cn",
        "target": "PROXY", "source": "user",
    }
    items = [wider, narrow]
    banner = next(
        d for d in conflicts_for({"ordered_rules": FEISHU_COMPOSED}, items)
        if d["code"] == "PERSONAL_RULE_SHADOWED"
    )
    reworded = generation_shadow_rewording(FEISHU_COMPOSED, 1, items)
    assert reworded is not None
    assert reworded.startswith(banner["message"])
    # executable next step
    assert "可在个人例外表停用前者" in reworded
    # both rows named: type / value / target / source / ordinal
    for token in (
        "domain_suffix", "feishu.cn", "DIRECT", "builtin",
        "domain", "PROXY", "user", "第 1 条", "第 2 条",
    ):
        assert token in reworded, token
    assert len(reworded) <= 256


def test_generation_rewording_keeps_english_for_document_rows():
    """Shadowing among document rows only is not a personal-table matter:
    the English baseline stays."""
    rules = [
        {"type": "domain_suffix", "value": "example.invalid", "target": "DIRECT"},
        {"type": "domain", "value": "api.example.invalid", "target": "DIRECT"},
    ]
    assert generation_shadow_rewording(rules, 1, []) is None


def test_generation_rewording_names_a_document_wider_row():
    """A document suffix shadowing an enabled personal literal still gets the
    Chinese wording: the document row is cited by its composed position, the
    personal row by its block ordinal, and the advice matches what the user
    can actually do."""
    user_row = {
        "type": "domain", "value": "feishu.cn",
        "target": "PROXY", "source": "user",
    }
    msg = generation_shadow_rewording(FEISHU_COMPOSED, 1, [user_row])
    assert msg is not None
    assert "策略文档第 1 条" in msg
    assert "personal 块第 1 条" in msg
    assert "可把个人例外的目标改成与前者一致" in msg
    assert len(msg) <= 256


def test_generation_failing_task_speaks_the_banner_language(session):
    """End to end (the ticket reproduction): the failing generation task's
    RULE_SHADOWED diagnostic is Chinese, names both rows, and no longer
    leaks the bare English sentence."""
    client, csrf = session
    device = source_with_nodes(client, csrf)
    saved = save_doc(client, csrf, 1, generation_doc())
    assert saved.status_code == 200, saved.text

    suffix = create(
        client, csrf, type="domain_suffix", value="feishu.cn", target="DIRECT"
    )
    assert suffix.status_code == 201, suffix.text
    literal = create(
        client, csrf, type="domain", value="feishu.cn", target="PROXY"
    )
    assert literal.status_code == 201, literal.text
    try:
        response = post_gen(client, csrf, gen_body([device], policy_revision=2))
        assert response.status_code == 202, response.text
        task = wait_task(client, response.json()["data"]["id"])
        assert task["state"] == "failed", task
        assert task["stage"] is None, task
        assert task["targets"][0]["state"] == "failed", task
        assert task["targets"][0]["stage"] is None, task
        shadowed = [
            d for d in task["diagnostics"] if d["code"] == "RULE_SHADOWED"
        ]
        assert len(shadowed) == 1, shadowed
        message = shadowed[0]["message"]
        assert "shadowed by an earlier" not in message
        assert "personal 块第" in message
        assert "feishu.cn" in message
        assert "可在个人例外表停用前者" in message
    finally:
        delete(client, csrf, literal.json()["data"])
        delete(client, csrf, suffix.json()["data"])

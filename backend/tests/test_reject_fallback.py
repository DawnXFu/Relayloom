"""#34: three-state landing — 境内 DIRECT / 境外代理 / 未知 REJECT.

An empty group must render (not abort the generation), and every path that
cannot pick a node must end on the built-in REJECT instead of DIRECT: the
group's ``empty-fallback``, the empty member list, and the final ``MATCH``
rule that catches unresolved or unclassified destinations.

All inputs are synthetic fixtures; no real node/subscription data is used.
"""
from __future__ import annotations

from copy import deepcopy

import pytest
import yaml

from conftest import h, hw
from test_generation import (
    source_with_nodes,
    gen_body,
    get_version,
    post_gen,
    wait_task,
)
from test_policy import codes, get_current, save_doc, validate_doc


def _empty_group(client, csrf, name: str = "GAME-AUTO"):
    """Save the shipped policy with ``name``'s node list emptied."""
    current = get_current(client).json()["data"]
    document = deepcopy(current["document"])
    group = next(g for g in document["groups"] if g["name"] == name)
    group["members"] = []
    resp = save_doc(client, csrf, current["revision"], document)
    assert resp.status_code == 200, resp.text
    return resp.json()["data"]


def _generated_config(client, csrf, device) -> tuple[dict, dict]:
    revision = get_current(client).json()["data"]["revision"]
    resp = post_gen(client, csrf, gen_body([device], policy_revision=revision))
    assert resp.status_code == 202, resp.text
    task = wait_task(client, resp.json()["data"]["id"])
    assert task["state"] == "succeeded", task
    release = get_version(client, task["version_id"])
    artifact = next(a for a in release["artifacts"] if a["kind"] == "mihomo_yaml")
    resp = client.get(
        f"/api/v1/versions/{release['id']}/artifacts/{artifact['id']}", headers=h()
    )
    assert resp.status_code == 200, resp.text
    return yaml.safe_load(resp.content), task


def test_every_group_carries_empty_fallback_reject(session) -> None:
    """A group with no usable candidate must drop the flow, never go DIRECT."""
    client, csrf = session
    device = source_with_nodes(client, csrf)
    config, _ = _generated_config(client, csrf, device)
    groups = {g["name"]: g for g in config["proxy-groups"]}
    assert len(groups) == 12
    assert all(g["empty-fallback"] == "REJECT" for g in groups.values())
    # The empty set is expressed as one built-in member, because mihomo refuses
    # a group with neither ``proxies`` nor ``use``.
    assert all(g["proxies"] or g.get("use") for g in groups.values())
    assert "DIRECT" not in {m for g in groups.values() for m in g["proxies"]}


def test_empty_group_generates_and_lands_on_reject(session) -> None:
    """#34 反例: 某组没有节点不再让整份生成失败，落点必须是拒绝。"""
    client, csrf = session
    device = source_with_nodes(client, csrf)
    _empty_group(client, csrf, "GAME-AUTO")

    config, task = _generated_config(client, csrf, device)
    groups = {g["name"]: g for g in config["proxy-groups"]}
    assert groups["GAME-AUTO"]["proxies"] == ["REJECT"]
    assert groups["GAME-AUTO"]["empty-fallback"] == "REJECT"
    # GAME still exists and points at the (now rejecting) sub-group.
    assert "GAME-AUTO" in groups["GAME"]["proxies"]
    assert "DIRECT" not in groups["GAME-AUTO"]["proxies"]

    # The reason is user-visible in the report, as a warning, not a failure.
    warnings = {d["code"]: d for d in task["diagnostics"]}
    assert warnings["GROUP_EMPTY_REJECT"]["severity"] == "warning"
    assert "GAME-AUTO" in warnings["GROUP_EMPTY_REJECT"]["message"]
    assert not [d for d in task["diagnostics"] if d["severity"] == "error"]


def test_unknown_destination_lands_on_reject(session) -> None:
    """未归类/解析失败的目标走末条 MATCH,REJECT，而不是回退直连。"""
    client, csrf = session
    device = source_with_nodes(client, csrf)
    config, _ = _generated_config(client, csrf, device)
    assert config["rules"][-1] == "MATCH,REJECT"
    assert not [r for r in config["rules"] if r.endswith(",DIRECT") and r.startswith("MATCH")]
    # The three-state tail: 境外代理 / 境内直连 / 其余拒绝.
    assert config["rules"][-6:] == [
        "RULE-SET,foreign-domain,PROXY",
        "RULE-SET,cn-domain,DIRECT",
        "RULE-SET,cn-ip,DIRECT",
        "GEOIP,CN,DIRECT",
        "NOT,((GEOIP,CN)),PROXY",
        "MATCH,REJECT",
    ]
    # DNS still travels through the proxy group; a resolution that fails falls
    # through the same rules into the REJECT tail.
    dns = config["dns"]
    assert dns["respect-rules"] is True
    assert all(r.endswith("#PROXY") for r in dns["nameserver"])
    assert config["rule-providers"]["foreign-domain"]["proxy"] == "PROXY"


def test_reserved_ranges_reject_before_the_geoip_tail(session) -> None:
    """保留/未分配段必须先于 GEOIP 拒绝，否则 NOT 分支会把它们送去代理。"""
    client, csrf = session
    device = source_with_nodes(client, csrf)
    config, _ = _generated_config(client, csrf, device)
    rules = config["rules"]
    first_geoip = next(
        i for i, r in enumerate(rules) if r.startswith(("GEOIP,", "NOT,("))
    )
    parsed = [r.split(",") for r in rules[:first_geoip]]
    rejected = {p[1] for p in parsed if len(p) > 2 and p[2] == "REJECT"}
    assert {
        "192.0.2.0/24",
        "198.51.100.0/24",
        "203.0.113.0/24",
        "224.0.0.0/4",
        "240.0.0.0/4",
        "100::/64",
        "2001:db8::/32",
        "ff00::/8",
    } <= rejected
    direct = {p[1] for p in parsed if p[0].startswith("IP-CIDR") and p[2] == "DIRECT"}
    assert {"127.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "fc00::/7"} <= direct
    # 本机回环要真的能连出去，不能被后面的拒绝段截走。
    assert rules[0] == "DOMAIN,localhost,DIRECT"
    # GEOIP 必须保留解析域名目标的能力；带 no-resolve 会把域名流量甩到 MATCH。
    assert not [
        r for r in rules if r.startswith(("GEOIP,", "NOT,(")) and "no-resolve" in r
    ]


def test_reject_is_legal_as_member_and_fallback(session) -> None:
    """REJECT 只作为成员/兜底/规则目标时合法：用户能手动把一组钉成拒绝。"""
    client, csrf = session
    device = source_with_nodes(client, csrf)
    current = get_current(client).json()["data"]
    document = deepcopy(current["document"])
    proxy = next(g for g in document["groups"] if g["name"] == "PROXY")
    proxy["members"] = ["AUTO", "REJECT", "source_nodes"]
    proxy["default_member"] = "REJECT"
    resp = save_doc(client, csrf, current["revision"], document)
    assert resp.status_code == 200, resp.text
    report = validate_doc(client, csrf, resp.json()["data"]["document"]).json()["data"]
    assert report["valid"] is True, report["diagnostics"]
    assert not [d for d in report["diagnostics"] if d["severity"] == "error"]

    config, _ = _generated_config(client, csrf, device)
    groups = {g["name"]: g for g in config["proxy-groups"]}
    assert "REJECT" in groups["PROXY"]["proxies"]


def test_auto_groups_lead_with_reject_while_select_groups_keep_the_pin(session) -> None:
    """#30: 自动组全失效由首位 REJECT 兜底；固定选择保留用户钉住的首位成员。"""
    client, csrf = session
    device = source_with_nodes(client, csrf)
    config, _ = _generated_config(client, csrf, device)
    groups = {g["name"]: g for g in config["proxy-groups"]}
    assert any(g["type"] == "url-test" for g in groups.values())
    assert any(g["type"] == "select" for g in groups.values())
    for name, group in groups.items():
        if group["type"] == "url-test":
            assert group["proxies"][0] == "REJECT", name
            assert group["proxies"].count("REJECT") == 1, name
        else:
            assert "REJECT" not in group["proxies"], name
            first = group["proxies"][0]
            assert first == "AUTO" or first.endswith("-AUTO"), name


def test_url_test_health_check_fields_reach_yaml(session) -> None:
    """The adjustable url_test knobs must survive into the generated YAML."""
    client, csrf = session
    device = source_with_nodes(client, csrf)
    current = get_current(client).json()["data"]
    document = deepcopy(current["document"])
    auto = next(g for g in document["groups"] if g["name"] == "AUTO")
    auto.update({"tolerance": 50, "timeout": 5000, "max_failed_times": 3})
    resp = save_doc(client, csrf, current["revision"], document)
    assert resp.status_code == 200, resp.text

    config, _ = _generated_config(client, csrf, device)
    groups = {g["name"]: g for g in config["proxy-groups"]}
    assert groups["AUTO"]["tolerance"] == 50
    assert groups["AUTO"]["timeout"] == 5000
    assert groups["AUTO"]["max-failed-times"] == 3


def test_user_cannot_create_a_reject_group(session) -> None:
    """#34 反例: 内置目标名不能当组名，组类型仍是 select/url_test。"""
    client, csrf = session
    current = get_current(client).json()["data"]
    document = deepcopy(current["document"])
    document["groups"].append(
        {
            "name": "REJECT",
            "type": "select",
            "members": ["source_nodes"],
            "default_member": "source_nodes",
        }
    )
    report = validate_doc(client, csrf, document)
    assert report.status_code == 200, report.text
    assert "GROUP_NAME_RESERVED" in codes(report.json()["data"])
    assert report.json()["data"]["valid"] is False
    refused = save_doc(client, csrf, current["revision"], document)
    assert refused.status_code == 422, refused.text

    # A group whose *type* is REJECT is outside the closed enum.
    document = deepcopy(current["document"])
    document["groups"].append(
        {"name": "MY_REJECT", "type": "reject", "members": ["source_nodes"]}
    )
    assert validate_doc(client, csrf, document).status_code == 422


@pytest.mark.parametrize("target", ["REJECT", "REJECT-DROP", "PASS"])
def test_builtin_targets_stay_available_as_rule_targets(session, target) -> None:
    client, csrf = session
    current = get_current(client).json()["data"]
    document = deepcopy(current["document"])
    document["ordered_rules"].insert(
        -1, {"type": "domain_suffix", "value": "example.org", "target": target}
    )
    report = validate_doc(client, csrf, document).json()["data"]
    assert report["valid"] is True, report["diagnostics"]
    assert not [d for d in report["diagnostics"] if d["code"] == "RULE_TARGET_DANGLING"]

"""Issue #46: sing-box target export and per-target isolation."""
from __future__ import annotations

import copy
import json
from pathlib import Path
import re
import uuid

import pytest

from conftest import SYNTH_NODE_URI, SYNTH_NODE_URI_2, SYNTH_UUID, h, hw
from proxy_converter.adapters.singbox import emit_singbox
from proxy_converter.application.sources import book_of
from proxy_converter.core.nodes import parse_vless_uri
from proxy_converter.core.policy import build_plan
from test_generation import add_inline_source, create_config_for_sources, wait_task
from test_sources import SUB_A, create_subscription, set_fetch


def _policy_doc(**overrides) -> dict:
    document = {
        "version": "issue46-test",
        "groups": [
            {
                "name": "AUTO",
                "type": "url_test",
                "members": ["source_nodes", "DIRECT"],
                "test_url": "https://probe.example.invalid/health",
                "interval_seconds": 300,
                "tolerance": 50,
            },
            {
                "name": "PROXY",
                "type": "select",
                "members": ["AUTO", "DIRECT"],
                "default_member": "AUTO",
            },
        ],
        "ordered_rules": [
            {"type": "domain_suffix", "value": "example.com", "target": "PROXY"},
            {"type": "ip_cidr", "value": "10.0.0.0/8", "target": "DIRECT"},
            {"type": "match", "target": "REJECT"},
        ],
        "dns_intent": {
            "default_resolvers": ["https://dns.example.invalid/dns-query?policy=issue46"],
            "private_domains": ["lan.example.invalid", "*.internal.example"],
            "proxy_resolution": "client_supported_proxy",
            "ipv6": True,
        },
        "rule_sources": [
            {
                "id": "public-domains",
                "behavior": "domain",
                "mihomo_url": "https://rules.example.invalid/mihomo.yaml",
                "singbox_url": "https://rules.example.invalid/singbox.json",
                "update_seconds": 3600,
                "source_ref": "controlled test rule source",
            }
        ],
    }
    document["ordered_rules"].insert(
        2, {"type": "rule_set", "value": "public-domains", "target": "PROXY"}
    )
    document.update(copy.deepcopy(overrides))
    return document


def _policy_with_group_member(member: str) -> dict:
    document = _policy_doc()
    document["groups"][0]["members"] = ["source_nodes", member]
    return document


def _with_fingerprint(uri: str, fingerprint: str = "chrome") -> str:
    before_fragment, marker, fragment = uri.partition("#")
    return f"{before_fragment}&fp={fingerprint}{marker}{fragment}"


def _save_policy(client, csrf: str, document: dict) -> int:
    current = client.get("/api/v1/policies/current", headers=h())
    assert current.status_code == 200, current.text
    response = client.put(
        "/api/v1/policies/current",
        headers=hw(csrf),
        json={
            "expected_revision": current.json()["data"]["revision"],
            "document": document,
        },
    )
    assert response.status_code == 200, response.text
    return response.json()["data"]["revision"]


def _generate(client, csrf: str, config: dict, targets: list[str]) -> dict:
    response = client.post(
        "/api/v1/generations",
        headers={**hw(csrf), "Idempotency-Key": str(uuid.uuid4())},
        json={
            "config_id": config["id"],
            "config_revision": config["revision"],
            "targets": targets,
        },
    )
    assert response.status_code == 202, response.text
    return wait_task(client, response.json()["data"]["id"])


def _download_kind(client, task: dict, kind: str) -> tuple[dict, bytes]:
    version = client.get(f"/api/v1/versions/{task['version_id']}", headers=h())
    assert version.status_code == 200, version.text
    artifact = next(item for item in version.json()["data"]["artifacts"] if item["kind"] == kind)
    response = client.get(
        f"/api/v1/versions/{task['version_id']}/artifacts/{artifact['id']}",
        headers=h(),
    )
    assert response.status_code == 200, response.text
    return artifact, response.content


def test_singbox_download_preserves_policy_groups_rules_dns_and_vless(session, tmp_path) -> None:
    client, csrf = session
    policy_revision = _save_policy(client, csrf, _policy_doc())
    source = add_inline_source(
        client, csrf, [{"alias": "issue46-vless", "uri": _with_fingerprint(SYNTH_NODE_URI)}]
    )
    config = create_config_for_sources(
        client, csrf, policy_revision=policy_revision, source_ids=[source["id"]]
    )

    task = _generate(client, csrf, config, ["singbox"])

    assert task["state"] == "succeeded", task
    assert task["targets"][0]["target"] == "singbox"
    assert task["targets"][0]["state"] == "succeeded"
    artifact, content = _download_kind(client, task, "singbox_json")
    assert artifact["target"] == "singbox"
    assert artifact["filename"].endswith(".json")
    assert content.endswith(b"\n")
    document = json.loads(content)
    (tmp_path / "singbox.json").write_bytes(content)
    outbounds = {outbound["tag"]: outbound for outbound in document["outbounds"]}
    assert outbounds["PROXY"]["type"] == "selector"
    assert outbounds["PROXY"]["outbounds"] == ["AUTO", "DIRECT"]
    assert outbounds["AUTO"]["type"] == "urltest"
    assert outbounds["AUTO"]["outbounds"] == ["issue46-vless", "DIRECT"]
    assert outbounds["issue46-vless"]["type"] == "vless"
    assert outbounds["issue46-vless"]["uuid"] == SYNTH_UUID
    assert outbounds["issue46-vless"]["tls"]["reality"]["enabled"] is True
    assert outbounds["issue46-vless"]["tls"]["utls"] == {
        "enabled": True,
        "fingerprint": "chrome",
    }
    saved_policy = client.get("/api/v1/policies/current", headers=h()).json()["data"]["document"]
    route_rules = document["route"]["rules"]
    assert route_rules
    assert all(rule["action"] == "route" for rule in route_rules)
    assert all("outbound" in rule for rule in route_rules)
    saved_domain = saved_policy["ordered_rules"][0]["value"]
    domain_rule_index = next(
        index for index, rule in enumerate(route_rules)
        if rule.get("domain_suffix") == [saved_domain]
    )
    ip_rule_index = next(
        index for index, rule in enumerate(route_rules)
        if rule.get("ip_cidr") == ["10.0.0.0/8"]
    )
    ruleset_index = next(
        index for index, rule in enumerate(route_rules)
        if rule.get("rule_set") == ["public-domains"]
    )
    assert domain_rule_index < ip_rule_index < ruleset_index
    assert document["route"]["final"] == "REJECT"
    assert document["route"]["rule_set"][0]["format"] == "source"
    assert document["route"]["rule_set"][0]["url"].endswith("singbox.json")
    assert document["dns"]["rules"]
    assert all(rule["action"] == "route" for rule in document["dns"]["rules"])
    assert all(isinstance(rule["server"], str) for rule in document["dns"]["rules"])
    assert document["dns"]["final"]
    assert document["dns"]["servers"][0]["detour"] == "PROXY"
    assert all(server.get("detour") != "DIRECT" for server in document["dns"]["servers"])
    assert document["dns"]["servers"][0]["path"].endswith("?policy=issue46")
    assert document["dns"]["strategy"] == "prefer_ipv6"
    private_rule = next(rule for rule in document["dns"]["rules"] if rule["server"] == "dns-local")
    assert private_rule["domain"] == ["lan.example.invalid"]
    assert private_rule["domain_regex"] == [r"(?i)^[^.]+\.internal\.example$"]
    assert re.fullmatch(private_rule["domain_regex"][0], "a.internal.example")


def test_singbox_uses_binary_rule_set_format_for_srs_urls() -> None:
    policy = _policy_doc()
    policy["rule_sources"][0]["singbox_url"] = "https://rules.example.invalid/singbox.srs?rev=1"

    content, _ = emit_singbox(build_plan(policy), [])

    document = json.loads(content)
    assert document["route"]["rule_set"][0]["format"] == "binary"


def test_singbox_ignores_no_resolve_on_non_ip_rules() -> None:
    policy = _policy_doc()
    policy["ordered_rules"][0]["no_resolve"] = True

    content, _ = emit_singbox(build_plan(policy), [])

    document = json.loads(content)
    assert document["route"]["rules"][0]["domain_suffix"] == ["example.com"]


def test_singbox_translates_wildcard_domain_rules_in_route_and_dns() -> None:
    policy = _policy_doc(
        ordered_rules=[
            {"type": "domain", "value": "*.exact.example.invalid", "target": "PROXY"},
            {"type": "domain_suffix", "value": "*.suffix.example.invalid", "target": "DIRECT"},
            {"type": "match", "target": "REJECT"},
        ],
        rule_sources=[],
    )

    content, _ = emit_singbox(build_plan(policy), [])

    document = json.loads(content)
    serialized = json.dumps(document)
    assert "*.exact.example.invalid" not in serialized
    assert "*.suffix.example.invalid" not in serialized
    route_regexes = [
        rule["domain_regex"][0]
        for rule in document["route"]["rules"]
        if "domain_regex" in rule
    ]
    assert route_regexes == [
        r"(?i)^[^.]+\.exact\.example\.invalid$",
        r"(?i)^[^.]+\.suffix\.example\.invalid$",
    ]
    assert re.fullmatch(route_regexes[0], "a.exact.example.invalid")
    assert not re.fullmatch(route_regexes[0], "exact.example.invalid")
    dns_regexes = [
        rule["domain_regex"][0]
        for rule in document["dns"]["rules"]
        if rule.get("server") != "dns-local" and "domain_regex" in rule
    ]
    assert dns_regexes == route_regexes


def test_singbox_exports_loopback_mixed_inbound(session) -> None:
    client, csrf = session
    policy_revision = _save_policy(client, csrf, _policy_doc())
    source = add_inline_source(
        client, csrf, [{"alias": "issue46-inbound", "uri": _with_fingerprint(SYNTH_NODE_URI)}]
    )
    config = create_config_for_sources(
        client, csrf, policy_revision=policy_revision, source_ids=[source["id"]]
    )

    task = _generate(client, csrf, config, ["singbox"])

    assert task["state"] == "succeeded", task
    _, content = _download_kind(client, task, "singbox_json")
    document = json.loads(content)
    assert document["inbounds"] == [
        {
            "type": "mixed",
            "tag": "mixed-in",
            "listen": "127.0.0.1",
            "listen_port": 2080,
        }
    ]


def test_singbox_node_tags_are_unique_safe_and_do_not_leak_names() -> None:
    long_name = "long-node-" + "x" * 220
    unsupported_name = "private unsupported node alias"
    spx_uri = SYNTH_NODE_URI.replace("&sid=ab", "&sid=ab&spx=%2Fcamouflage")
    nodes = [
        ("DIRECT", parse_vless_uri(_with_fingerprint(SYNTH_NODE_URI))),
        ("REJECT", parse_vless_uri(_with_fingerprint(SYNTH_NODE_URI_2))),
        ("PASS", parse_vless_uri(_with_fingerprint(SYNTH_NODE_URI))),
        ("REJECT-DROP", parse_vless_uri(_with_fingerprint(SYNTH_NODE_URI_2))),
        ("duplicate", parse_vless_uri(_with_fingerprint(SYNTH_NODE_URI))),
        ("duplicate", parse_vless_uri(_with_fingerprint(SYNTH_NODE_URI_2))),
        (long_name, parse_vless_uri(_with_fingerprint(SYNTH_NODE_URI))),
        (long_name, parse_vless_uri(_with_fingerprint(SYNTH_NODE_URI_2))),
        (unsupported_name, parse_vless_uri(_with_fingerprint(spx_uri))),
    ]

    content, diagnostics = emit_singbox(build_plan(_policy_doc()), nodes)

    document = json.loads(content)
    outbound_tags = [item["tag"] for item in document["outbounds"]]
    node_outbounds = [item for item in document["outbounds"] if item["type"] == "vless"]
    node_tags = [item["tag"] for item in node_outbounds]
    assert len(outbound_tags) == len(set(outbound_tags))
    assert len(node_outbounds) == 8
    assert not set(node_tags) & {"DIRECT", "REJECT", "REJECT-DROP", "PASS"}
    assert all(len(tag) <= 120 for tag in outbound_tags)
    assert long_name not in node_tags
    long_tags = [tag for tag in node_tags if tag.startswith("long-node-")]
    assert len(long_tags) == 2
    assert all(re.fullmatch(r"long-node-x+-[0-9a-f]{12}(?:-\d+)?", tag) for tag in long_tags)
    assert long_name not in json.dumps(document)
    assert long_name not in json.dumps(diagnostics)
    assert unsupported_name not in json.dumps(diagnostics)
    assert unsupported_name not in node_tags
    normalized = [item for item in diagnostics if item["code"] == "NODE_TAG_NORMALIZED"]
    unsupported = [item for item in diagnostics if item["code"] == "TARGET_SKIPPED_NODE"]
    assert len(normalized) == 7
    assert len(unsupported) == 1
    assert all(item["severity"] == "warning" for item in diagnostics)
    assert {item["field"] for item in diagnostics} == {
        "nodes.1", "nodes.2", "nodes.3", "nodes.4", "nodes.6", "nodes.7", "nodes.8", "nodes.9"
    }
    auto_members = next(item for item in document["outbounds"] if item["tag"] == "AUTO")["outbounds"]
    assert set(node_tags).issubset(auto_members)
    assert len(auto_members) == len(set(auto_members))
    assert auto_members.count("DIRECT") == 1

    repeated_content, _ = emit_singbox(build_plan(_policy_doc()), nodes)
    repeated_doc = json.loads(repeated_content)
    assert [item["tag"] for item in repeated_doc["outbounds"]] == outbound_tags


def test_singbox_skipping_required_group_node_fails_only_singbox(session) -> None:
    client, csrf = session
    policy = _policy_doc()
    policy["groups"][0]["members"] = ["source_nodes"]
    policy_revision = _save_policy(client, csrf, policy)
    spx_uri = SYNTH_NODE_URI.replace("&sid=ab", "&sid=ab&spx=%2Fcamouflage")
    source = add_inline_source(
        client,
        csrf,
        [{"alias": "issue46-required-group-node", "uri": _with_fingerprint(spx_uri)}],
    )
    config = create_config_for_sources(
        client, csrf, policy_revision=policy_revision, source_ids=[source["id"]]
    )

    task = _generate(client, csrf, config, ["node_links", "singbox"])

    states = {item["target"]: item["state"] for item in task["targets"]}
    assert states == {"node_links": "succeeded", "singbox": "failed"}, task
    singbox = next(item for item in task["targets"] if item["target"] == "singbox")
    assert "issue46-required-group-node" not in json.dumps(singbox["diagnostics"])
    assert any("group" in item["message"].lower() for item in singbox["diagnostics"])
    version = client.get(
        f"/api/v1/versions/{task['version_id']}", headers=h()
    ).json()["data"]
    assert any(item["target"] == "node_links" for item in version["artifacts"])
    assert not any(item["target"] == "singbox" for item in version["artifacts"])


def test_missing_singbox_rule_set_url_fails_only_singbox(session) -> None:
    client, csrf = session
    policy = _policy_doc()
    policy["rule_sources"][0].pop("singbox_url")
    policy_revision = _save_policy(client, csrf, policy)
    source = add_inline_source(
        client, csrf, [{"alias": "issue46-mihomo-only-url", "uri": _with_fingerprint(SYNTH_NODE_URI)}]
    )
    config = create_config_for_sources(
        client, csrf, policy_revision=policy_revision, source_ids=[source["id"]]
    )

    task = _generate(client, csrf, config, ["mihomo", "singbox"])

    assert task["state"] == "partial", task
    mihomo, singbox = task["targets"]
    assert (mihomo["target"], mihomo["state"]) == ("mihomo", "succeeded")
    assert (singbox["target"], singbox["state"]) == ("singbox", "failed")
    assert not any(diagnostic.get("target") == "singbox" for diagnostic in mihomo["diagnostics"])
    assert any(diagnostic["code"] == "CAPABILITY_UNSUPPORTED" for diagnostic in singbox["diagnostics"])
    artifact, content = _download_kind(client, task, "mihomo_yaml")
    assert artifact["target"] == "mihomo"
    assert content
    version = client.get(f"/api/v1/versions/{task['version_id']}", headers=h()).json()["data"]
    assert not any(item["kind"] == "singbox_json" for item in version["artifacts"])


def test_singbox_skips_reality_without_declared_fingerprint(session) -> None:
    client, csrf = session
    source = add_inline_source(
        client, csrf, [{"alias": "reality-no-fingerprint", "uri": SYNTH_NODE_URI}]
    )
    policy_revision = _save_policy(client, csrf, _policy_doc())
    config = create_config_for_sources(
        client, csrf, policy_revision=policy_revision, source_ids=[source["id"]]
    )

    task = _generate(client, csrf, config, ["singbox"])

    assert task["state"] == "succeeded", task
    singbox = next(item for item in task["targets"] if item["target"] == "singbox")
    assert len(singbox["diagnostics"]) == 1
    assert singbox["diagnostics"][0]["code"] == "TARGET_SKIPPED_NODE"
    _, content = _download_kind(client, task, "singbox_json")
    document = json.loads(content)
    outbounds = {item["tag"]: item for item in document["outbounds"]}
    assert "reality-no-fingerprint" not in outbounds
    assert outbounds["AUTO"]["outbounds"] == ["DIRECT"]


def test_inline_stored_unsupported_node_uses_target_skip_code(session) -> None:
    client, csrf = session
    source = add_inline_source(
        client, csrf, [{"alias": "legacy-inline-node", "uri": SYNTH_NODE_URI}]
    )
    workspace = client.app.state.workspace
    with workspace.transaction() as state:
        stored = next(item for item in book_of(state)["items"] if item["id"] == source["id"])
        stored["nodes"][0]["enc_uri"] = workspace.secrets.seal(
            "ss://synthetic@legacy.example.invalid:8388#legacy"
        )
    policy_revision = _save_policy(client, csrf, _policy_doc())
    config = create_config_for_sources(
        client, csrf, policy_revision=policy_revision, source_ids=[source["id"]]
    )

    task = _generate(client, csrf, config, ["singbox"])

    assert task["state"] == "succeeded", task
    singbox = next(item for item in task["targets"] if item["target"] == "singbox")
    assert [item["code"] for item in singbox["diagnostics"]] == ["TARGET_SKIPPED_NODE"]
    assert singbox["diagnostics"][0]["severity"] == "warning"
    assert "legacy.example.invalid" not in json.dumps(singbox["diagnostics"])


def test_singbox_fixture_omits_remote_rule_sets(session) -> None:
    client, csrf = session
    policy = _policy_doc(
        ordered_rules=[
            {"type": "domain_suffix", "value": "cli.example.invalid", "target": "PROXY"},
            {"type": "match", "target": "REJECT"},
        ],
        rule_sources=[],
    )
    policy_revision = _save_policy(client, csrf, policy)
    source = add_inline_source(
        client, csrf, [{"alias": "issue46-cli-vless", "uri": _with_fingerprint(SYNTH_NODE_URI)}]
    )
    config = create_config_for_sources(
        client, csrf, policy_revision=policy_revision, source_ids=[source["id"]]
    )

    task = _generate(client, csrf, config, ["singbox"])

    assert task["state"] == "succeeded", task
    _, content = _download_kind(client, task, "singbox_json")
    document = json.loads(content)
    assert document["route"].get("rule_set", []) == []


def test_shipped_geo_split_policy_fails_singbox_but_not_mihomo(session) -> None:
    client, csrf = session
    template_path = (
        Path(__file__).parents[2]
        / "desktop"
        / "src"
        / "features"
        / "policy"
        / "templates"
        / "geo-split.json"
    )
    document = json.loads(template_path.read_text(encoding="utf-8"))
    assert len(document["dns_intent"]["default_resolvers"]) == 3
    assert any(
        source["id"] == "cn-ip" and source["behavior"] == "ipcidr"
        for source in document["rule_sources"]
    )
    assert any(
        rule["type"] == "rule_set" and rule["value"] == "cn-ip"
        for rule in document["ordered_rules"]
    )
    policy_revision = _save_policy(client, csrf, document)
    source = add_inline_source(
        client, csrf, [{"alias": "issue46-vless", "uri": _with_fingerprint(SYNTH_NODE_URI)}]
    )
    config = create_config_for_sources(
        client, csrf, policy_revision=policy_revision, source_ids=[source["id"]]
    )

    task = _generate(client, csrf, config, ["mihomo", "singbox"])

    assert {item["target"]: item["state"] for item in task["targets"]} == {
        "mihomo": "succeeded",
        "singbox": "failed",
    }, task
    failed = next(item for item in task["targets"] if item["target"] == "singbox")
    assert failed["diagnostics"]
    assert any(item["severity"] == "error" for item in failed["diagnostics"])


def test_singbox_maps_supported_share_protocols(session) -> None:
    client, csrf = session
    source = create_subscription(client, csrf, name="issue46-share-protocols")
    links = [
        f"vmess://{SYNTH_UUID}@vmess.example.invalid:443"
        "?encryption=auto&type=grpc&serviceName=vmess-api&security=tls"
        "&sni=vmess.example.invalid&alpn=h2&fp=chrome#vmess-grpc",
        "ss://YWVzLTI1Ni1nY206dGVzdC1wYXNz@ss.example.invalid:8388#ss-node",
        "trojan://trojan-password@trojan.example.invalid:443?type=ws&path=%2Fws"
        "&host=front.example.invalid&sni=trojan.example.invalid&alpn=h2&fp=chrome#trojan-ws",
        "hysteria2://hy2-password@hy2.example.invalid:443?sni=hy2.example.invalid"
        "&alpn=h3&insecure=1&obfs=salamander&obfs-password=obfs-test"
        "&upmbps=50&downmbps=100#hy2-node",
    ]
    calls = set_fetch(client, {SUB_A: "\n".join(links)})
    policy_revision = _save_policy(client, csrf, _policy_doc())
    config = create_config_for_sources(
        client, csrf, policy_revision=policy_revision, source_ids=[source["id"]]
    )

    task = _generate(client, csrf, config, ["singbox"])

    assert task["state"] == "succeeded", task
    assert calls == [SUB_A]
    _, content = _download_kind(client, task, "singbox_json")
    document = json.loads(content)
    outbounds = {outbound["tag"]: outbound for outbound in document["outbounds"]}
    assert outbounds["vmess-grpc"]["security"] == "auto"
    assert outbounds["vmess-grpc"]["transport"] == {
        "type": "grpc",
        "service_name": "vmess-api",
    }
    assert outbounds["vmess-grpc"]["tls"]["server_name"] == "vmess.example.invalid"
    assert outbounds["ss-node"]["method"] == "aes-256-gcm"
    assert outbounds["trojan-ws"]["transport"] == {
        "type": "ws",
        "path": "/ws",
        "headers": {"Host": "front.example.invalid"},
    }
    assert outbounds["trojan-ws"]["tls"]["utls"]["fingerprint"] == "chrome"
    assert outbounds["hy2-node"]["up_mbps"] == 50
    assert outbounds["hy2-node"]["down_mbps"] == 100
    assert outbounds["hy2-node"]["obfs"] == {
        "type": "salamander",
        "password": "obfs-test",
    }


def test_singbox_unsupported_semantics_fail_only_singbox(session) -> None:
    client, csrf = session
    source = add_inline_source(
        client, csrf, [{"alias": "issue46-vless", "uri": SYNTH_NODE_URI}]
    )
    cases = [
        ("PASS", _policy_doc(ordered_rules=[{"type": "match", "target": "PASS"}])),
        ("PASS", _policy_with_group_member("PASS")),
        (
            "REJECT-DROP",
            _policy_doc(ordered_rules=[{"type": "match", "target": "REJECT-DROP"}]),
        ),
        ("REJECT-DROP", _policy_with_group_member("REJECT-DROP")),
        (
            "no_resolve",
            _policy_doc(
                ordered_rules=[
                    {"type": "ip_cidr", "value": "203.0.113.0/24", "target": "DIRECT", "no_resolve": True},
                    {"type": "match", "target": "REJECT"},
                ]
            ),
        ),
        (
            "rule-set",
            _policy_doc(
                ordered_rules=[
                    {"type": "rule_set", "value": "public-domains", "target": "PROXY"},
                    {"type": "match", "target": "REJECT"},
                ],
                rule_sources=[
                    {
                        "id": "public-domains",
                        "behavior": "domain",
                        "mihomo_url": "https://rules.example.invalid/mihomo.yaml",
                        "update_seconds": 3600,
                        "source_ref": "controlled test rule source",
                    }
                ],
            ),
        ),
        (
            "sing-box rule-set",
            _policy_doc(
                ordered_rules=[
                    {"type": "rule_set", "value": "cn-ip", "target": "DIRECT"},
                    {"type": "match", "target": "REJECT"},
                ],
                rule_sources=[
                    {
                        "id": "cn-ip",
                        "behavior": "ipcidr",
                        "mihomo_url": "https://rules.example.invalid/geoip/cn.yaml",
                        "update_seconds": 3600,
                        "source_ref": "controlled test IP rule source",
                    }
                ],
            ),
        ),
        (
            "GeoIP",
            _policy_doc(
                ordered_rules=[
                    {"type": "geoip", "value": "CN", "target": "DIRECT"},
                    {"type": "match", "target": "REJECT"},
                ]
            ),
        ),
        (
            "DNS resolver",
            _policy_doc(
                dns_intent={
                    "default_resolvers": [
                        "https://dns-one.example.invalid/dns-query",
                        "https://dns-two.example.invalid/dns-query",
                    ],
                    "private_domains": ["lan.example.invalid"],
                    "proxy_resolution": "client_supported_proxy",
                    "ipv6": True,
                }
            ),
        ),
    ]
    for expected_code, document in cases:
        policy_revision = _save_policy(client, csrf, document)
        config = create_config_for_sources(
            client, csrf, policy_revision=policy_revision, source_ids=[source["id"]]
        )
        task = _generate(client, csrf, config, ["node_links", "singbox"])
        states = {item["target"]: item["state"] for item in task["targets"]}
        assert states == {"node_links": "succeeded", "singbox": "failed"}, task
        failed = next(item for item in task["targets"] if item["target"] == "singbox")
        assert failed["diagnostics"]
        assert any(item["severity"] == "error" for item in failed["diagnostics"])
        assert "uuid" not in json.dumps(failed["diagnostics"]).lower()
        assert any(
            expected_code.lower() in item["message"].lower()
            for item in failed["diagnostics"]
        ), failed["diagnostics"]


def test_singbox_skips_unrepresentable_subscription_node_with_safe_diagnostic(session) -> None:
    client, csrf = session
    source = create_subscription(client, csrf, name="issue46-mixed-subscription")
    invalid_uri = (
        "vmess://22222222-3333-4444-5555-666666666666@node.example.invalid:443"
        "?type=xhttp#unsupported-vmess"
    )
    calls = set_fetch(client, {SUB_A: invalid_uri})
    inline = add_inline_source(
        client, csrf, [{"alias": "issue46-vless", "uri": _with_fingerprint(SYNTH_NODE_URI)}]
    )
    policy_revision = _save_policy(client, csrf, _policy_doc())
    config = create_config_for_sources(
        client,
        csrf,
        policy_revision=policy_revision,
        source_ids=[source["id"], inline["id"]],
    )

    task = _generate(client, csrf, config, ["mihomo", "singbox"])

    assert task["state"] == "succeeded", task
    assert calls == [SUB_A]
    states = {item["target"]: item["state"] for item in task["targets"]}
    assert states == {"mihomo": "succeeded", "singbox": "succeeded"}
    singbox = next(item for item in task["targets"] if item["target"] == "singbox")
    assert len(singbox["diagnostics"]) == 1
    diagnostic = singbox["diagnostics"][0]
    assert diagnostic["code"] == "TARGET_SKIPPED_NODE"
    assert "node #1" in diagnostic["message"]
    assert "22222222-3333-4444-5555-666666666666" not in diagnostic["message"]
    assert "node.example.invalid" not in diagnostic["message"]
    _, content = _download_kind(client, task, "singbox_json")
    document = json.loads(content)
    tags = {item["tag"] for item in document["outbounds"]}
    assert "issue46-vless" in tags
    assert "unsupported-vmess" not in tags


def test_singbox_skips_reality_spx_node_and_keeps_supported_nodes(session) -> None:
    client, csrf = session
    spx_uri = SYNTH_NODE_URI.replace("&sid=ab", "&sid=ab&spx=%2Fcamouflage")
    source = add_inline_source(
        client,
        csrf,
        [
            {"alias": "reality-spx", "uri": spx_uri},
            {"alias": "issue46-vless", "uri": _with_fingerprint(SYNTH_NODE_URI_2)},
        ],
    )
    policy_revision = _save_policy(client, csrf, _policy_doc())
    config = create_config_for_sources(
        client, csrf, policy_revision=policy_revision, source_ids=[source["id"]]
    )

    task = _generate(client, csrf, config, ["singbox"])

    assert task["state"] == "succeeded", task
    singbox = next(item for item in task["targets"] if item["target"] == "singbox")
    assert len(singbox["diagnostics"]) == 1
    diagnostic = singbox["diagnostics"][0]
    assert diagnostic["code"] == "TARGET_SKIPPED_NODE"
    assert "node 1" in diagnostic["message"].lower()
    assert "camouflage" not in diagnostic["message"]
    assert "node.example.invalid" not in diagnostic["message"]
    _, content = _download_kind(client, task, "singbox_json")
    document = json.loads(content)
    outbounds = {item["tag"]: item for item in document["outbounds"]}
    assert "reality-spx" not in outbounds
    assert "issue46-vless" in outbounds
    assert "issue46-vless" in outbounds["AUTO"]["outbounds"]


def test_singbox_fails_if_reality_spx_is_required_group_egress(session) -> None:
    client, csrf = session
    spx_uri = SYNTH_NODE_URI.replace("&sid=ab", "&sid=ab&spx=%2Fcamouflage")
    source = add_inline_source(
        client, csrf, [{"alias": "reality-spx", "uri": spx_uri}]
    )
    policy = _policy_doc()
    policy["groups"][0]["members"] = ["source_nodes"]
    policy_revision = _save_policy(client, csrf, policy)
    config = create_config_for_sources(
        client, csrf, policy_revision=policy_revision, source_ids=[source["id"]]
    )

    task = _generate(client, csrf, config, ["mihomo", "singbox"])

    assert {item["target"]: item["state"] for item in task["targets"]} == {
        "mihomo": "succeeded",
        "singbox": "failed",
    }, task
    singbox = next(item for item in task["targets"] if item["target"] == "singbox")
    assert any(
        "required policy group" in item["message"].lower()
        for item in singbox["diagnostics"]
    ), singbox["diagnostics"]


def test_singbox_fails_if_skipped_nodes_empty_a_required_group(session) -> None:
    client, csrf = session
    source = create_subscription(client, csrf, name="issue46-required-group")
    invalid_uri = (
        "vmess://22222222-3333-4444-5555-666666666666@node.example.invalid:443"
        "?type=xhttp#unsupported-vmess"
    )
    calls = set_fetch(client, {SUB_A: invalid_uri})
    document = _policy_doc()
    document["groups"][0]["members"] = ["source_nodes"]
    policy_revision = _save_policy(client, csrf, document)
    config = create_config_for_sources(
        client, csrf, policy_revision=policy_revision, source_ids=[source["id"]]
    )

    task = _generate(client, csrf, config, ["mihomo", "singbox"])

    assert calls == [SUB_A]
    assert {item["target"]: item["state"] for item in task["targets"]} == {
        "mihomo": "succeeded",
        "singbox": "failed",
    }
    singbox = next(item for item in task["targets"] if item["target"] == "singbox")
    assert any(
        "required policy group" in item["message"].lower()
        for item in singbox["diagnostics"]
    ), singbox["diagnostics"]


def test_node_links_and_singbox_share_one_subscription_fetch(session) -> None:
    client, csrf = session
    source = create_subscription(client, csrf, name="issue46-shared-snapshot")
    calls = set_fetch(client, {SUB_A: _with_fingerprint(SYNTH_NODE_URI)})
    policy_revision = _save_policy(client, csrf, _policy_doc())
    config = create_config_for_sources(
        client, csrf, policy_revision=policy_revision, source_ids=[source["id"]]
    )

    task = _generate(client, csrf, config, ["node_links", "singbox"])

    assert task["state"] == "succeeded", task
    assert calls == [SUB_A]
    assert len(task["source_fetches"]) == 1
    assert {item["target"]: item["state"] for item in task["targets"]} == {
        "node_links": "succeeded",
        "singbox": "succeeded",
    }
    _, content = _download_kind(client, task, "singbox_json")
    document = json.loads(content)
    outbound = next(item for item in document["outbounds"] if item["tag"] == "synth-node")
    assert outbound["uuid"] == SYNTH_UUID

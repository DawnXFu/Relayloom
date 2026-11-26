"""Exercise the shipped Mihomo preset through save, generation and download.

Only synthetic devices/nodes and isolated storage are used. No network fetches.
"""
from __future__ import annotations

import json

import yaml

from conftest import REPO_ROOT, SYNTH_NODE_URI_3, compose_personal, h
from test_generation import (
    source_with_nodes,
    gen_body,
    get_version,
    post_gen,
    wait_task,
)
from test_policy import save_doc, validate_doc


def base_template():
    return json.loads((
        REPO_ROOT / "desktop/src/features/policy/templates/geo-split.json"
    ).read_text(encoding="utf-8"))


def template():
    """The fixed template plus the personal layer, i.e. what the editor applies."""
    return compose_personal(base_template())


def test_geo_template_saves_and_generates_explicit_direct_overrides(session):
    client, csrf = session
    device = source_with_nodes(client, csrf)
    report = validate_doc(client, csrf, template()).json()["data"]
    assert report["valid"], report
    # YAML domain/ipcidr sources are native Mihomo features, not MRS-only.
    assert not any(
        "mrs" in d["message"].lower() for d in report["diagnostics"]
    )
    saved = save_doc(client, csrf, 1, template())
    assert saved.status_code == 200, saved.text
    resp = post_gen(client, csrf, gen_body([device], policy_revision=2))
    assert resp.status_code == 202, resp.text
    task = wait_task(client, resp.json()["data"]["id"])
    assert task["state"] == "succeeded", task
    release = get_version(client, task["version_id"])
    artifact = next(a for a in release["artifacts"] if a["kind"] == "mihomo_yaml")
    response = client.get(
        f"/api/v1/versions/{release['id']}/artifacts/{artifact['id']}", headers=h()
    )
    assert response.status_code == 200
    config = yaml.safe_load(response.content)
    rules = config["rules"]
    first_remote = next(i for i, r in enumerate(rules) if r.startswith("RULE-SET,"))
    for domain in ("cug.edu.cn", "sciencedirect.com",
                   "oray.com", "oray.net", "orayimg.com"):
        assert rules.index(f"DOMAIN-SUFFIX,{domain},DIRECT") < first_remote
    for process in ("AweSun.exe", "SunloginClient.exe"):
        assert rules.index(f"PROCESS-NAME,{process},DIRECT") < first_remote
    # The default table (migration import) also lands in the artifact: the
    # domestic-AI set stays DIRECT.  #35 changes the old expectation here:
    # overseas AI used to be absent, and now it must reach the AI group.
    from proxy_converter.core.policy import AI_HOSTS

    for domain in ("feishu.cn", "kling.ai", "vidu.com", "arxiv.org"):
        assert rules.index(f"DOMAIN-SUFFIX,{domain},DIRECT") < first_remote
    for domain in sorted(AI_HOSTS):
        assert rules.index(f"DOMAIN-SUFFIX,{domain},AI") < first_remote
    # Steam store/community use the game group; the download CDN stays DIRECT.
    for domain in ("steamcommunity.com", "store.steampowered.com",
                   "steampowered.com"):
        assert rules.index(f"DOMAIN-SUFFIX,{domain},GAME") < first_remote
    for domain in ("steamcontent.com", "steamstatic.com", "akamaihd.net"):
        assert rules.index(f"DOMAIN-SUFFIX,{domain},DIRECT") < first_remote
    dns = config["dns"]
    assert dns["respect-rules"] is True
    assert len(dns["nameserver"]) == 3
    assert all(r.endswith("#PROXY") for r in dns["nameserver"])
    assert len(dns["proxy-server-nameserver"]) == 2
    assert all(r.endswith("#DIRECT") for r in dns["proxy-server-nameserver"])
    assert "fallback-filter" not in dns and "fallback" not in dns
    policy = dns["nameserver-policy"]
    assert policy["rule-set:foreign-domain"] == dns["nameserver"]
    assert policy["rule-set:cn-domain"] == dns["direct-nameserver"]
    assert policy["+.sciencedirect.com"] == dns["direct-nameserver"]
    assert policy["localhost"] == "system"
    assert rules.index("IP-CIDR,10.0.0.0/8,DIRECT,no-resolve") < first_remote
    # #34: 境内 DIRECT / 境外代理 / 其余 REJECT，末条不再是 match->PROXY。
    # 客户端自带 GeoIP 库先认 CN，其余交给 NOT 分支，未识别地址落末条拒绝。
    assert rules[-6:] == [
        "RULE-SET,foreign-domain,PROXY",
        "RULE-SET,cn-domain,DIRECT",
        "RULE-SET,cn-ip,DIRECT",
        "GEOIP,CN,DIRECT",
        "NOT,((GEOIP,CN)),PROXY",
        "MATCH,REJECT",
    ]
    # 保留/未分配段在动态规则集之前显式拒绝，否则会被 NOT 分支送进代理。
    first_dynamic = rules.index("RULE-SET,foreign-domain,PROXY")
    reserved = {
        "IP-CIDR,192.0.2.0/24,REJECT,no-resolve",
        "IP-CIDR,203.0.113.0/24,REJECT,no-resolve",
        "IP-CIDR6,2001:db8::/32,REJECT,no-resolve",
    }
    assert reserved <= set(rules[:first_dynamic])
    # No no-resolve on the IP supplement: unknown domains may resolve for it.
    providers = config["rule-providers"]
    assert {k: v["behavior"] for k, v in providers.items()} == {
        "foreign-domain": "domain", "cn-domain": "domain", "cn-ip": "ipcidr",
    }
    # Forward-only foreign set (#34): Loyalsoldier proxy.txt, no !cn complement.
    assert providers["foreign-domain"]["url"] == (
        "https://raw.githubusercontent.com/Loyalsoldier/clash-rules/release/proxy.txt"
    )
    assert all(v["url"].startswith("https://") for v in providers.values())
    assert all(v["proxy"] == "PROXY" for v in providers.values())
    groups = {g["name"]: g for g in config["proxy-groups"]}
    purpose = ("AI", "STREAMING", "SOCIAL", "DEV", "GAME")
    assert set(groups) == (
        {"PROXY", "AUTO"} | set(purpose) | {f"{name}-AUTO" for name in purpose}
    )
    assert "DIRECT" not in groups["PROXY"]["proxies"]
    for name in purpose:
        group = groups[name]
        assert group["type"] == "select"
        assert group["proxies"][0] == f"{name}-AUTO"
        auto = groups[f"{name}-AUTO"]
        assert auto["type"] == "url-test"
        assert auto["url"] == "https://www.gstatic.com/generate_204"
        # A purpose group holds its own auto subgroup plus device nodes only;
        # no other purpose group (or PROXY/AUTO) may leak in.
        assert not (set(group["proxies"]) & (set(groups) - {name, f"{name}-AUTO"}))
    assert not (set(groups["AI"]["proxies"]) & {"STREAMING", "SOCIAL", "DEV", "GAME"})


def test_geo_template_generates_one_mihomo_version(session):
    client, csrf = session
    sr = source_with_nodes(client, csrf, )
    mh = source_with_nodes(client, csrf, name="synthetic-mihomo", uris=[SYNTH_NODE_URI_3])
    report = validate_doc(client, csrf, template()).json()["data"]
    assert report["valid"], report
    capability_diagnostics = [
        diagnostic for diagnostic in report["diagnostics"]
        if diagnostic["code"].startswith("CAPABILITY_")
    ]
    assert capability_diagnostics
    assert all(item.get("target") == "singbox" for item in capability_diagnostics)
    saved = save_doc(client, csrf, 1, template())
    assert saved.status_code == 200, saved.text
    response = post_gen(client, csrf, gen_body([sr, mh], policy_revision=2))
    assert response.status_code == 202, response.text
    task = wait_task(client, response.json()["data"]["id"])
    assert task["state"] == "succeeded", task
    version = get_version(client, task["version_id"])
    assert "devices" not in version
    assert set(version["targets"]) == {"mihomo"}
    assert version["targets"]["mihomo"]["state"] == "succeeded"
    assert {a["kind"] for a in version["artifacts"]} == {"mihomo_yaml"}
    artifact = version["artifacts"][0]
    assert version["targets"]["mihomo"]["artifact_ids"] == [artifact["id"]]


def test_all_devices_require_valid_config_output_sources(session):
    client, csrf = session
    source_with_nodes(client, csrf, )
    draft = template()
    for source in draft["rule_sources"]:
        del source["mihomo_url"]
    saved = save_doc(client, csrf, 1, draft)
    assert saved.status_code == 422, saved.text


def test_fresh_install_uses_shipped_smart_default():
    from proxy_converter.core.policy_seed import default_policy_document
    assert default_policy_document() == template()
    changed = default_policy_document()
    changed["groups"].clear()
    assert default_policy_document()["groups"]


def test_personal_layer_is_separate_and_lands_before_opaque_rules():
    from conftest import personal_rules

    base = base_template()
    composed = template()
    personal = personal_rules()
    base_keys = {(r["type"], r.get("value")) for r in base["ordered_rules"]}
    assert not any((r["type"], r.get("value")) in base_keys for r in personal), (
        "the fixed template still hardcodes personal rules"
    )
    assert len(composed["ordered_rules"]) == len(base["ordered_rules"]) + len(personal)
    # Same splice point as the editor: right after the private preamble and
    # ahead of every family rule, which is what the rule-order validator wants.
    keys = [(r["type"], r.get("value")) for r in composed["ordered_rules"]]
    personal_keys = [(r["type"], r.get("value")) for r in personal]
    start = keys.index(personal_keys[0])
    assert keys[start:start + len(personal_keys)] == personal_keys
    assert all(r["type"] not in {"rule_set", "match"}
               for r in composed["ordered_rules"][:start])
    # Applying twice must not duplicate the layer.
    assert compose_personal(composed) == composed



def test_client_default_does_not_force_proxy_dns():
    from proxy_converter.core.policy import build_plan
    from proxy_converter.adapters.mihomo import _dns_section
    document = template()
    document["dns_intent"]["proxy_resolution"] = "client_default"
    dns = _dns_section(build_plan(document))
    assert dns["respect-rules"] is False
    assert all("#PROXY" not in r for r in dns["nameserver"])

def test_dns_preview_matches_backend_for_shipped_and_edited_policies(tmp_path):
    """The editor preview must track real adapter semantics, including edits."""
    import copy
    import subprocess
    from proxy_converter.core.policy import build_plan
    from proxy_converter.adapters.mihomo import _dns_section

    documents = [json.loads(path.read_text("utf-8")) for path in
                 (REPO_ROOT / "desktop/src/features/policy/templates").glob("acl4ssr-*.json")]
    documents.insert(0, base_template())
    direct = copy.deepcopy(template())
    direct["dns_intent"]["proxy_resolution"] = "client_default"
    documents.append(direct)
    empty = copy.deepcopy(template())
    empty["dns_intent"]["private_domains"] = []
    empty["dns_intent"]["default_resolvers"] = []
    documents.append(empty)
    custom = copy.deepcopy(template())
    custom["groups"][0]["name"] = "MY_PROXY"
    for rule in custom["ordered_rules"]:
        if rule["target"] == "PROXY":
            rule["target"] = "MY_PROXY"
    custom["dns_intent"]["default_resolvers"].append("https://8.8.4.4/dns-query#DIRECT")
    documents.append(custom)
    script = r'''
const fs = require('node:fs');
const ts = require(process.cwd() + '/desktop/node_modules/typescript');
const source = fs.readFileSync('desktop/src/features/policy/dnsPreview.ts', 'utf8');
const output = ts.transpileModule(source, {compilerOptions:{module:ts.ModuleKind.CommonJS,target:ts.ScriptTarget.ES2022}}).outputText;
const mod = {exports:{}};
new Function('module','exports',output)(mod,mod.exports);
const docs = JSON.parse(fs.readFileSync(0,'utf8'));
process.stdout.write(JSON.stringify(docs.map(mod.exports.dnsPreview)));
'''
    script_path = tmp_path / "preview.cjs"
    script_path.write_text(script, encoding="utf-8")
    result = subprocess.run(["node", str(script_path)], cwd=REPO_ROOT, input=json.dumps(documents),
                            text=True, capture_output=True, check=True)
    assert json.loads(result.stdout) == [_dns_section(build_plan(doc)) for doc in documents]

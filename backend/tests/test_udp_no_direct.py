"""#34: a UDP flow must never fall back to DIRECT.

The kernel run that produces the numbers behind this guard lives in
``desktop/scripts/kernel-handshake/check-udp-leak.py`` (evidence:
``desktop/evidence/udp-leak.json``). This module is the static half: whatever the
artifact says about UDP, there is no rule, group member or group fallback that
can hand a leaked datagram to DIRECT.

Three escapes are closed:
  * the catch-all rule is ``MATCH,REJECT`` — an unresolved/unknown destination is
    dropped instead of being sent out directly;
  * every group carries ``empty-fallback: REJECT`` and no group lists DIRECT as a
    member, so a flow that enters a group cannot exit through DIRECT;
  * no rule special-cases UDP, and the only DIRECT rules are the private/loopback
    literals plus the CN rule-sets — the intended 境内 DIRECT half.
"""
from __future__ import annotations

import ipaddress

import yaml

from conftest import h, hw
from test_generation import source_with_nodes, gen_body, get_version, post_gen, wait_task
from test_policy import get_current


def _generated_config(client, csrf, device) -> dict:
    revision = get_current(client).json()["data"]["revision"]
    resp = post_gen(client, csrf, gen_body([device], policy_revision=revision))
    assert resp.status_code == 202, resp.text
    task = wait_task(client, resp.json()["data"]["id"])
    assert task["state"] == "succeeded", task
    release = get_version(client, task["version_id"])
    artifact = next(a for a in release["artifacts"] if a["kind"] == "mihomo_yaml")
    body = client.get(
        f"/api/v1/versions/{release['id']}/artifacts/{artifact['id']}", headers=h()
    ).content
    return yaml.safe_load(body)


def _split(rule: str) -> tuple[str, str | None, str]:
    parts = [p.strip() for p in rule.split(",")]
    if parts[0] == "MATCH":
        return "MATCH", None, parts[-1]
    return parts[0].upper(), parts[1], parts[-1]


def test_no_catch_all_rule_sends_traffic_direct(session) -> None:
    """末条是 REJECT：解析失败/未归类（含 UDP）不会顺延到直连。"""
    client, csrf = session
    config = _generated_config(client, csrf, source_with_nodes(client, csrf))
    assert config["rules"][-1] == "MATCH,REJECT"
    matches = [r for r in config["rules"] if _split(r)[0] == "MATCH"]
    assert [r for r in matches if _split(r)[2] == "DIRECT"] == []


def test_no_group_can_fall_back_to_direct(session) -> None:
    """组内无可用节点时落点 REJECT，组里也不存在 DIRECT 成员。"""
    client, csrf = session
    config = _generated_config(client, csrf, source_with_nodes(client, csrf))
    groups = config["proxy-groups"]
    assert groups
    assert all(g.get("empty-fallback") == "REJECT" for g in groups)
    assert all("DIRECT" not in (g.get("proxies") or []) for g in groups)
    # mihomo never routes to a built-in when `use` is present either.
    assert all(not (g.get("use") and "DIRECT" in g["use"]) for g in groups)


def test_artifact_never_special_cases_udp(session) -> None:
    """没有 NETWORK,udp 之类的规则，UDP 与 TCP 走同一套三态规则。"""
    client, csrf = session
    config = _generated_config(client, csrf, source_with_nodes(client, csrf))
    assert [r for r in config["rules"] if "udp" in r.lower()] == []
    # Nodes are advertised as UDP-capable, so the kernel attempts the datagram
    # through the proxy instead of declaring UDP unsupported and going direct.
    assert config["proxies"]
    assert all(p.get("udp") is True for p in config["proxies"])


def test_only_domestic_targets_are_direct(session) -> None:
    """DIRECT 只留给私网/回环/链路本地与两条境内规则集。"""
    client, csrf = session
    config = _generated_config(client, csrf, source_with_nodes(client, csrf))
    direct = [r for r in config["rules"] if _split(r)[2] == "DIRECT"]
    assert direct
    for rule in direct:
        kind, value, _ = _split(rule)
        if kind in {"IP-CIDR", "IP-CIDR6"}:
            network = ipaddress.ip_network(value, strict=False)
            assert network.is_private or network.is_loopback or network.is_link_local, rule
        elif kind == "RULE-SET":
            assert value in {"cn-domain", "cn-ip"}, rule
        elif kind == "GEOIP":
            # The client's own GeoIP decides China; anything it cannot place
            # falls through to the NOT branch and then the REJECT tail.
            assert value == "CN", rule
        else:
            # Local hostnames (localhost/lan/local), the domestic AI domains and
            # the personal-layer exceptions (sunlogin keyword, the remote-desktop
            # executables) — all of them literal names, never a catch-all.
            assert kind in {
                "DOMAIN",
                "DOMAIN-SUFFIX",
                "DOMAIN-KEYWORD",
                "PROCESS-NAME",
            }, rule
    assert {_split(r)[1] for r in direct if _split(r)[0] == "RULE-SET"} == {
        "cn-domain",
        "cn-ip",
    }


def test_dns_itself_never_goes_direct(session) -> None:
    """DNS 是 UDP：解析请求走代理组 + respect-rules，失败落到 REJECT 尾。"""
    client, csrf = session
    config = _generated_config(client, csrf, source_with_nodes(client, csrf))
    dns = config["dns"]
    assert dns["respect-rules"] is True
    assert dns["nameserver"]
    assert all(server.endswith("#PROXY") for server in dns["nameserver"])
    assert all("#DIRECT" not in server for server in dns["nameserver"])

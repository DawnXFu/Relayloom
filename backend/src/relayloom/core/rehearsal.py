"""Pre-export scenario rehearsal (需求汇编 L62, issue #37).

The rehearsal walks the *rendered* mihomo artifact — the exact rule lines the
kernel will load — with first-match-wins semantics and reports, for a fixed
set of representative traffic scenarios, which rule would catch the traffic
and which exit it lands on. It reads the real product, never a parallel
model of it: the caller yaml-loads the rendered artifact and hands the dict
over.

Contract with the spec:

- static reports make no promises about dynamic rule-set content (L62): a
  RULE-SET line is recorded as an opaque decision point in the scenario's
  decision chain, never claimed as a hit;
- structurally wrong outcomes (proxy-intent traffic forced DIRECT, unknown
  ownership escaping the REJECT fallback, an empty group without the REJECT
  shell) are ``error`` and block the export;
- deviations caused by the user's own personal rules are ``warning``: the
  personal exception is a legitimate user choice (L56), not a defect;
- outcomes delivered only through dynamic rule-sets are ``ok``/``warning``
  with the decision chain spelled out.

Pure functions only: no I/O, no kernel, no network.
"""

from __future__ import annotations

import ipaddress
from typing import Any

_MESSAGE_LIMIT = 256
_REASON_LIMIT = 256
_RULE_TEXT_LIMIT = 120
_CHAIN_LIMIT = 5

_PERSONAL_LINE_HEADS = {
    "domain": "DOMAIN",
    "domain_suffix": "DOMAIN-SUFFIX",
    "domain_keyword": "DOMAIN-KEYWORD",
    "process_name": "PROCESS-NAME",
    "ip_cidr": "IP-CIDR",
    "ip_cidr6": "IP-CIDR6",
}

DIRECT = "DIRECT"
REJECT = "REJECT"

_SCENARIOS: tuple[dict[str, Any], ...] = (
    {
        "id": "ai-proxy",
        "label": "AI 站点",
        "host": "chatgpt.com",
        "kind": "proxy_intent",
        "want_group": "AI",
    },
    {
        "id": "academic-direct",
        "label": "学术站直连",
        "host": "cug.edu.cn",
        "kind": "direct_pref",
    },
    {
        "id": "feishu-direct",
        "label": "飞书直连",
        "host": "feishu.cn",
        "kind": "dynamic_direct_pref",
    },
    {
        "id": "sunlogin-direct",
        "label": "向日葵远控直连",
        "host": "sunlogin.oray.com",
        "kind": "direct_pref",
    },
    {
        "id": "steam-store",
        "label": "Steam 商店/社区",
        "host": "store.steampowered.com",
        "kind": "dynamic_proxy_pref",
    },
    {
        "id": "unknown-ip",
        "label": "未知归属 IP",
        "ip": "203.0.113.9",
        "kind": "reject_unknown",
    },
    {
        "id": "empty-groups",
        "label": "空组兜底",
        "kind": "empty_groups",
    },
)


def _clip(text: str, limit: int = _REASON_LIMIT) -> str:
    if len(text) <= limit:
        return text
    return text[: limit - 1] + "…"


def personal_rule_keys(items: list[dict[str, Any]] | None) -> set[tuple[str, str]]:
    """Normalize enabled personal rows to (rule head, value) keys.

    Mirrors what ``adapters.mihomo._rule_lines`` splices into the rendered
    rules, so a rendered rule line can be attributed to a personal row by
    exact key membership. Disabled rows never render, so they are skipped.
    """
    keys: set[tuple[str, str]] = set()
    for item in items or []:
        if not item.get("enabled"):
            continue
        head = _PERSONAL_LINE_HEADS.get(str(item.get("type") or ""))
        value = str(item.get("value") or "").strip()
        if head and value:
            keys.add((head, value))
    return keys


def _parse_rule(line: str) -> tuple[str, str | None, str, bool]:
    """Split ``TYPE,VALUE,TARGET[,no-resolve]`` / ``MATCH,TARGET``."""
    parts = str(line).split(",")
    rtype = parts[0].strip().upper()
    if rtype == "MATCH":
        return rtype, None, parts[1].strip(), False
    if rtype == "RULE-SET":
        return rtype, parts[1].strip(), parts[2].strip(), False
    no_resolve = parts[-1].strip().lower() == "no-resolve"
    target = parts[-2].strip() if no_resolve else parts[-1].strip()
    return rtype, parts[1].strip(), target, no_resolve


def _host_matches(rtype: str, value: str, host: str) -> bool:
    host = host.lower()
    value = value.lower()
    if rtype == "DOMAIN":
        return host == value
    if rtype == "DOMAIN-SUFFIX":
        return host == value or host.endswith("." + value)
    if rtype == "DOMAIN-KEYWORD":
        return value in host
    return False


def _ip_matches(rtype: str, value: str, ip: str) -> bool:
    try:
        addr = ipaddress.ip_address(ip)
        net = ipaddress.ip_network(value, strict=False)
    except ValueError:
        return False
    if rtype == "IP-CIDR" and addr.version == 4:
        return addr in net
    if rtype == "IP-CIDR6" and addr.version == 6:
        return addr in net
    return False


def _walk_rules(
    rules: list[str], scenario: dict[str, Any]
) -> tuple[dict[str, Any] | None, list[str]]:
    """First-match walk. Returns (matched, opaque decision chain).

    ``matched`` is ``None`` when the walk ran off the end of the rules; a
    MATCH row comes back with ``fallback=True``. RULE-SET rows are opaque:
    recorded in the chain, never treated as hits (L62).
    """
    opaque: list[str] = []
    for index, line in enumerate(rules, start=1):
        rtype, value, target, _ = _parse_rule(line)
        if rtype == "RULE-SET":
            opaque.append(f"{value}→{target}")
            continue
        hit = False
        if scenario.get("host") and rtype in (
            "DOMAIN",
            "DOMAIN-SUFFIX",
            "DOMAIN-KEYWORD",
        ):
            hit = _host_matches(rtype, str(value), scenario["host"])
        elif scenario.get("ip") and rtype in ("IP-CIDR", "IP-CIDR6"):
            hit = _ip_matches(rtype, str(value), scenario["ip"])
        if hit:
            return {
                "line": index,
                "text": str(line),
                "rtype": rtype,
                "value": value,
                "target": target,
                "fallback": False,
            }, opaque
        if rtype == "MATCH":
            return {
                "line": index,
                "text": str(line),
                "rtype": rtype,
                "value": None,
                "target": target,
                "fallback": True,
            }, opaque
    return None, opaque


def _resolve_exit(target: str, groups: list[dict[str, Any]]) -> dict[str, Any]:
    """Describe where ``target`` sends the flow."""
    if target in (DIRECT, REJECT):
        return {"exit": target}
    for group in groups:
        if group.get("name") == target:
            members = [str(m) for m in group.get("proxies") or []]
            info: dict[str, Any] = {
                "exit": target,
                "group_type": group.get("type"),
                "group_members": members,
            }
            if members == [REJECT]:
                info["empty_reject"] = True
            return info
    return {"exit": target, "missing_group": True}


def _origin_of(matched: dict[str, Any], keys: set[tuple[str, str]]) -> str:
    if matched["fallback"]:
        return "fallback"
    if (matched["rtype"], str(matched["value"])) in keys:
        return "personal"
    return "document"


def _chain(opaque: list[str]) -> str:
    if not opaque:
        return ""
    shown = opaque[:_CHAIN_LIMIT]
    suffix = "" if len(opaque) <= _CHAIN_LIMIT else f" …共{len(opaque)}个规则集"
    return "；决策链：" + " → ".join(shown) + suffix


def _row(
    scenario: dict[str, Any],
    verdict: str,
    reason: str,
    *,
    matched: dict[str, Any] | None = None,
    origin: str | None = None,
    exit_info: dict[str, Any] | None = None,
    opaque: list[str] | None = None,
) -> dict[str, Any]:
    row: dict[str, Any] = {
        "scenario": scenario["id"],
        "label": scenario["label"],
        "input": scenario.get("host") or scenario.get("ip") or "全部代理组",
        "verdict": verdict,
        "reason": _clip(reason),
    }
    if matched is not None:
        row["matched_line"] = matched["line"]
        row["matched_rule"] = _clip(matched["text"], _RULE_TEXT_LIMIT)
        if origin:
            row["matched_origin"] = origin
    if exit_info is not None:
        row["exit_target"] = exit_info["exit"]
        if exit_info.get("group_type") is not None:
            row["group_type"] = exit_info["group_type"]
        if exit_info.get("group_members") is not None:
            row["group_members"] = exit_info["group_members"]
    if opaque:
        row["opaque_rule_sets"] = list(opaque)
    return row


def _rehearse_traffic(
    scenario: dict[str, Any],
    rules: list[str],
    groups: list[dict[str, Any]],
    keys: set[tuple[str, str]],
) -> dict[str, Any]:
    matched, opaque = _walk_rules(rules, scenario)
    if matched is None:
        return _row(
            scenario,
            "error",
            "规则表走完也没有兜底行（缺少 MATCH），落点无法判定",
            exit_info={"exit": "未知"},
        )

    origin = _origin_of(matched, keys)
    exit_info = _resolve_exit(matched["target"], groups)
    exit_name = exit_info["exit"]
    line = f"第 {matched['line']} 行"

    if exit_info.get("missing_group"):
        return _row(
            scenario,
            "error",
            f"{line}命中后指向不存在的组 {matched['target']}，该配置无法被内核加载",
            matched=matched,
            origin=origin,
            exit_info=exit_info,
            opaque=opaque,
        )

    kind = scenario["kind"]
    chain = _chain(opaque)

    if kind == "proxy_intent":
        want = scenario["want_group"]
        if matched["fallback"]:
            if exit_name == DIRECT:
                return _row(
                    scenario,
                    "error",
                    f"未命中任何规则，兜底为直连：代理意图流量不得直连{chain}",
                    matched=matched,
                    origin=origin,
                    exit_info=exit_info,
                    opaque=opaque,
                )
            if exit_name == REJECT:
                return _row(
                    scenario,
                    "error",
                    f"未命中任何规则，兜底 REJECT：代理意图流量被丢弃{chain}",
                    matched=matched,
                    origin=origin,
                    exit_info=exit_info,
                    opaque=opaque,
                )
            note = (
                f"（建议补一条字面规则，别依赖兜底）"
                if exit_name == want
                else f"而非期望的 {want} 组"
            )
            return _row(
                scenario,
                "warning",
                f"未命中字面规则，靠兜底进入 {exit_name} 组{note}{chain}",
                matched=matched,
                origin=origin,
                exit_info=exit_info,
                opaque=opaque,
            )
        if exit_name in (DIRECT, REJECT):
            who = "个人例外" if origin == "personal" else "文档规则"
            verdict = "warning" if origin == "personal" else "error"
            return _row(
                scenario,
                verdict,
                f"{who}第 {matched['line']} 行把 AI 站点改为{exit_name}：代理意图流量不应{exit_name}",
                matched=matched,
                origin=origin,
                exit_info=exit_info,
                opaque=opaque,
            )
        if exit_name == want:
            return _row(
                scenario,
                "ok",
                f"{line}命中，进入 {want} 组",
                matched=matched,
                origin=origin,
                exit_info=exit_info,
                opaque=opaque,
            )
        return _row(
            scenario,
            "warning",
            f"{line}命中，进入 {exit_name} 组而非期望的 {want} 组（AI 独立成组）",
            matched=matched,
            origin=origin,
            exit_info=exit_info,
            opaque=opaque,
        )

    if kind in ("direct_pref", "dynamic_direct_pref"):
        if matched["fallback"]:
            if exit_name == REJECT:
                return _row(
                    scenario,
                    "ok",
                    f"未命中字面规则；运行时由动态规则集决定，全程不命中则按兜底 REJECT 拒绝，不会误直连{chain}",
                    matched=matched,
                    origin=origin,
                    exit_info=exit_info,
                    opaque=opaque,
                )
            if exit_name == DIRECT:
                return _row(
                    scenario,
                    "error",
                    f"未命中字面规则且兜底为直连：归属无法识别的流量会直连（规格要求 REJECT）{chain}",
                    matched=matched,
                    origin=origin,
                    exit_info=exit_info,
                    opaque=opaque,
                )
            return _row(
                scenario,
                "error",
                f"未命中字面规则，兜底进入 {exit_name} 组：未识别流量会走代理而非被拒绝{chain}",
                matched=matched,
                origin=origin,
                exit_info=exit_info,
                opaque=opaque,
            )
        if exit_name == DIRECT:
            note = "（个人例外指定直连）" if origin == "personal" else ""
            return _row(
                scenario,
                "ok",
                f"{line}命中直连{note}",
                matched=matched,
                origin=origin,
                exit_info=exit_info,
                opaque=opaque,
            )
        if exit_name == REJECT:
            verdict = "warning" if origin == "personal" else "error"
            who = "个人例外" if origin == "personal" else "文档规则"
            return _row(
                scenario,
                verdict,
                f"{who}第 {matched['line']} 行把该站点改为 REJECT，预期直连",
                matched=matched,
                origin=origin,
                exit_info=exit_info,
                opaque=opaque,
            )
        return _row(
            scenario,
            "warning",
            f"预期直连，但{line}命中后进入 {exit_name} 组",
            matched=matched,
            origin=origin,
            exit_info=exit_info,
            opaque=opaque,
        )

    if kind == "dynamic_proxy_pref":
        if matched["fallback"]:
            if exit_name == REJECT:
                return _row(
                    scenario,
                    "ok",
                    f"未命中字面规则；落点由动态规则集决定（命中即代理），全程不命中则兜底 REJECT{chain}",
                    matched=matched,
                    origin=origin,
                    exit_info=exit_info,
                    opaque=opaque,
                )
            if exit_name == DIRECT:
                return _row(
                    scenario,
                    "error",
                    f"未命中字面规则且兜底为直连：代理预期流量落直连{chain}",
                    matched=matched,
                    origin=origin,
                    exit_info=exit_info,
                    opaque=opaque,
                )
            return _row(
                scenario,
                "ok",
                f"未命中字面规则，靠兜底进入 {exit_name} 组（基线期望游戏组，具体分组待迁移清单确认）{chain}",
                matched=matched,
                origin=origin,
                exit_info=exit_info,
                opaque=opaque,
            )
        if exit_name == DIRECT:
            verdict = "warning" if origin == "personal" else "error"
            who = "个人例外" if origin == "personal" else "文档规则"
            return _row(
                scenario,
                verdict,
                f"{who}第 {matched['line']} 行把 Steam 改为直连，与代理预期冲突",
                matched=matched,
                origin=origin,
                exit_info=exit_info,
                opaque=opaque,
            )
        if exit_name == REJECT:
            verdict = "warning" if origin == "personal" else "error"
            who = "个人例外" if origin == "personal" else "文档规则"
            return _row(
                scenario,
                verdict,
                f"{who}第 {matched['line']} 行把 Steam 改为 REJECT，与代理预期冲突",
                matched=matched,
                origin=origin,
                exit_info=exit_info,
                opaque=opaque,
            )
        note = (
            ""
            if exit_name == "GAME"
            else "（基线期望游戏组，具体分组待迁移清单确认）"
        )
        return _row(
            scenario,
            "ok",
            f"{line}命中，进入 {exit_name} 组{note}",
            matched=matched,
            origin=origin,
            exit_info=exit_info,
            opaque=opaque,
        )

    # kind == "reject_unknown"
    if matched["fallback"]:
        if exit_name == REJECT:
            return _row(
                scenario,
                "ok",
                f"无字面规则命中未知归属 IP，按兜底 REJECT 拒绝；运行时若动态规则集命中则按其分流，静态检查不断言其结果{chain}",
                matched=matched,
                origin=origin,
                exit_info=exit_info,
                opaque=opaque,
            )
        if exit_name == DIRECT:
            return _row(
                scenario,
                "error",
                f"兜底为直连：未知归属 IP 不会被拒绝（规格：归属无法识别一律 REJECT）",
                matched=matched,
                origin=origin,
                exit_info=exit_info,
                opaque=opaque,
            )
        return _row(
            scenario,
            "error",
            f"兜底进入 {exit_name} 组：未知归属 IP 会走代理而非被拒绝",
            matched=matched,
            origin=origin,
            exit_info=exit_info,
            opaque=opaque,
        )
    if exit_name == REJECT:
        # An explicit literal that rejects a reserved/unallocated block is the
        # same outcome as the fallback, just earlier: the requirement is that
        # unknown ownership never reaches DIRECT or a proxy group.
        return _row(
            scenario,
            "ok",
            f"第 {matched['line']} 行用字面 REJECT 提前拒绝未知归属 IP（与兜底同效）{chain}",
            matched=matched,
            origin=origin,
            exit_info=exit_info,
            opaque=opaque,
        )
    verdict = "warning" if origin == "personal" else "error"
    who = "个人例外" if origin == "personal" else "字面规则"
    return _row(
        scenario,
        verdict,
        f"{who}第 {matched['line']} 行捕获了未知归属 IP：未识别归属会绕过 REJECT 兜底被直接分流",
        matched=matched,
        origin=origin,
        exit_info=exit_info,
        opaque=opaque,
    )


def _rehearse_empty_groups(groups: list[dict[str, Any]]) -> dict[str, Any]:
    scenario = next(sc for sc in _SCENARIOS if sc["id"] == "empty-groups")
    shells: list[str] = []
    broken: list[str] = []
    for group in groups:
        name = str(group.get("name") or "?")
        members = [str(m) for m in group.get("proxies") or []]
        if members == [REJECT]:
            shells.append(name)
        elif not members and not group.get("use"):
            broken.append(name)
    if broken:
        return _row(
            scenario,
            "error",
            f"组 {', '.join(broken[:4])} 没有任何成员也没有 REJECT 兜底，内核将拒绝加载该配置",
            exit_info={"exit": "REJECT"},
        )
    if shells:
        return _row(
            scenario,
            "ok",
            f"{len(groups)} 个代理组中 {len(shells)} 个当前为空（{', '.join(shells[:4])}），已按内置 REJECT 兜底，不会误直连",
            exit_info={"exit": "REJECT"},
        )
    return _row(
        scenario,
        "ok",
        f"{len(groups)} 个代理组均声明了成员或订阅来源；静态预演不判断节点可用性，也不证明全部掉线时会命中 REJECT",
        exit_info={"exit": "REJECT"},
    )


def rehearse(config: dict[str, Any], personal_keys: set[tuple[str, str]]) -> dict[str, Any]:
    """Run every representative scenario against a rendered mihomo config."""
    rules = [str(line) for line in config.get("rules") or []]
    groups = [dict(group) for group in config.get("proxy-groups") or []]
    scenarios = [
        _rehearse_empty_groups(groups)
        if sc["kind"] == "empty_groups"
        else _rehearse_traffic(sc, rules, groups, keys=personal_keys)
        for sc in _SCENARIOS
    ]
    return {
        "scenarios": scenarios,
        "error_count": sum(1 for s in scenarios if s["verdict"] == "error"),
        "warning_count": sum(1 for s in scenarios if s["verdict"] == "warning"),
    }


def rehearsal_failure_message(result: dict[str, Any]) -> str | None:
    """One actionable line for the first failing scenario, else None."""
    for row in result.get("scenarios") or []:
        if row.get("verdict") == "error":
            return f"场景「{row['label']}」预演失败：{row['reason']}"
    return None


__all__ = [
    "personal_rule_keys",
    "rehearse",
    "rehearsal_failure_message",
]

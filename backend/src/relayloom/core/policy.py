"""Shared policy core (L4): semantic validator and the adapter-facing
public plan.

The policy document is the single business source of truth; this module is
pure computation — no HTTP, disk or client output syntax. The public plan
(`PublicPlan`) is what the future mihomo / Shadowrocket adapters consume.

Routing invariants retained by the shared policy model:

- user-added private literals (localhost + RFC1918/loopback/link-local and
  IPv6 ULA/link-local) route DIRECT ahead of remote rule sets;
- user-added Gemini/AI-Studio host literals route AI ahead of the opaque
  ``google`` rule set — generalised to ``AI_HOSTS`` ordering;
- ``AI`` group is proxy-only in intent (members AUTO/REJECT); Steam keeps
  proxy-first ordering; ``time.*.com``-style wildcard private DNS names are
  kept verbatim.
"""

from __future__ import annotations

import ipaddress
import re
from dataclasses import dataclass, field
from typing import Any, Iterable

from ..shared.capabilities import TARGET_RULES, output_formats

# ---------------------------------------------------------------------------
# vocabulary

#: Targets that exist without any user-defined group.
BUILTIN_TARGETS = frozenset({"DIRECT", "REJECT", "REJECT-DROP", "PASS"})

#: Symbolic member standing for nodes from the configuration's source set.
SOURCE_NODES = "source_nodes"

#: Names a user-defined group may not take.
RESERVED_GROUP_NAMES = BUILTIN_TARGETS | {SOURCE_NODES}

#: Literal rules that resolve within these prefixes are "private" traffic and
#: must route DIRECT ahead of opaque rule sets in user-modified policies.
PRIVATE_NETWORKS = tuple(
    ipaddress.ip_network(p)
    for p in (
        "127.0.0.0/8",
        "10.0.0.0/8",
        "172.16.0.0/12",
        "192.168.0.0/16",
        "169.254.0.0/16",
        "100.64.0.0/10",
        "198.18.0.0/15",
        "::1/128",
        "fc00::/7",
        "fe80::/10",
    )
)
PRIVATE_HOSTS = frozenset({"localhost", "localhost."})

#: Hosts that a literal ``domain``/``domain_suffix`` rule selects for a
#: dedicated AI group. They must be ordered before any opaque rule set or the
#: final match, because e.g. ``gemini.google.com`` would otherwise be
#: swallowed by the Google/China rule sets.
CHINA_AI_HOSTS = frozenset(
    {
        "deepseek.com", "doubao.com", "doubao.cn", "kimi.com", "qianwen.com",
        "tongyi.aliyun.com", "yuanbao.tencent.com", "hunyuan.tencent.com",
        "yiyan.baidu.com", "chatglm.cn", "bigmodel.cn", "xinghuo.xfyun.cn",
        "ying.baichuan-ai.com", "ai.360.com", "coze.cn", "metaso.cn",
        "bot.n.cn", "hailuoai.com", "vidu.cn", "klingai.com",
        "klingai.kuaishou.com", "jimeng.jianying.com",
    }
)
AI_HOSTS = frozenset(
    {
        "chatgpt.com", "openai.com", "oaistatic.com", "oaiusercontent.com",
        "claude.ai", "anthropic.com", "grok.com", "x.ai",
        "gemini.google.com", "aistudio.google.com",
        "generativelanguage.googleapis.com",
    }
)

#: Preamble rule sets by construction disjoint from service domains; AI
#: literals may sit after them (private/reject before the AI literal block).
PREAMBLE_SOURCE_IDS = frozenset({"lan", "private", "reject"})

IP_RULE_TYPES = frozenset({"ip_cidr", "ip_cidr6"})

#: ``geoip`` payloads are a country code, optionally negated with ``!`` to mean
#: "any region the client can identify, except this one". The kernel renders
#: the negated form as ``NOT,((GEOIP,XX))``; unallocated space never matches.
_GEOIP_VALUE = re.compile(r"!?[A-Za-z]{2}")

#: Per-output-format rendering capability (static, per architecture §10.2:
#: unverified target behaviour is reported, never silently emulated). The
#: format set and per-format limits live in shared.capabilities.TARGET_RULES
#: — the single source shared by this validator and the adapters.

CHECK_NAMES = (
    "group-graph",
    "rule-order",
    "rule-sources",
    "dns-intent",
    "client-capability",
)


# ---------------------------------------------------------------------------
# public plan — the internal model both output adapters consume


@dataclass(frozen=True)
class PlanGroup:
    """Compiled group: ordered member refs + resolved default choice."""

    name: str
    type: str  # "select" | "url_test"
    members: tuple[str, ...]
    default_member: str | None
    test_url: str | None
    interval_seconds: int | None
    tolerance: int | None = None
    timeout: int | None = None
    max_failed_times: int | None = None


@dataclass(frozen=True)
class PlanRule:
    """Compiled rule; ``order`` is the document index; ``target`` names a
    built-in or a PlanGroup; ``source_id`` links rule_set rules to PlanSource."""

    order: int
    type: str  # domain|domain_suffix|domain_keyword|process_name|ip_cidr|ip_cidr6|rule_set|match
    value: str | None
    target: str
    source_id: str | None
    no_resolve: bool


@dataclass(frozen=True)
class PlanSource:
    id: str
    behavior: str
    mihomo_url: str | None
    shadowrocket_url: str | None
    singbox_url: str | None
    update_seconds: int
    source_ref: str


@dataclass(frozen=True)
class DnsPlan:
    default_resolvers: tuple[str, ...]
    private_domains: tuple[str, ...]
    proxy_resolution: str
    ipv6: bool


@dataclass(frozen=True)
class PublicPlan:
    """Canonical compiled policy. Never contains credentials or node URIs —
    the source-node placeholder stays symbolic until output generation binds it."""

    version: str
    groups: tuple[PlanGroup, ...]
    rules: tuple[PlanRule, ...]
    dns: DnsPlan
    sources: tuple[PlanSource, ...]
    warnings: tuple[dict[str, Any], ...] = field(default=())


def build_plan(document: dict[str, Any]) -> PublicPlan:
    """Compile a *validated* document into the adapter-facing plan.

    Groups keep declaration order; rule targets are names (built-ins or
    group names); rule_set values are linked to their source id.
    """
    sources = {s["id"]: s for s in document.get("rule_sources", [])}
    groups = tuple(
        PlanGroup(
            name=g["name"],
            type=g["type"],
            members=tuple(g.get("members", [])),
            default_member=g.get("default_member"),
            test_url=g.get("test_url"),
            interval_seconds=g.get("interval_seconds"),
            tolerance=g.get("tolerance"),
            timeout=g.get("timeout"),
            max_failed_times=g.get("max_failed_times"),
        )
        for g in document.get("groups", [])
    )
    rules = tuple(
        PlanRule(
            order=i,
            type=r["type"],
            value=r.get("value"),
            target=r["target"],
            source_id=(
                r.get("value") if r["type"] == "rule_set" and r.get("value") in sources else None
            ),
            no_resolve=bool(r.get("no_resolve")),
        )
        for i, r in enumerate(document.get("ordered_rules", []))
    )
    dns = document["dns_intent"]
    return PublicPlan(
        version=document["version"],
        groups=groups,
        rules=rules,
        dns=DnsPlan(
            default_resolvers=tuple(dns["default_resolvers"]),
            private_domains=tuple(dns["private_domains"]),
            proxy_resolution=dns["proxy_resolution"],
            ipv6=bool(dns["ipv6"]),
        ),
        sources=tuple(
            PlanSource(
                id=s["id"],
                behavior=s["behavior"],
                mihomo_url=s.get("mihomo_url"),
                shadowrocket_url=s.get("shadowrocket_url"),
                singbox_url=s.get("singbox_url"),
                update_seconds=s["update_seconds"],
                source_ref=s["source_ref"],
            )
            for s in document.get("rule_sources", [])
        ),
        warnings=(),
    )



# ---------------------------------------------------------------------------
# validation


def _d(
    code: str,
    message: str,
    *,
    field: str | None = None,
    line: int | None = None,
    severity: str = "error",
    target: str | None = None,
) -> dict[str, Any]:
    diag: dict[str, Any] = {"code": code, "message": message, "severity": severity}
    if field is not None:
        diag["field"] = field[:80]
    if line is not None:
        diag["line"] = line
    if target is not None:
        diag["target"] = target
    return diag


def _is_private_literal(rule: dict[str, Any]) -> bool:
    value = rule.get("value") or ""
    if rule["type"] in ("domain", "domain_suffix"):
        return value.lower().rstrip(".") in PRIVATE_HOSTS
    if rule["type"] in IP_RULE_TYPES:
        try:
            net = ipaddress.ip_network(value, strict=False)
        except ValueError:
            return False
        return any(
            net.version == p.version and net.subnet_of(p)
            for p in PRIVATE_NETWORKS
        )
    return False


def _is_ai_literal(rule: dict[str, Any]) -> bool:
    if rule["type"] not in ("domain", "domain_suffix"):
        return False
    value = (rule.get("value") or "").lower().rstrip(".")
    return value in CHINA_AI_HOSTS or value in AI_HOSTS


def _domain_wellformed(value: str) -> bool:
    """Domain / wildcard-label strings; no scheme, path, creds or spaces."""
    if not value or len(value) > 256:
        return False
    for bad in ("://", "/", "@", " ", ":", "\\"):
        if bad in value:
            return False
    labels = value.rstrip(".").split(".")
    if not all(labels):
        return False
    return all(
        lab == "*" or lab.replace("-", "").replace("_", "").isalnum()
        for lab in labels
    )


def _suffix_shadows(suffix: str, literal: str, literal_type: str) -> bool:
    """True when ``domain_suffix``/``domain`` value ``suffix`` matches
    ``literal`` (label-boundary aware)."""
    suffix = suffix.lower().rstrip(".").lstrip(".")
    literal = literal.lower().rstrip(".")
    if not suffix or not literal:
        return False
    if literal_type == "domain":
        return literal == suffix or literal.endswith("." + suffix)
    # domain_suffix vs domain_suffix: covered-by relation
    return literal == suffix or literal.endswith("." + suffix)


def validate_policy(
    document: dict[str, Any],
    in_use_formats: Iterable[str] = (),
) -> dict[str, Any]:
    """Semantic validation of a policy document.

    Returns ``{"valid": bool, "diagnostics": [...], "checks": [...]}``;
    never raises for business defects. ``in_use_formats`` holds the enabled output
    formats — capability failures are errors for those
    formats and warnings otherwise.
    """
    diagnostics: list[dict[str, Any]] = []
    in_use = {f for f in in_use_formats if f in TARGET_RULES}

    groups = document.get("groups", [])
    rules = document.get("ordered_rules", [])
    sources = document.get("rule_sources", [])
    dns = document.get("dns_intent", {})

    # -- group graph --------------------------------------------------------
    group_names: set[str] = set()
    for i, g in enumerate(groups):
        field_prefix = f"groups.{i}"
        name = g["name"]
        if name in RESERVED_GROUP_NAMES:
            diagnostics.append(
                _d("GROUP_NAME_RESERVED",
                   "Group name collides with a built-in target or the "
                   "source-node placeholder.",
                   field=f"{field_prefix}.name")
            )
        if name in group_names:
            diagnostics.append(
                _d("GROUP_NAME_DUPLICATED",
                   "Group name is not unique.", field=f"{field_prefix}.name")
            )
        group_names.add(name)

    member_edges: dict[str, list[str]] = {}
    for i, g in enumerate(groups):
        field_prefix = f"groups.{i}"
        name = g["name"]
        members = g.get("members") or []
        member_edges[name] = [
            m for m in members if m not in BUILTIN_TARGETS and m != SOURCE_NODES
        ]
        for j, m in enumerate(members):
            if m in BUILTIN_TARGETS or m == SOURCE_NODES:
                continue
            if m not in group_names:
                diagnostics.append(
                    _d("GROUP_MEMBER_DANGLING",
                       "Group member is neither a built-in, a declared group "
                       "nor the source-node placeholder.",
                       field=f"{field_prefix}.members.{j}")
                )
        if not members:
            # #34: an empty group is renderable — the adapter lands it on the
            # built-in REJECT instead of DIRECT — but it still swallows every
            # flow routed to it, so it stays a warning the user must see.
            diagnostics.append(
                _d("GROUP_EMPTY",
                   "Group has no members; traffic routed to it is rejected "
                   "(never sent DIRECT).",
                   field=f"{field_prefix}.members",
                   severity="warning")
            )
        default = g.get("default_member")
        if g["type"] == "select":
            if default is not None and default not in members:
                diagnostics.append(
                    _d("GROUP_DEFAULT_MISSING",
                       "default_member must be one of the group members.",
                       field=f"{field_prefix}.default_member")
                )
            ignored = [
                key
                for key in ("test_url", "interval_seconds", "tolerance", "timeout", "max_failed_times")
                if g.get(key) is not None
            ]
            if ignored:
                diagnostics.append(
                    _d("GROUP_FIELD_IGNORED",
                       f"{', '.join(ignored)} only apply to url_test "
                       "groups and will be ignored.",
                       field=field_prefix, severity="warning")
                )
        else:  # url_test
            if g.get("test_url") is None:
                diagnostics.append(
                    _d("URL_TEST_REQUIRES_URL",
                       "url_test group requires test_url.",
                       field=f"{field_prefix}.test_url")
                )
            if default is not None:
                diagnostics.append(
                    _d("GROUP_FIELD_IGNORED",
                       "default_member does not apply to url_test groups and "
                       "will be ignored.",
                       field=f"{field_prefix}.default_member",
                       severity="warning")
                )

    # cycle detection on the group-member edges
    WHITE, GRAY, BLACK = 0, 1, 2
    color = {name: WHITE for name in group_names}
    stack: list[str] = []
    cycle_reported: set[frozenset[str]] = set()

    def _visit(node: str, source_field: str) -> None:
        color[node] = GRAY
        stack.append(node)
        for nxt in member_edges.get(node, []):
            if nxt not in color:
                continue
            if color[nxt] == GRAY:
                cycle = frozenset(stack[stack.index(nxt):])
                if cycle not in cycle_reported:
                    cycle_reported.add(cycle)
                    diagnostics.append(
                        _d("GROUP_CYCLE",
                           "Group members form a cycle; selection can never "
                           "resolve.",
                           field=source_field)
                    )
            elif color[nxt] == WHITE:
                _visit(nxt, source_field)
        stack.pop()
        color[node] = BLACK

    for name in group_names:
        if color[name] == WHITE:
            _visit(name, f"groups[{name}].members")

    # -- ordered rules --------------------------------------------------------
    source_ids = {s["id"] for s in sources}
    match_indices: list[int] = []
    first_opaque: int | None = None  # first rule_set or match
    # first rule_set outside the disjoint preamble sets (or the final match);
    # AI host literals must stay ahead of it or broad remote sets shadow them.
    first_service: int | None = None
    for i, r in enumerate(rules):
        if r["type"] == "match" and first_opaque is None:
            first_opaque = i
            first_service = i
            break
        if r["type"] == "rule_set":
            if first_opaque is None:
                first_opaque = i
            if first_service is None and r.get("value") not in PREAMBLE_SOURCE_IDS:
                first_service = i
    earlier_suffixes: set[str] = set()
    for i, r in enumerate(rules):
        field_prefix = f"ordered_rules.{i}"
        rtype = r["type"]
        target = r["target"]

        if target not in group_names and target not in BUILTIN_TARGETS:
            diagnostics.append(
                _d("RULE_TARGET_DANGLING",
                   "Rule target is neither a built-in nor a declared group.",
                   field=f"{field_prefix}.target", line=i + 1)
            )

        if r.get("no_resolve") and rtype not in IP_RULE_TYPES:
            diagnostics.append(
                _d("NO_RESOLVE_IGNORED",
                   "no_resolve only applies to ip_cidr/ip_cidr6 rules "
                   "and will be ignored.",
                   field=f"{field_prefix}.no_resolve", line=i + 1,
                   severity="warning")
            )

        if rtype == "match":
            match_indices.append(i)
            if r.get("value") is not None:
                diagnostics.append(
                    _d("RULE_VALUE_FORBIDDEN",
                       "The match rule takes no value.",
                       field=f"{field_prefix}.value", line=i + 1)
                )
        else:
            if not r.get("value"):
                diagnostics.append(
                    _d("RULE_VALUE_REQUIRED",
                       "This rule type requires a non-empty value.",
                       field=f"{field_prefix}.value", line=i + 1)
                )
            else:
                value = r["value"]
                if rtype in ("domain", "domain_suffix"):
                    if not _domain_wellformed(value):
                        diagnostics.append(
                            _d("RULE_VALUE_INVALID",
                               "Rule value must be a domain or "
                               "wildcard-label value, not a URL or free "
                               "text.",
                               field=f"{field_prefix}.value", line=i + 1)
                        )
                elif rtype in {"domain_keyword", "process_name"}:
                    if any(ord(c) < 32 or c == "," for c in value) or (
                        rtype == "domain_keyword" and any(c.isspace() or c in "/\\" for c in value)
                    ) or (rtype == "process_name" and any(c in "/\\" for c in value)):
                        diagnostics.append(_d("RULE_VALUE_INVALID",
                            "Keyword/process rule must be a single literal without separators or paths.",
                            field=f"{field_prefix}.value", line=i + 1))
                elif rtype == "geoip":
                    if not _GEOIP_VALUE.fullmatch(value):
                        diagnostics.append(
                            _d("RULE_VALUE_INVALID",
                               "geoip rule value must be a two-letter country "
                               "code, optionally prefixed with '!' to mean "
                               "'any identified region except this one'.",
                               field=f"{field_prefix}.value", line=i + 1)
                        )
                elif rtype in IP_RULE_TYPES:
                    try:
                        network = ipaddress.ip_network(value, strict=False)
                    except ValueError:
                        diagnostics.append(
                            _d("RULE_VALUE_INVALID",
                               "IP rule value must be a CIDR prefix such as "
                               "10.0.0.0/8 or ::1/128.",
                               field=f"{field_prefix}.value", line=i + 1)
                        )
                    else:
                        expected_version = 4 if rtype == "ip_cidr" else 6
                        if network.version != expected_version:
                            diagnostics.append(
                                _d("RULE_VALUE_INVALID",
                                   "ip_cidr takes IPv4 prefixes and "
                                   "ip_cidr6 takes IPv6 prefixes; the "
                                   "families cannot be mixed.",
                                   field=f"{field_prefix}.value",
                                   line=i + 1)
                            )
            if rtype == "rule_set" and r.get("value") not in source_ids:
                diagnostics.append(
                    _d("RULE_SOURCE_DANGLING",
                       "rule_set references a rule source id that is not "
                       "declared in rule_sources.",
                       field=f"{field_prefix}.value", line=i + 1)
                )
            if _is_private_literal(r):
                if target != "DIRECT":
                    diagnostics.append(
                        _d("PRIVATE_RULE_TARGET",
                           "Private/local traffic must route DIRECT; "
                           "leaking it to a proxy exposes local addresses.",
                           field=f"{field_prefix}.target", line=i + 1)
                    )
                if first_opaque is not None and i > first_opaque:
                    diagnostics.append(
                        _d("PRIVATE_RULE_ORDER",
                           "Private literal rules must precede opaque "
                           "rule_set/match entries or they never match.",
                           field=field_prefix, line=i + 1)
                    )
            elif _is_ai_literal(r):
                if first_service is not None and i > first_service:
                    diagnostics.append(
                        _d("AI_RULE_ORDER",
                           "AI/Gemini host rules must precede non-preamble "
                           "rule_set/match entries or broader remote sets "
                           "(e.g. Google) shadow them.",
                           field=field_prefix, line=i + 1)
                    )

        # Suffix membership is O(domain labels), not a scan of every earlier
        # rule. Static presets contain thousands of explicit domain rules.
        if rtype in ("domain", "domain_suffix") and r.get("value"):
            value = r["value"].lower().rstrip(".")
            labels = value.split(".")
            if any(".".join(labels[j:]) in earlier_suffixes for j in range(len(labels))):
                diagnostics.append(_d("RULE_SHADOWED",
                    "Literal rule is shadowed by an earlier domain_suffix rule and can never match.",
                    field=field_prefix, line=i + 1))
            if rtype == "domain_suffix":
                suffix = value.lstrip(".")
                if suffix:
                    earlier_suffixes.add(suffix)

    if not match_indices:
        diagnostics.append(
            _d("MATCH_FINAL_REQUIRED",
               "ordered_rules must end with exactly one match rule.",
               field="ordered_rules")
        )
    else:
        if len(match_indices) > 1 or match_indices[-1] != len(rules) - 1:
            diagnostics.append(
                _d("MATCH_FINAL_REQUIRED",
                   "Exactly one match rule is required and it must be the "
                   "last entry.",
                   field=f"ordered_rules.{match_indices[-1]}",
                   line=match_indices[-1] + 1)
            )
        for i in range(match_indices[-1] + 1, len(rules)):
            diagnostics.append(
                _d("RULE_UNREACHABLE",
                   "Rule after the final match can never run.",
                   field=f"ordered_rules.{i}", line=i + 1)
            )

    # -- rule sources -----------------------------------------------------------
    seen_ids: set[str] = set()
    used_ids = {
        r.get("value") for r in rules
        if r["type"] == "rule_set" and r.get("value") in source_ids
    }
    for i, s in enumerate(sources):
        if s["id"] in seen_ids:
            diagnostics.append(
                _d("RULE_SOURCE_DUPLICATED",
                   "Rule source id is not unique.",
                   field=f"rule_sources.{i}.id")
            )
        seen_ids.add(s["id"])
        if s["id"] not in used_ids:
            diagnostics.append(
                _d("RULE_SOURCE_UNUSED",
                   "Rule source is declared but no rule_set rule uses it.",
                   field=f"rule_sources.{i}.id", severity="warning")
            )
        if all(s.get(key) is None for key in ("mihomo_url", "shadowrocket_url", "singbox_url")):
            diagnostics.append(
                _d("RULE_SOURCE_NO_URL",
                   "Rule source has no per-client URL; nothing can fetch it.",
                   field=f"rule_sources.{i}", severity="warning")
            )

    # -- dns intent --------------------------------------------------------
    resolvers = dns.get("default_resolvers", [])
    if not resolvers:
        diagnostics.append(
            _d("DNS_RESOLVERS_EMPTY",
               "default_resolvers is empty; clients would fall back to "
               "system DNS.",
               field="dns_intent.default_resolvers", severity="warning")
        )
    for i, domain in enumerate(dns.get("private_domains", [])):
        if not _domain_wellformed(domain):
            diagnostics.append(
                _d("DNS_DOMAIN_INVALID",
                   "private_domains entries must be domain or wildcard-label "
                   "strings, not URLs.",
                   field=f"dns_intent.private_domains.{i}")
            )

    # -- client capability ---------------------------------------------------
    # One diagnostic per (format, feature); unsupported → error for enabled
    # formats / warning otherwise; approximated → warning.
    used_sources = [s for s in sources if s["id"] in used_ids]
    has_private_dns = bool(dns.get("private_domains"))
    for family in output_formats():
        rules_meta = TARGET_RULES[family]
        if not rules_meta["policy_config"]:
            continue
        name = rules_meta["display_name"]
        severity = "error" if family in in_use else "warning"
        missing = [
            s["id"] for s in used_sources
            if s.get(rules_meta["rule_set_url"]) is None
        ]
        for sid in missing:
            diagnostics.append(
                _d("CAPABILITY_UNSUPPORTED",
                   f"Rule source has no {rules_meta['rule_set_label']}; this "
                   f"rule_set cannot be produced for {family}.",
                   field=f"rule_sources.{sid}",
                   severity=severity,
                   target=family)
            )
        if any(
            s.get(rules_meta["rule_set_url"]) is not None
            and s["behavior"] in rules_meta["approximated_behaviors"]
            for s in used_sources
        ):
            diagnostics.append(
                _d("CAPABILITY_LIMITED",
                   rules_meta["approximation_note"],
                   field="rule_sources",
                   severity="warning",
                   target=family)
            )
        if has_private_dns and not rules_meta["per_domain_nameserver"]:
            diagnostics.append(
                _d("CAPABILITY_LIMITED",
                   f"{name} cannot map private_domains onto a "
                   "per-domain nameserver policy; the intent is "
                   "approximated at render time.",
                   field="dns_intent.private_domains",
                   severity="warning",
                   target=family)
            )
        if (
            dns.get("proxy_resolution") == "client_supported_proxy"
            and not rules_meta["proxy_resolution_intent"]
        ):
            diagnostics.append(
                _d("CAPABILITY_LIMITED",
                   "Proxy-side DNS resolution support is unverified for "
                   f"{name}; the adapter falls back to client defaults.",
                   field="dns_intent.proxy_resolution",
                   severity="warning",
                   target=family)
            )

    valid = not any(d["severity"] == "error" for d in diagnostics)
    return {
        "valid": valid,
        "diagnostics": diagnostics,
        "checks": list(CHECK_NAMES),
    }

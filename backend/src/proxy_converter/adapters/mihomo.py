"""Mihomo (Clash.Meta-compatible) emitter — PublicPlan → YAML bytes.

The emitter is built around the canonical PublicPlan so the rule order, group
references and DNS intent are exactly the policy document the user saved —
not a second, drifting rules file.

``source_nodes`` is the only symbolic member left in the plan. Since issue #31
it expands to *every* enabled source: inline nodes become local proxies and
subscriptions become ``proxy-providers`` whose server-side URL the kernel
fetches at runtime (stable ``path``, ``interval`` refresh, software closed or
not). Each provider carries an ``override.additional-prefix`` built from a
sanitized source name so two airports with identically named nodes stay
distinguishable.
"""

from __future__ import annotations

import re
from typing import Any

import yaml

from ..core.nodes import ParsedNode
from ..core.policy import SOURCE_NODES, PublicPlan
from ..core.regions import region_filter
from .common import expand_members
from .models import ArtifactFailure

_SAFE_TARGET_TYPES = {"select": "select", "url_test": "url-test"}

# The only built-in that may stand in for a node set. Traffic routed into a
# group that has no node must be dropped by the kernel — never handed to
# DIRECT, which would silently expose the request.
_EMPTY_LANDING = "REJECT"

# Clash Verge replaces this with its own ``verge_mixed_port`` on import, so the
# value advertised here must match that setting. When they disagreed (7890 here,
# 7897 live) the generated file pointed clients at a port nothing listened on.
_MIXED_PORT = 7897


def mihomo_proxy(name: str, node: ParsedNode) -> dict[str, Any]:
    """Clash-style proxy dict for one accepted VLESS node (TLS/REALITY)."""
    proxy: dict[str, Any] = {
        "name": name,
        "type": "vless",
        "server": node.host,
        "port": node.port,
        "uuid": node.uuid,
        "network": node.network,
        "tls": True,
        "udp": True,
        "servername": node.sni,
        "client-fingerprint": node.fp or "chrome",
    }
    # TLS over TCP may carry Vision; every other accepted combination has no
    # flow at all, and an empty ``flow`` key is invalid for mihomo.
    if node.flow:
        proxy["flow"] = node.flow
    if node.security == "reality":
        reality: dict[str, Any] = {"public-key": node.pbk}
        if node.sid:
            reality["short-id"] = node.sid
        if node.spx:
            reality["spider-x"] = node.spx
        if node.support_x25519mlkem768:
            # Xray-core ≥26.9.8 servers reject a Client Hello without the
            # X25519-MLKEM768 share — emit the flag the node declared.
            reality["support-x25519mlkem768"] = True
        proxy["reality-opts"] = reality
    if node.network == "ws":
        ws: dict[str, Any] = {"path": node.path}
        if node.host_header:
            ws["headers"] = {"Host": node.host_header}
        proxy["ws-opts"] = ws
    if node.network == "grpc":
        proxy["grpc-opts"] = {"grpc-service-name": node.service_name}
    if node.alpn:
        proxy["alpn"] = list(node.alpn)
    if node.allow_insecure:
        proxy["skip-cert-verify"] = True
    return proxy


def _group_yaml(
    group, node_names: list[str], provider_ids: list[str]
) -> dict[str, Any]:
    members = expand_members(group.members, node_names)
    if group.type == "url_test" and _EMPTY_LANDING not in members:
        # #30: mihomo only competes over the member list, so a url-test group
        # whose candidates all fail keeps dialling a dead node. A leading
        # built-in REJECT gives the group an explicit losing candidate: healthy
        # nodes still win the speed test, a fully dead group drops the flow.
        # ``select`` groups keep the user's pinned choice as the first member.
        members = [_EMPTY_LANDING, *members]
    g: dict[str, Any] = {
        "name": group.name,
        "type": _SAFE_TARGET_TYPES[group.type],
        "proxies": members,
    }
    # ``use`` is the mihomo mechanism that pulls every node of a proxy-provider
    # into a group; it is how subscription nodes reach the user without the
    # software ever holding them.
    if provider_ids and SOURCE_NODES in group.members:
        g["use"] = list(provider_ids)
    if not members and not g.get("use"):
        # mihomo refuses a group with neither ``proxies`` nor ``use``, so the
        # empty set is expressed as a single built-in REJECT member. Routing
        # into this group therefore drops the flow instead of failing over to
        # DIRECT; ``empty-fallback`` covers the same case when a provider is
        # enabled but currently yields no usable node.
        g["proxies"] = [_EMPTY_LANDING]
    # Non-empty candidates that all fail must fail the connection, not leak it.
    g["empty-fallback"] = _EMPTY_LANDING
    if group.type == "url_test":
        if group.test_url:
            g["url"] = group.test_url
        if group.interval_seconds:
            g["interval"] = group.interval_seconds
        if group.tolerance is not None:
            g["tolerance"] = group.tolerance
        if group.timeout is not None:
            g["timeout"] = group.timeout
        if group.max_failed_times is not None:
            g["max-failed-times"] = group.max_failed_times
    return g


def _provider_yaml(source: dict[str, Any]) -> dict[str, Any]:
    path = f"./providers/{source['source_id']}.yaml"
    provider: dict[str, Any] = {
        "type": "http",
        "url": source["url"],
        # Stable path: the kernel re-fetches the URL on interval, so updates
        # keep arriving while the desktop app is closed.
        "path": path,
        "interval": 3600,
        "override": {"additional-prefix": source["prefix"]},
    }
    whitelist = region_filter(source.get("regions", []))
    if whitelist:
        provider["filter"] = whitelist
    excluded = [name for name in source.get("excluded", []) if name]
    if excluded:
        # Full-name match, not substring: excluding "HK" must not drop "HK-2".
        provider["exclude-filter"] = "^(?:{})$".format(
            "|".join(re.escape(name).replace("`", r"\x60") for name in excluded)
        )
    return provider


def _rule_lines(plan: PublicPlan) -> tuple[list[str], dict[str, dict[str, Any]]]:
    """Ordered mihomo rules + referenced rule-providers.

    A rule_set without a mihomo URL cannot keep routing semantics; the target
    fails rather than silently emitting a narrower rule surface.
    """
    sources = {s.id: s for s in plan.sources}
    rules: list[str] = []
    providers: dict[str, dict[str, Any]] = {}
    for rule in plan.rules:
        target = rule.target
        if rule.type == "domain":
            rules.append(f"DOMAIN,{rule.value},{target}")
        elif rule.type == "domain_suffix":
            rules.append(f"DOMAIN-SUFFIX,{rule.value},{target}")
        elif rule.type in {"domain_keyword", "process_name"}:
            head = "DOMAIN-KEYWORD" if rule.type == "domain_keyword" else "PROCESS-NAME"
            rules.append(f"{head},{rule.value},{target}")
        elif rule.type in ("ip_cidr", "ip_cidr6"):
            head = "IP-CIDR" if rule.type == "ip_cidr" else "IP-CIDR6"
            suffix = ",no-resolve" if rule.no_resolve else ""
            rules.append(f"{head},{rule.value},{target}{suffix}")
        elif rule.type == "geoip":
            country = (rule.value or "").strip().upper()
            if country.startswith("!"):
                # "identified as some region other than this one". The kernel
                # has no positive way to say that, so it stays a NOT rule: an
                # address the client's GeoIP database cannot place matches it
                # too, which is why the literal REJECT rules must come first.
                rules.append(f"NOT,((GEOIP,{country[1:]})),{target}")
            else:
                rules.append(f"GEOIP,{country},{target}")
        elif rule.type == "rule_set":
            source = sources.get(rule.value or "")
            if source is None:
                raise ArtifactFailure(
                    "POLICY_INVALID",
                    f"Rule references an unknown rule source.",
                )
            if not source.mihomo_url:
                raise ArtifactFailure(
                    "TARGET_UNSUPPORTED",
                    f"Rule source '{source.id}' has no mihomo URL; skipping it "
                    "would silently change routing order.",
                )
            providers[source.id] = {
                "type": "http",
                "behavior": source.behavior,
                "interval": source.update_seconds,
                "path": f"./ruleset/{source.id}.yaml",
                "url": source.mihomo_url,
            }
            rules.append(f"RULE-SET,{source.id},{target}")
        elif rule.type == "match":
            rules.append(f"MATCH,{target}")
        else:  # pragma: no cover - validate_policy seals the vocabulary
            raise ArtifactFailure(
                "POLICY_INVALID", f"Unsupported rule type '{rule.type}'."
            )
    return rules, providers


# Two independent domestic operators; literal addresses avoid bootstrap recursion.
_DOMESTIC_DOH = ("https://223.5.5.5/dns-query#DIRECT", "https://1.12.12.12/dns-query#DIRECT")


def _proxy_target(plan: PublicPlan) -> str | None:
    """The proxy group that carries proxy-intent traffic.

    The final ``match`` rule may now be REJECT (#34), so the outbound cannot be
    read off the last rule alone. Take the last rule whose target is a declared
    group: in the shipped policy that is ``foreign-domain -> PROXY``; in a
    user document ending in ``match -> <group>`` it is that match target.
    Only a group is acceptable — the value is
    used as a DNS ``#target`` and as the rule-provider bootstrap proxy.
    """
    groups = {g.name for g in plan.groups}
    for rule in reversed(plan.rules):
        if rule.target in groups:
            return rule.target
    return None


def _dns_section(plan: PublicPlan) -> dict[str, Any]:
    # DNS upstream transport is explicit: respect-rules alone could resolve a
    # DNS endpoint through the very IP rules waiting on that DNS request.
    proxy_target = (
        _proxy_target(plan)
        if plan.dns.proxy_resolution == "client_supported_proxy"
        else None
    )
    resolvers = [
        f"{url}#{proxy_target}" if proxy_target and "#" not in url else url
        for url in plan.dns.default_resolvers
    ]
    policy: dict[str, Any] = {}
    sources = {s.id: s for s in plan.sources}
    # Domain-only sources share the routing inventory. Classical sources may
    # contain IP/process rules and cannot safely become DNS classifications.
    for rule in plan.rules:
        if rule.target not in {"DIRECT", proxy_target}:
            continue
        upstream = list(_DOMESTIC_DOH) if rule.target == "DIRECT" else resolvers
        if rule.type in {"domain", "domain_suffix"}:
            key = rule.value if rule.type == "domain" else f"+.{rule.value}"
            policy.setdefault(key, upstream)
        elif rule.type == "rule_set":
            source = sources.get(rule.value or "")
            if source and source.behavior == "domain":
                policy.setdefault(f"rule-set:{source.id}", upstream)
    # Private-domain intent wins over public literal classifications.
    policy.update({d: "system" for d in plan.dns.private_domains})
    dns: dict[str, Any] = {
        "enable": True,
        "listen": "127.0.0.1:1053",
        "ipv6": plan.dns.ipv6,
        "enhanced-mode": "fake-ip",
        "default-nameserver": ["223.5.5.5", "119.29.29.29"],
        "proxy-server-nameserver": list(_DOMESTIC_DOH),
        "direct-nameserver": list(_DOMESTIC_DOH),
        # Preserve private/system DNS and explicit personal-domain overrides.
        # Domain policies use the same source inventory as routing.
        "direct-nameserver-follow-policy": True,
        "nameserver": resolvers,
        "respect-rules": bool(proxy_target),
    }
    if plan.dns.private_domains:
        dns["fake-ip-filter"] = list(plan.dns.private_domains)
    if policy:
        dns["nameserver-policy"] = policy
    # Multiple independent nameservers provide redundancy in each pool.
    # No GeoIP fallback-filter: foreign answers must not be treated as polluted
    # merely because they are outside CN, nor require extra geodata downloads.
    return dns


def emit_mihomo(
    plan: PublicPlan,
    nodes: list[tuple[str, ParsedNode]],
    sources: list[dict[str, Any]] | None = None,
) -> tuple[bytes, list[dict[str, Any]]]:
    """Render the one shared mihomo YAML for the whole workspace.

    ``nodes`` are (display_name, parsed node) pairs from inline sources;
    ``sources`` are subscription providers ``{source_id, prefix, url,
    excluded, regions}``. Names are already unique. The subscription URLs are written
    into the document because the kernel needs them; the desktop app only
    ever stores them sealed. Raises ArtifactFailure on any plan construct
    this target cannot express.
    """
    source_list = list(sources or ())
    if not nodes and not source_list:
        # Nothing to route into: every group would be a REJECT shell. Refuse
        # the render instead of shipping a config that blocks all traffic.
        raise ArtifactFailure(
            "TARGET_UNSUPPORTED",
            "No enabled source provides nodes; enable at least one source.",
        )
    node_names = [name for name, _ in nodes]
    proxies = [mihomo_proxy(name, node) for name, node in nodes]
    provider_ids = [source["source_id"] for source in source_list]
    proxy_providers = {
        source["source_id"]: _provider_yaml(source) for source in source_list
    }
    rules, providers = _rule_lines(plan)
    # Rule downloads must bootstrap through an existing group, rather than
    # wait for the same remote rules that are still being downloaded.
    bootstrap = _proxy_target(plan)
    if bootstrap is not None:
        for provider in providers.values():
            provider["proxy"] = bootstrap
    diagnostics: list[dict[str, Any]] = []
    for group in plan.groups:
        if expand_members(group.members, node_names) or (
            provider_ids and SOURCE_NODES in group.members
        ):
            continue
        # User-visible reason: this group will refuse traffic until a source
        # provides nodes again.
        diagnostics.append({
            "code": "GROUP_EMPTY_REJECT",
            "message": (
                f"策略组“{group.name}”当前没有可用节点，命中它的流量会被拒绝"
                "（不会回退直连）。"
            ),
            "severity": "warning",
            "field": f"groups[{group.name}]",
        })
    doc: dict[str, Any] = {
        "mixed-port": _MIXED_PORT,
        "allow-lan": False,
        "mode": "rule",
        "log-level": "info",
        "ipv6": plan.dns.ipv6,
        "profile": {"store-selected": True, "store-fake-ip": True},
        "dns": _dns_section(plan),
        "proxies": proxies,
        "proxy-providers": proxy_providers,
        "proxy-groups": [
            _group_yaml(g, node_names, provider_ids) for g in plan.groups
        ],
        "rule-providers": providers,
        "rules": rules,
    }
    payload = yaml.safe_dump(
        doc,
        allow_unicode=True,
        sort_keys=False,
        default_flow_style=False,
    ).encode("utf-8")
    return payload, diagnostics

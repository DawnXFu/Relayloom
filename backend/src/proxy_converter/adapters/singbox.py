"""sing-box JSON renderer for a compiled policy and task-local node snapshot."""
from __future__ import annotations

import base64
import binascii
import hashlib
import json
import re
from typing import Any
from urllib.parse import parse_qs, unquote, urlsplit

from ..core.node_links import ParsedShareNode
from ..core.nodes import ParsedNode
from ..core.policy import BUILTIN_TARGETS, PublicPlan, SOURCE_NODES
from .models import ArtifactFailure


def _unsupported(message: str) -> ArtifactFailure:
    return ArtifactFailure("TARGET_UNSUPPORTED", message)


def _safe_tag(value: str) -> str:
    tag = " ".join(str(value).split()).strip()
    if (
        not tag
        or len(tag) > 120
        or any(ord(ch) < 32 or 0xD800 <= ord(ch) <= 0xDFFF for ch in tag)
    ):
        raise _unsupported("A node or group has a tag that sing-box cannot represent.")
    return tag


def _node_tags(
    raw_names: list[str], reserved: set[str]
) -> tuple[list[str | None], set[int]]:
    """Allocate stable unique tags and return indexes whose names were normalized."""
    used = set(reserved)
    names: list[str | None] = []
    normalized_indexes: set[int] = set()
    for index, raw_name in enumerate(raw_names):
        original = " ".join(str(raw_name).split()).strip()
        if not original or any(ord(ch) < 32 or 0xD800 <= ord(ch) <= 0xDFFF for ch in original):
            names.append(None)
            continue

        truncated = len(original) > 120
        digest = hashlib.sha256(original.encode("utf-8")).hexdigest()[:12] if truncated else None
        if digest:
            tag = f"{original[:107].rstrip()}-{digest}"
        else:
            tag = original

        candidate = tag
        collision = 2
        while candidate in used:
            suffix = f"-{collision}"
            if digest:
                prefix_length = 120 - len(digest) - 1 - len(suffix)
                candidate = f"{original[:prefix_length].rstrip()}-{digest}{suffix}"
            else:
                candidate = f"{tag[:120 - len(suffix)]}{suffix}"
            collision += 1
        used.add(candidate)
        names.append(candidate)
        if candidate != original:
            normalized_indexes.add(index)
    return names, normalized_indexes


def _bool(value: Any) -> bool:
    if isinstance(value, bool):
        return value
    if isinstance(value, (int, float)):
        return bool(value)
    return str(value or "").strip().lower() in {"1", "true", "yes"}


def _int(value: Any, default: int = 0) -> int:
    try:
        result = int(value)
    except (TypeError, ValueError):
        return default
    return result


def _decode_b64(value: str) -> bytes:
    try:
        return base64.urlsafe_b64decode(value + "=" * (-len(value) % 4))
    except (ValueError, binascii.Error):
        raise _unsupported("A share-node credential payload cannot be represented.") from None


def _query(uri: str) -> dict[str, str]:
    try:
        values = parse_qs(urlsplit(uri).query, keep_blank_values=True, strict_parsing=False)
    except ValueError:
        return {}
    return {key: items[-1] for key, items in values.items() if items}


def _authority(uri: str) -> tuple[str, int]:
    try:
        parts = urlsplit(uri)
        host, port = parts.hostname, parts.port
    except ValueError:
        host, port = None, None
    if not host or port is None:
        raise _unsupported("A share-node server endpoint cannot be represented.")
    return host, port


def _tls(
    *,
    enabled: bool,
    server_name: str = "",
    insecure: Any = False,
    alpn: Any = None,
    fingerprint: str = "",
    reality: dict[str, Any] | None = None,
) -> dict[str, Any] | None:
    if not enabled:
        return None
    result: dict[str, Any] = {"enabled": True}
    if server_name:
        result["server_name"] = server_name
    if _bool(insecure):
        result["insecure"] = True
    if isinstance(alpn, str) and alpn:
        result["alpn"] = [item for item in alpn.split(",") if item]
    elif isinstance(alpn, (list, tuple)) and alpn:
        result["alpn"] = list(alpn)
    if fingerprint:
        result["utls"] = {"enabled": True, "fingerprint": fingerprint}
    if reality:
        result["reality"] = reality
    return result


def _transport(network: str, values: dict[str, Any]) -> dict[str, Any] | None:
    if network == "tcp":
        return None
    if network == "ws":
        path = values.get("path") or "/"
        transport: dict[str, Any] = {"type": "ws", "path": path}
        host = values.get("host") or ""
        if host:
            transport["headers"] = {"Host": host}
        return transport
    if network == "grpc":
        service = values.get("serviceName") or values.get("service_name") or ""
        if not service:
            raise _unsupported("A gRPC service name is missing from a node.")
        return {"type": "grpc", "service_name": service}
    raise _unsupported("A node transport is not supported by sing-box.")


def _vless_outbound(tag: str, node: ParsedNode) -> dict[str, Any]:
    outbound: dict[str, Any] = {
        "type": "vless",
        "tag": tag,
        "server": node.host,
        "server_port": node.port,
        "uuid": node.uuid,
    }
    if node.flow:
        outbound["flow"] = node.flow
    tls_values: dict[str, Any] = {}
    reality = None
    if node.security == "reality":
        if node.spx:
            raise _unsupported("This Reality spider path cannot be represented by sing-box.")
        if node.support_x25519mlkem768:
            raise _unsupported("This Reality post-quantum setting cannot be represented by sing-box.")
        if not node.fp:
            raise _unsupported(
                "A Reality node without an explicit TLS fingerprint cannot be represented by sing-box."
            )
        reality = {
            "enabled": True,
            "public_key": node.pbk or "",
            "short_id": node.sid or "",
        }
    tls_config = _tls(
        enabled=True,
        server_name=node.sni,
        insecure=node.allow_insecure,
        alpn=node.alpn,
        fingerprint=node.fp or "",
        reality=reality,
    )
    if tls_config:
        outbound["tls"] = tls_config
    transport = _transport(
        node.network,
        {"path": node.path, "host": node.host_header, "serviceName": node.service_name},
    )
    if transport:
        outbound["transport"] = transport
    return outbound


def _vmess_outbound(tag: str, node: ParsedShareNode) -> dict[str, Any]:
    uri = node.raw_uri
    parts = urlsplit(uri)
    if parts.username is not None:
        host, port = _authority(uri)
        values = _query(uri)
        identity = unquote(parts.username)
        cipher = values.get("encryption", "auto")
        alter_id = _int(values.get("alterId"), 0)
        network_values = values
        server_name = values.get("sni") or values.get("servername") or host
        alpn = values.get("alpn")
        fingerprint = values.get("fp") or values.get("fingerprint") or ""
        insecure = values.get("allowInsecure", values.get("insecure", False))
    else:
        payload = (parts.netloc + parts.path).lstrip("/")
        try:
            data = json.loads(_decode_b64(payload).decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError):
            raise _unsupported("A VMess share link cannot be represented.") from None
        if not isinstance(data, dict):
            raise _unsupported("A VMess share link cannot be represented.")
        host = str(data.get("add") or data.get("address") or data.get("server") or "")
        port = _int(data.get("port"), 0)
        identity = str(data.get("id") or data.get("uuid") or "")
        cipher = str(data.get("scy") or data.get("security") or data.get("cipher") or "auto")
        alter_id = _int(data.get("aid", data.get("alterId", 0)), 0)
        network = str(data.get("net") or data.get("network") or data.get("transport") or "tcp")
        network_values = {
            "path": data.get("path"),
            "host": data.get("host"),
            "serviceName": data.get("serviceName") or data.get("service_name"),
        }
        security = data.get("tls")
        tls_enabled = _bool(security) or str(security or "").lower() == "tls"
        server_name = str(data.get("sni") or data.get("servername") or host)
        alpn = data.get("alpn")
        fingerprint = str(data.get("fp") or data.get("fingerprint") or "")
        insecure = data.get("allowInsecure", data.get("skip-cert-verify", False))
        values = {}
        node_security = "tls" if tls_enabled else "none"
        node_network = network
        if not host or not port or not identity:
            raise _unsupported("A VMess share link cannot be represented.")
    if parts.username is not None:
        node_network = node.network
        node_security = node.security
        tls_enabled = node_security == "tls"
    if cipher not in {"auto", "none", "aes-128-gcm", "chacha20-poly1305"}:
        raise _unsupported("VMess encryption settings cannot be represented by sing-box.")
    outbound: dict[str, Any] = {
        "type": "vmess",
        "tag": tag,
        "server": host,
        "server_port": port,
        "uuid": identity,
        "security": cipher,
        "alter_id": alter_id,
    }
    transport = _transport(node_network, network_values)
    if transport:
        outbound["transport"] = transport
    tls_config = _tls(
        enabled=tls_enabled,
        server_name=server_name,
        insecure=insecure,
        alpn=alpn,
        fingerprint=fingerprint,
    )
    if tls_config:
        outbound["tls"] = tls_config
    return outbound


def _share_outbound(tag: str, node: ParsedShareNode) -> dict[str, Any]:
    uri = node.raw_uri
    parts = urlsplit(uri)
    values = _query(uri)
    host, port = node.host, node.port
    if node.protocol == "vmess":
        return _vmess_outbound(tag, node)
    if node.protocol == "shadowsocks":
        if values.get("plugin"):
            raise _unsupported("A node transport plugin cannot be represented by sing-box.")
        if parts.username is None:
            raise _unsupported("Share-node credentials cannot be represented.")
        username = unquote(parts.username)
        if parts.password is not None:
            method, password = username, unquote(parts.password)
        else:
            try:
                decoded = _decode_b64(username).decode("utf-8")
                method, separator, password = decoded.partition(":")
            except UnicodeDecodeError:
                raise _unsupported("Share-node credentials cannot be represented.") from None
            if not separator:
                raise _unsupported("Share-node credentials cannot be represented.")
        if not method or not password:
            raise _unsupported("Share-node credentials cannot be represented.")
        return {
            "type": "shadowsocks",
            "tag": tag,
            "server": host,
            "server_port": port,
            "method": method,
            "password": password,
        }
    if parts.username is None:
        raise _unsupported("A share-node credential is missing.")
    credential = unquote(parts.username)
    if node.protocol == "trojan":
        outbound: dict[str, Any] = {
            "type": "trojan",
            "tag": tag,
            "server": host,
            "server_port": port,
            "password": credential,
        }
        tls_config = _tls(
            enabled=True,
            server_name=values.get("sni") or values.get("peer") or host,
            insecure=values.get("allowInsecure", values.get("insecure", False)),
            alpn=values.get("alpn"),
            fingerprint=values.get("fp") or values.get("fingerprint") or "",
        )
        outbound["tls"] = tls_config
        transport = _transport(node.network, values)
        if transport:
            outbound["transport"] = transport
        return outbound
    if node.protocol == "hysteria2":
        outbound = {
            "type": "hysteria2",
            "tag": tag,
            "server": host,
            "server_port": port,
            "password": credential,
        }
        if values.get("upmbps"):
            outbound["up_mbps"] = _int(values["upmbps"])
        if values.get("downmbps"):
            outbound["down_mbps"] = _int(values["downmbps"])
        if (
            any(key in values for key in ("hopInterval", "mport", "pinSHA256"))
            or _bool(values.get("fastopen"))
        ):
            raise _unsupported(
                "This Hysteria 2 node uses port or certificate settings that sing-box cannot preserve."
            )
        tls_values = {
            "enabled": True,
            "server_name": values.get("sni") or host,
            "insecure": _bool(values.get("insecure")),
        }
        tls_alpn = values.get("alpn")
        if tls_alpn:
            tls_values["alpn"] = [item for item in tls_alpn.split(",") if item]
        outbound["tls"] = tls_values
        if values.get("obfs"):
            if values["obfs"] != "salamander" or not values.get("obfs-password"):
                raise _unsupported("Hysteria 2 obfuscation cannot be represented.")
            outbound["obfs"] = {"type": "salamander", "password": values["obfs-password"]}
        return outbound
    raise _unsupported("This share-node protocol is not supported by sing-box.")


def _node_outbound(tag: str, node: Any) -> dict[str, Any]:
    if isinstance(node, ParsedNode):
        return _vless_outbound(tag, node)
    if isinstance(node, ParsedShareNode):
        return _share_outbound(tag, node)
    raise _unsupported("A node record cannot be represented by sing-box.")


def _proxy_target(plan: PublicPlan) -> str | None:
    group_names = {group.name for group in plan.groups}
    for rule in reversed(plan.rules):
        if rule.target in group_names:
            return rule.target
    return None


def _resolver_server(url: str, tag: str, detour: str | None) -> dict[str, Any]:
    try:
        parts = urlsplit(url)
        host = parts.hostname
        port = parts.port or 443
    except ValueError:
        host, port, parts = None, 443, None
    if not host or parts is None or parts.scheme.lower() != "https":
        raise _unsupported("A DNS resolver URL cannot be represented by sing-box.")
    if parts.username is not None or parts.password is not None:
        raise _unsupported("DNS resolver credentials cannot be represented by sing-box.")
    path = parts.path or "/dns-query"
    if parts.query:
        path = f"{path}?{parts.query}"
    server: dict[str, Any] = {
        "type": "https",
        "tag": tag,
        "server": host,
        "server_port": port,
        "path": path,
        "tls": {"enabled": True, "server_name": host},
    }
    if detour:
        server["detour"] = detour
    return server


def _domain_condition(domain: str, *, suffix: bool = False) -> dict[str, list[str]]:
    normalized = domain.rstrip(".").lower()
    if normalized.startswith("+"):
        return {"domain_suffix": [normalized[1:].lstrip(".")]}
    if "*" in normalized:
        labels = normalized.split(".")
        regex = "(?i)^" + r"\.".join(
            "[^.]+" if label == "*" else re.escape(label) for label in labels
        ) + "$"
        return {"domain_regex": [regex]}
    if suffix:
        return {"domain_suffix": [normalized]}
    return {"domain": [normalized]}


def _rule_set_format(url: str) -> str:
    return "binary" if urlsplit(url).path.lower().endswith(".srs") else "source"


def _route_rules(plan: PublicPlan) -> tuple[list[dict[str, Any]], list[dict[str, Any]], str]:
    groups = {group.name for group in plan.groups}
    sources = {source.id: source for source in plan.sources}
    rules: list[dict[str, Any]] = []
    rule_sets: list[dict[str, Any]] = []
    final = ""
    for rule in plan.rules:
        if rule.target == "PASS":
            raise _unsupported("The PASS routing target has no equivalent in sing-box.")
        if rule.type == "match":
            final = rule.target
            continue
        if rule.no_resolve and rule.type in {"ip_cidr", "ip_cidr6"}:
            raise _unsupported("The active no_resolve behavior cannot be preserved by sing-box.")
        if rule.type == "geoip":
            raise _unsupported("GeoIP policy rules need a sing-box rule set and cannot be represented directly.")
        condition: dict[str, Any]
        if rule.type in {"domain", "domain_suffix"}:
            condition = _domain_condition(
                rule.value, suffix=rule.type == "domain_suffix"
            )
        elif rule.type == "domain_keyword":
            condition = {"domain_keyword": [rule.value]}
        elif rule.type == "process_name":
            condition = {"process_name": [rule.value]}
        elif rule.type in {"ip_cidr", "ip_cidr6"}:
            condition = {"ip_cidr": [rule.value]}
        elif rule.type == "rule_set":
            source = sources.get(rule.source_id or "")
            if source is None or not source.singbox_url:
                raise _unsupported("An active rule set has no sing-box rule-set URL.")
            condition = {"rule_set": [source.id]}
            if not any(item["tag"] == source.id for item in rule_sets):
                rule_sets.append({
                    "type": "remote",
                    "tag": source.id,
                    "format": _rule_set_format(source.singbox_url),
                    "url": source.singbox_url,
                    "update_interval": f"{source.update_seconds}s",
                })
        else:
            raise _unsupported("An active routing rule cannot be represented by sing-box.")
        condition["action"] = "route"
        condition["outbound"] = rule.target
        rules.append(condition)
    if not final:
        raise _unsupported("The policy has no final routing target.")
    if final == "PASS":
        raise _unsupported("The PASS routing target has no equivalent in sing-box.")
    return rules, rule_sets, final


def _dns_config(plan: PublicPlan) -> tuple[dict[str, Any], str | None]:
    proxy_target = _proxy_target(plan) if plan.dns.proxy_resolution == "client_supported_proxy" else None
    if plan.dns.proxy_resolution == "client_supported_proxy" and proxy_target is None:
        raise _unsupported("Proxy-side DNS resolution has no selectable proxy group.")
    servers: list[dict[str, Any]] = []
    server_tags: dict[tuple[str, str | None], str] = {}

    def add_server(url: str, detour: str | None) -> str:
        key = (url, detour)
        if key in server_tags:
            return server_tags[key]
        tag = f"dns-{len(server_tags) + 1}"
        servers.append(_resolver_server(url, tag, detour))
        server_tags[key] = tag
        return tag

    default_tags = [add_server(url, proxy_target) for url in plan.dns.default_resolvers]
    if not default_tags:
        raise _unsupported("The policy has no DNS resolver for sing-box.")
    if len(default_tags) > 1:
        raise _unsupported(
            "Multiple DNS resolvers cannot preserve the policy's resolver redundancy in sing-box."
        )
    direct_tags = [add_server(url, None) for url in plan.dns.default_resolvers]
    servers.append({"type": "local", "tag": "dns-local"})
    dns_rules: list[dict[str, Any]] = []
    if plan.dns.private_domains:
        private: dict[str, list[str]] = {
            "domain": [],
            "domain_suffix": [],
            "domain_regex": [],
        }
        for domain in plan.dns.private_domains:
            condition = _domain_condition(domain)
            key = next(iter(condition))
            private[key].extend(condition[key])
        private = {key: value for key, value in private.items() if value}
        dns_rules.append({**private, "action": "route", "server": "dns-local"})
    source_map = {source.id: source for source in plan.sources}
    for rule in plan.rules:
        if rule.type not in {"domain", "domain_suffix", "domain_keyword", "rule_set"}:
            continue
        if rule.target not in {"DIRECT", proxy_target}:
            continue
        if rule.type == "rule_set":
            source = source_map.get(rule.source_id or "")
            if source is None or source.behavior != "domain":
                if (
                    source is not None
                    and rule.target == "DIRECT"
                    and plan.dns.proxy_resolution == "client_supported_proxy"
                ):
                    raise _unsupported(
                        "A direct rule set without domain-only behavior cannot preserve DNS resolution."
                    )
                continue
            condition = {"rule_set": [source.id]}
        elif rule.type in {"domain", "domain_suffix"}:
            condition = _domain_condition(
                rule.value, suffix=rule.type == "domain_suffix"
            )
        else:
            condition = {"domain_keyword": [rule.value]}
        selected = direct_tags if rule.target == "DIRECT" else default_tags
        dns_rules.append({**condition, "action": "route", "server": selected[0]})
    dns_config: dict[str, Any] = {
        "servers": servers,
        "rules": dns_rules,
        "final": default_tags[0],
        "strategy": "prefer_ipv6" if plan.dns.ipv6 else "ipv4_only",
    }
    return dns_config, proxy_target


def _outbounds(
    plan: PublicPlan,
    nodes: list[tuple[str, Any]],
    node_source_ids: list[dict[str, str]] | None,
) -> tuple[list[dict[str, Any]], list[dict[str, Any]], set[str]]:
    diagnostics: list[dict[str, Any]] = []
    emitted_nodes: list[dict[str, Any]] = []
    names: list[str | None] = []
    skipped: set[str] = set()
    skipped_indices: set[int] = set()
    sources = node_source_ids or []
    for group in plan.groups:
        _safe_tag(group.name)
    reserved_tags = set(BUILTIN_TARGETS) | {group.name for group in plan.groups}
    allocated_names, normalized_indexes = _node_tags(
        [raw_name for raw_name, _ in nodes], reserved_tags
    )

    def add_tag_normalized(index: int) -> None:
        source_id = sources[index].get("source_id") if index < len(sources) else None
        diagnostic: dict[str, Any] = {
            "code": "NODE_TAG_NORMALIZED",
            "message": f"Node {index + 1} tag was normalized to stay unique and within sing-box limits.",
            "severity": "warning",
            "field": f"nodes.{index + 1}",
        }
        if source_id:
            diagnostic["source_id"] = source_id
        diagnostics.append(diagnostic)

    def add_skip(index: int, reason: str) -> None:
        source_id = sources[index].get("source_id") if index < len(sources) else None
        diagnostic: dict[str, Any] = {
            "code": "TARGET_SKIPPED_NODE",
            "message": f"Node {index + 1} was skipped because {reason}.",
            "severity": "warning",
            "field": f"nodes.{index + 1}",
        }
        if source_id:
            diagnostic["source_id"] = source_id
        diagnostics.append(diagnostic)

    for index, ((_, node), name) in enumerate(zip(nodes, allocated_names)):
        names.append(name)
        if name is None:
            skipped_indices.add(index)
            add_skip(index, "its tag cannot be represented by sing-box")
            continue
        if index in normalized_indexes:
            add_tag_normalized(index)
        try:
            emitted_nodes.append(_node_outbound(name, node))
        except ArtifactFailure:
            skipped.add(name)
            add_skip(index, "sing-box cannot represent its protocol or transport settings")
    if any(rule.target == "REJECT-DROP" for rule in plan.rules) or any(
        group.default_member == "REJECT-DROP" or "REJECT-DROP" in group.members
        for group in plan.groups
    ):
        raise _unsupported("REJECT-DROP policy behavior cannot be preserved by sing-box.")
    if any(
        group.default_member == "PASS" or "PASS" in group.members for group in plan.groups
    ):
        raise _unsupported("A policy group references the unsupported PASS outbound.")
    builtins = [
        {"type": "direct", "tag": "DIRECT"},
        {"type": "block", "tag": "REJECT"},
    ]
    available = {"DIRECT", "REJECT", *[node["tag"] for node in emitted_nodes]}
    group_outbounds: list[dict[str, Any]] = []
    for group in plan.groups:
        if group.name in available:
            raise _unsupported("A policy group conflicts with a sing-box outbound tag.")
        members: list[str] = []
        for member in group.members:
            if member == SOURCE_NODES:
                members.extend(
                    name for index, name in enumerate(names)
                    if name is not None and index not in skipped_indices and name not in skipped
                )
            else:
                if member in skipped:
                    raise _unsupported("A required policy group outbound was filtered as unsupported.")
                members.append(member)
        if not members:
            raise _unsupported("A required policy group has no available outbounds.")
        missing = [member for member in members if member not in available and member not in {g.name for g in plan.groups}]
        if missing:
            raise _unsupported("A policy group references an outbound that was filtered or is unavailable.")
        if group.type == "select":
            outbound: dict[str, Any] = {"type": "selector", "tag": group.name, "outbounds": members}
            if group.default_member:
                if group.default_member not in members:
                    raise _unsupported("A policy group default outbound is unavailable.")
                outbound["default"] = group.default_member
        elif group.type == "url_test":
            if group.timeout is not None or group.max_failed_times is not None:
                raise _unsupported("The URL-test timeout or failure limit cannot be preserved by sing-box.")
            if not group.test_url:
                raise _unsupported("A URL-test group is missing its probe URL.")
            outbound = {
                "type": "urltest",
                "tag": group.name,
                "outbounds": members,
                "url": group.test_url,
            }
            if group.interval_seconds is not None:
                outbound["interval"] = f"{group.interval_seconds}s"
            if group.tolerance is not None:
                outbound["tolerance"] = group.tolerance
        else:
            raise _unsupported("A policy group type cannot be represented by sing-box.")
        group_outbounds.append(outbound)
        available.add(group.name)
    for outbound in group_outbounds:
        for member in outbound["outbounds"]:
            if member not in available:
                raise _unsupported("A policy group references an outbound that was filtered or is unavailable.")
    return builtins + emitted_nodes + group_outbounds, diagnostics, available


def emit_singbox(
    plan: PublicPlan,
    nodes: list[tuple[str, Any]],
    node_source_ids: list[dict[str, str]] | None = None,
) -> tuple[bytes, list[dict[str, Any]]]:
    """Emit a complete sing-box configuration from saved policy and node inputs."""
    outbounds, diagnostics, available = _outbounds(plan, nodes, node_source_ids)
    route_rules, rule_sets, final = _route_rules(plan)
    for rule in route_rules:
        if rule["outbound"] not in available:
            raise _unsupported("A routing rule references an outbound that was filtered or is unavailable.")
    if final not in available:
        raise _unsupported("The final routing target is unavailable in sing-box.")
    dns, proxy_target = _dns_config(plan)
    for item in rule_sets:
        if proxy_target:
            item["download_detour"] = proxy_target
    route: dict[str, Any] = {
        "rules": route_rules,
        "final": final,
        "auto_detect_interface": True,
    }
    if rule_sets:
        route["rule_set"] = rule_sets
    if dns["servers"]:
        route["default_domain_resolver"] = dns["final"]
    document = {
        "log": {"level": "info", "timestamp": True},
        "dns": dns,
        "inbounds": [
            {
                "type": "mixed",
                "tag": "mixed-in",
                "listen": "127.0.0.1",
                "listen_port": 2080,
            }
        ],
        "outbounds": outbounds,
        "route": route,
    }
    return json.dumps(document, ensure_ascii=False, indent=2).encode("utf-8") + b"\n", diagnostics

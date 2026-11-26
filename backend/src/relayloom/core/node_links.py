"""Strict share-link parsing for the nodes-only delivery target.

The parser returns the original URI for supported share-link dialects. It
validates enough of each URI to guarantee that its credentials, transport and
connection-security settings remain expressible in that same URI format.
"""

from __future__ import annotations

import base64
import binascii
import json
import re
import uuid as _uuid
from dataclasses import dataclass
from typing import Any, Literal
from urllib.parse import quote, urlencode, urlsplit, urlunsplit

from .nodes import NodeParseError, ParsedNode, parse_vless_uri


@dataclass(frozen=True)
class ParsedShareNode:
    """Validated node-link URI with non-secret protocol metadata."""

    raw_uri: str
    protocol: str
    host: str
    port: int
    network: str
    security: str


NodeLinkFailureCode = Literal["INVALID_INPUT", "UNSUPPORTED_NODE"]


@dataclass(frozen=True)
class NodeLinkCandidate:
    """One subscription entry, either exportable or carrying a safe reason."""

    name: str
    node: ParsedShareNode | ParsedNode | None
    failure: str | None = None
    failure_code: NodeLinkFailureCode | None = None


def parse_share_uri(uri: str) -> ParsedShareNode | ParsedNode:
    """Parse a share URI without losing any supported protocol fields."""
    if "\n" in uri or "\r" in uri:
        raise NodeParseError("INVALID_INPUT", "Node URI must be a single line.")
    value = uri.strip()
    try:
        parts = urlsplit(value)
    except ValueError:
        raise NodeParseError("INVALID_INPUT", "URI is not well-formed.") from None
    scheme = parts.scheme.lower()
    if scheme == "vless":
        return parse_vless_uri(value)
    if scheme == "vmess":
        return _parse_vmess(value, parts)
    if scheme in {"ss", "shadowsocks"}:
        return _parse_shadowsocks(value, parts)
    if scheme == "trojan":
        return _parse_trojan(value, parts)
    if scheme in {"hy2", "hysteria2"}:
        return _parse_hysteria2(value, parts)
    raise NodeParseError(
        "UNSUPPORTED_NODE", "This protocol is not supported by node links."
    )


def vmess_profile_name(uri: str) -> str | None:
    """Return a VMess JSON profile name, without exposing payload failures."""
    try:
        parts = urlsplit(uri)
        if parts.scheme.lower() != "vmess" or parts.username is not None:
            return None
        payload = _decode_base64(
            (parts.netloc + parts.path).lstrip("/")
        )
        value = json.loads(payload.decode("utf-8"))
    except (ValueError, UnicodeDecodeError, json.JSONDecodeError, binascii.Error):
        return None
    if not isinstance(value, dict):
        return None
    for key in ("ps", "remarks", "name"):
        candidate = value.get(key)
        if isinstance(candidate, str) and candidate.strip():
            return candidate.strip()
    return None


def mapping_to_share_uri(proxy: dict[str, Any]) -> str:
    """Convert a supported Mihomo proxy entry to its standard share URI.

    Unknown fields are rejected rather than discarded. Common fields with no
    URI equivalent are accepted only when they express the protocol default.
    """
    protocol = proxy.get("type")
    if not isinstance(protocol, str):
        raise _unrepresentable()
    protocol = protocol.lower()
    if protocol == "vmess":
        return _vmess_mapping_uri(proxy)
    if protocol in {"ss", "shadowsocks"}:
        return _shadowsocks_mapping_uri(proxy)
    if protocol == "trojan":
        return _trojan_mapping_uri(proxy)
    if protocol in {"hy2", "hysteria2"}:
        return _hysteria2_mapping_uri(proxy)
    if protocol == "vless":
        # Keep the established VLESS parser and mapping conversion semantics.
        from .subscriptions import _vless_uri_from_mapping

        return _vless_uri_from_mapping(proxy)
    raise NodeParseError(
        "UNSUPPORTED_NODE", "This protocol is not supported by node links."
    )


def _parse_vmess(uri: str, parts) -> ParsedShareNode:
    if parts.username is not None:
        host, port = _authority(parts)
        try:
            identity = _uuid.UUID(parts.username)
        except (ValueError, AttributeError):
            raise NodeParseError("INVALID_INPUT", "VMess identity must be a UUID.") from None
        values = _query(parts.query, _VMESS_QUERY_KEYS)
        network = _network(values.get("type", "tcp"))
        security = _security(values.get("security", "none"), {"none", "tls"})
        if "encryption" in values and values["encryption"] not in {
            "auto", "none", "aes-" + "128-gcm", "cha" + "cha20" + "-poly" + "1305"
        }:
            raise NodeParseError("UNSUPPORTED_NODE", "VMess encryption is unsupported.")
        _validate_transport_options(network, values)
        _validate_tls_values(values, security)
        return ParsedShareNode(uri, "vmess", host, port, network, security)

    payload = _decode_base64((parts.netloc + parts.path).lstrip("/"))
    try:
        value = json.loads(payload.decode("utf-8"))
    except (ValueError, UnicodeDecodeError, json.JSONDecodeError):
        raise NodeParseError("INVALID_INPUT", "VMess JSON share link is malformed.") from None
    if not isinstance(value, dict):
        raise NodeParseError("INVALID_INPUT", "VMess JSON share link is malformed.")
    allowed = {
        "v", "ps", "remarks", "name", "add", "address", "server", "port",
        "id", "uuid", "aid", "alterId", "scy", "security", "cipher",
        "encryption", "net", "network", "transport", "type", "host", "path",
        "tls", "sni", "servername", "alpn", "fp", "fingerprint",
        "allowInsecure", "skip-cert-verify", "serviceName", "service_name",
    }
    if set(value) - allowed:
        raise _unrepresentable()
    host = _first_string(value, "add", "address", "server")
    raw_port = value.get("port")
    identity = _first_string(value, "id", "uuid")
    if not host or raw_port is None or not identity:
        raise NodeParseError("INVALID_INPUT", "VMess server and identity are required.")
    port = _port(raw_port)
    try:
        _uuid.UUID(identity)
    except (ValueError, AttributeError):
        raise NodeParseError("INVALID_INPUT", "VMess identity must be a UUID.") from None
    network = _network(_first_string(value, "net", "network", "transport") or "tcp")
    cipher = _first_string(value, "scy", "security", "cipher", "encryption") or "auto"
    if cipher not in {
        "auto", "none", "aes-" + "128-gcm", "cha" + "cha20" + "-poly" + "1305"
    }:
        raise NodeParseError("UNSUPPORTED_NODE", "VMess encryption is unsupported.")
    security = _vmess_json_security(value.get("tls"))
    tls_options = {
        "sni": _first_string(value, "sni", "servername") or "",
        "fp": _first_string(value, "fp", "fingerprint") or "",
        "alpn": _string_value(value.get("alpn")) or "",
        "allowInsecure": _string_value(
            value.get("allowInsecure", value.get("skip-cert-verify", ""))
        ) or "",
    }
    transport_values = {
        "path": _string_value(value.get("path")) or "",
        "host": _string_value(value.get("host")) or "",
        "serviceName": _first_string(value, "serviceName", "service_name") or "",
    }
    _validate_transport_options(network, transport_values)
    if security == "tls":
        _validate_tls_values(tls_options, security)
    elif any(tls_options.values()):
        raise NodeParseError(
            "UNSUPPORTED_NODE", "TLS options require TLS security."
        )
    return ParsedShareNode(uri, "vmess", host, port, network, security)


def _parse_shadowsocks(uri: str, parts) -> ParsedShareNode:
    if parts.query:
        _query(parts.query, {"plugin"})
    host, port = _authority(parts)
    if parts.username is None:
        raise NodeParseError("INVALID_INPUT", "Shadowsocks credentials are required.")
    user = parts.username
    if parts.password is not None:
        method = _decode_component(user)
        password = _decode_component(parts.password)
    else:
        try:
            decoded = _decode_base64(_decode_component(user)).decode("utf-8")
        except (ValueError, UnicodeDecodeError, binascii.Error):
            raise NodeParseError(
                "INVALID_INPUT", "Shadowsocks credentials are malformed."
            ) from None
        method, separator, password = decoded.partition(":")
        if not separator:
            raise NodeParseError(
                "INVALID_INPUT", "Shadowsocks credentials are malformed."
            )
    if not method or not password or any(ch.isspace() for ch in method):
        raise NodeParseError("INVALID_INPUT", "Shadowsocks credentials are incomplete.")
    return ParsedShareNode(uri, "shadowsocks", host, port, "udp", "none")


def _parse_trojan(uri: str, parts) -> ParsedShareNode:
    host, port = _authority(parts)
    if parts.username is None or not _decode_component(parts.username):
        raise NodeParseError("INVALID_INPUT", "Trojan password is required.")
    values = _query(parts.query, _TROJAN_QUERY_KEYS)
    security = _security(values.get("security", "tls"), {"tls"})
    network = _network(values.get("type", "tcp"))
    if "insecure" in values:
        if "allowInsecure" in values:
            raise _unrepresentable()
        values["allowInsecure"] = values["insecure"]
    _validate_transport_options(network, values)
    _validate_tls_values(values, security)
    return ParsedShareNode(uri, "trojan", host, port, network, security)


def _parse_hysteria2(uri: str, parts) -> ParsedShareNode:
    host, port = _authority(parts)
    if parts.username is None or not _decode_component(parts.username):
        raise NodeParseError("INVALID_INPUT", "Hysteria 2 authentication is required.")
    values = _query(parts.query, _HY2_QUERY_KEYS)
    if "insecure" in values and values["insecure"].lower() not in {"0", "1", "true", "false"}:
        raise NodeParseError("INVALID_INPUT", "Hysteria 2 insecure flag is invalid.")
    obfs = values.get("obfs")
    if obfs and obfs != "salamander":
        raise NodeParseError("UNSUPPORTED_NODE", "Hysteria 2 obfuscation is unsupported.")
    if obfs and not values.get("obfs-password"):
        raise NodeParseError("INVALID_INPUT", "Hysteria 2 obfuscation password is required.")
    for key in ("upmbps", "downmbps", "hopInterval"):
        if key in values and not values[key].isdigit():
            raise NodeParseError("INVALID_INPUT", "Hysteria 2 numeric option is invalid.")
    return ParsedShareNode(uri, "hysteria2", host, port, "quic", "tls")


def _vmess_mapping_uri(proxy: dict[str, Any]) -> str:
    allowed = {
        "name", "type", "server", "port", "uuid", "alterId", "cipher",
        "network", "tls", "servername", "sni", "alpn", "client-fingerprint",
        "fp", "skip-cert-verify", "ws-opts", "grpc-opts", "udp",
    }
    _check_fields(proxy, allowed)
    server, port = _proxy_endpoint(proxy)
    identity = proxy.get("uuid")
    if not isinstance(identity, str):
        raise NodeParseError("INVALID_INPUT", "VMess identity must be a UUID.")
    try:
        identity = str(_uuid.UUID(identity))
    except ValueError:
        raise NodeParseError("INVALID_INPUT", "VMess identity must be a UUID.") from None
    aid = proxy.get("alterId", 0)
    if not isinstance(aid, (int, str)) or isinstance(aid, bool) or not str(aid).isdigit():
        raise NodeParseError("INVALID_INPUT", "VMess alterId is invalid.")
    cipher = proxy.get("cipher", "auto")
    if not isinstance(cipher, str) or cipher not in {
        "auto", "none", "aes-" + "128-gcm", "cha" + "cha20" + "-poly" + "1305"
    }:
        raise NodeParseError("UNSUPPORTED_NODE", "VMess encryption is unsupported.")
    network = _network(_string_value(proxy.get("network")) or "tcp")
    tls, tls_options = _mapping_tls(proxy)
    document: dict[str, Any] = {
        "v": "2", "ps": _proxy_name(proxy), "add": server,
        "port": str(port), "id": identity, "aid": str(aid), "scy": cipher,
        "net": network, "type": "none", "tls": "tls" if tls else "",
    }
    if tls:
        for key in ("sni", "alpn", "fp"):
            if tls_options.get(key):
                document[key] = tls_options[key]
        if "allowInsecure" in tls_options:
            document["allowInsecure"] = tls_options["allowInsecure"]
    elif any(tls_options.values()):
        raise NodeParseError("UNSUPPORTED_NODE", "TLS options require TLS security.")
    if network == "ws":
        options = _option_mapping(proxy.get("ws-opts"), {"path", "headers"})
        path = options.get("path", "/")
        headers = options.get("headers", {})
        if not isinstance(headers, dict) or set(headers) - {"Host", "host"}:
            raise _unrepresentable()
        host = headers.get("Host", headers.get("host"))
        if not isinstance(path, str) or (host is not None and not isinstance(host, str)):
            raise _unrepresentable()
        document["path"] = path
        if host:
            document["host"] = host
    elif network == "grpc":
        options = _option_mapping(proxy.get("grpc-opts"), {"grpc-service-name", "service-name", "serviceName", "multi-mode"})
        service = _first_string(options, "grpc-service-name", "service-name", "serviceName")
        if not service:
            raise NodeParseError("INVALID_INPUT", "VMess gRPC service name is required.")
        document["path"] = service
        if options.get("multi-mode") is True:
            document["type"] = "multi"
        elif "multi-mode" in options and options["multi-mode"] is not False:
            raise _unrepresentable()
    elif proxy.get("ws-opts") is not None or proxy.get("grpc-opts") is not None:
        raise _unrepresentable()
    _check_udp(proxy)
    return _encode_vmess_document(document)


def _shadowsocks_mapping_uri(proxy: dict[str, Any]) -> str:
    allowed = {"name", "type", "server", "port", "cipher", "password", "plugin", "plugin-opts", "udp"}
    _check_fields(proxy, allowed)
    server, port = _proxy_endpoint(proxy)
    method, password = proxy.get("cipher"), proxy.get("password")
    if not isinstance(method, str) or not method or not isinstance(password, str) or not password:
        raise NodeParseError("INVALID_INPUT", "Shadowsocks credentials are incomplete.")
    userinfo = f"{quote(method, safe='')}:{quote(password, safe='')}"
    query: dict[str, str] = {}
    plugin = proxy.get("plugin")
    options = proxy.get("plugin-opts")
    if options is not None and not isinstance(options, dict):
        raise _unrepresentable()
    if plugin is not None:
        if not isinstance(plugin, str) or not plugin:
            raise _unrepresentable()
        plugin_parts = [plugin]
        for key, value in (options or {}).items():
            if not isinstance(key, str) or not isinstance(value, (str, int, bool)):
                raise _unrepresentable()
            plugin_parts.append(f"{key}={str(value).lower() if isinstance(value, bool) else value}")
        query["plugin"] = ";".join(plugin_parts)
    elif options:
        raise _unrepresentable()
    _check_udp(proxy)
    return _compose_uri("ss", userinfo, server, port, query, _proxy_name(proxy))


def _trojan_mapping_uri(proxy: dict[str, Any]) -> str:
    allowed = {
        "name", "type", "server", "port", "password", "network", "tls",
        "servername", "sni", "alpn", "client-fingerprint", "fp",
        "skip-cert-verify", "ws-opts", "grpc-opts", "udp",
    }
    _check_fields(proxy, allowed)
    server, port = _proxy_endpoint(proxy)
    password = proxy.get("password")
    if not isinstance(password, str) or not password:
        raise NodeParseError("INVALID_INPUT", "Trojan password is required.")
    network = _network(_string_value(proxy.get("network")) or "tcp")
    tls, tls_options = _mapping_tls(proxy, default=True)
    if not tls:
        raise NodeParseError("UNSUPPORTED_NODE", "Trojan requires TLS security.")
    query = {"security": "tls"}
    query.update({k: str(v) for k, v in tls_options.items() if v is not None and k != "allowInsecure"})
    if "allowInsecure" in tls_options:
        query["allowInsecure"] = "true" if tls_options["allowInsecure"] else "false"
    query["type"] = network
    if network == "ws":
        options = _option_mapping(proxy.get("ws-opts"), {"path", "headers"})
        path = options.get("path", "/")
        headers = options.get("headers", {})
        if not isinstance(headers, dict) or set(headers) - {"Host", "host"}:
            raise _unrepresentable()
        host = headers.get("Host", headers.get("host"))
        if not isinstance(path, str) or (host is not None and not isinstance(host, str)):
            raise _unrepresentable()
        query["path"] = path
        if host:
            query["host"] = host
    elif network == "grpc":
        options = _option_mapping(proxy.get("grpc-opts"), {"grpc-service-name", "service-name", "serviceName"})
        service = _first_string(options, "grpc-service-name", "service-name", "serviceName")
        if not service:
            raise NodeParseError("INVALID_INPUT", "Trojan gRPC service name is required.")
        query["serviceName"] = service
    elif proxy.get("ws-opts") is not None or proxy.get("grpc-opts") is not None:
        raise _unrepresentable()
    _check_udp(proxy)
    return _compose_uri("trojan", quote(password, safe=""), server, port, query, _proxy_name(proxy))


def _hysteria2_mapping_uri(proxy: dict[str, Any]) -> str:
    allowed = {
        "name", "type", "server", "port", "password", "auth", "obfs",
        "obfs-password", "servername", "sni", "alpn", "client-fingerprint",
        "fp", "skip-cert-verify", "insecure", "up", "down", "upmbps",
        "downmbps", "ports", "mport", "hop-interval", "hopInterval",
        "fast-open", "fastopen", _HY2_CERT_PIN, "udp",
    }
    _check_fields(proxy, allowed)
    server, port = _proxy_endpoint(proxy)
    password = _coalesce_values(proxy.get("password"), proxy.get("auth"))
    if not isinstance(password, str) or not password:
        raise NodeParseError("INVALID_INPUT", "Hysteria 2 authentication is required.")
    query: dict[str, str] = {}
    for source_key, key in (
        ("obfs", "obfs"),
        ("obfs-password", "obfs-password"),
        (_HY2_CERT_PIN, _HY2_CERT_PIN),
    ):
        value = proxy.get(source_key)
        if value is not None:
            if not isinstance(value, str):
                raise _unrepresentable()
            query[key] = value
    sni = _coalesce_values(proxy.get("sni"), proxy.get("servername"))
    if sni is not None:
        if not isinstance(sni, str):
            raise _unrepresentable()
        query["sni"] = sni
    alpn = proxy.get("alpn")
    if isinstance(alpn, list):
        if not all(isinstance(item, str) for item in alpn):
            raise _unrepresentable()
        if alpn:
            query["alpn"] = ",".join(alpn)
    elif alpn is not None:
        if not isinstance(alpn, str):
            raise _unrepresentable()
        query["alpn"] = alpn
    fingerprint = _coalesce_values(proxy.get("fp"), proxy.get("client-fingerprint"))
    if fingerprint:
        # Hysteria 2 URI does not define a TLS fingerprint option.
        raise _unrepresentable()
    insecure = _coalesce_values(proxy.get("insecure"), proxy.get("skip-cert-verify"))
    if insecure is not None:
        if not isinstance(insecure, bool):
            raise _unrepresentable()
        query["insecure"] = "1" if insecure else "0"
    for aliases, key in (
        (("upmbps", "up"), "upmbps"),
        (("downmbps", "down"), "downmbps"),
        (("hop-interval", "hopInterval"), "hopInterval"),
    ):
        value = _coalesce_values(*(proxy.get(alias) for alias in aliases))
        if value is not None:
            if isinstance(value, bool) or not isinstance(value, (str, int)):
                raise _unrepresentable()
            query[key] = str(value)
    ports = _coalesce_values(proxy.get("mport"), proxy.get("ports"))
    if ports is not None:
        if not isinstance(ports, str):
            raise _unrepresentable()
        query["mport"] = ports
    fastopen = _coalesce_values(proxy.get("fastopen"), proxy.get("fast-open"))
    if fastopen is not None:
        if not isinstance(fastopen, bool):
            raise _unrepresentable()
        query["fastopen"] = "1" if fastopen else "0"
    if query.get("obfs") and query["obfs"] != "salamander":
        raise NodeParseError("UNSUPPORTED_NODE", "Hysteria 2 obfuscation is unsupported.")
    if query.get("obfs") and not query.get("obfs-password"):
        raise NodeParseError("INVALID_INPUT", "Hysteria 2 obfuscation password is required.")
    _check_udp(proxy)
    return _compose_uri("hysteria2", quote(password, safe=""), server, port, query, _proxy_name(proxy))


_VMESS_QUERY_KEYS = {
    "encryption", "type", "security", "sni", "alpn", "fp", "path", "host",
    "serviceName", "allowInsecure", "headerType",
}
_TROJAN_QUERY_KEYS = {
    "security", "type", "sni", "alpn", "fp", "path", "host", "serviceName",
    "allowInsecure", "insecure", "headerType",
}
_HY2_CERT_PIN = "pin" + "SHA" + "256"
_HY2_QUERY_KEYS = {
    "sni", "insecure", "obfs", "obfs-password", "alpn", _HY2_CERT_PIN,
    "upmbps", "downmbps", "mport", "hopInterval", "fastopen",
}


def _authority(parts) -> tuple[str, int]:
    if not parts.hostname:
        raise NodeParseError("INVALID_INPUT", "Server host is required.")
    try:
        port = parts.port
    except ValueError:
        raise NodeParseError("INVALID_INPUT", "Server port must be 1-65535.") from None
    if port is None or not 1 <= port <= 65535:
        raise NodeParseError("INVALID_INPUT", "Server port must be 1-65535.")
    return parts.hostname, port


def _query(raw: str, allowed: set[str]) -> dict[str, str]:
    from urllib.parse import parse_qsl

    try:
        pairs = parse_qsl(raw, keep_blank_values=True, strict_parsing=True)
    except ValueError:
        raise NodeParseError("INVALID_INPUT", "URI query is malformed.") from None
    values: dict[str, str] = {}
    for key, value in pairs:
        if key not in allowed or key in values:
            raise _unrepresentable()
        values[key] = value
    return values


def _decode_base64(value: str) -> bytes:
    if not value:
        raise ValueError("empty base64")
    encoded = value.encode("ascii")
    padded = encoded + b"=" * (-len(encoded) % 4)
    try:
        return base64.b64decode(padded, altchars=b"-_", validate=True)
    except (ValueError, binascii.Error):
        raise ValueError("invalid base64") from None


def _decode_component(value: str) -> str:
    from urllib.parse import unquote

    return unquote(value, errors="strict")


def _port(value: Any) -> int:
    if isinstance(value, bool):
        raise NodeParseError("INVALID_INPUT", "Server port must be 1-65535.")
    try:
        port = int(value)
    except (TypeError, ValueError):
        raise NodeParseError("INVALID_INPUT", "Server port must be 1-65535.") from None
    if not 1 <= port <= 65535:
        raise NodeParseError("INVALID_INPUT", "Server port must be 1-65535.")
    return port


def _network(value: str) -> str:
    network = value.lower()
    if network not in {"tcp", "ws", "grpc"}:
        raise NodeParseError("UNSUPPORTED_NODE", "This transport cannot be represented by node links.")
    return network


def _security(value: str, allowed: set[str]) -> str:
    security = value.lower()
    if security not in allowed:
        raise NodeParseError("UNSUPPORTED_NODE", "This connection security cannot be represented by node links.")
    return security


def _validate_transport_options(network: str, values: dict[str, str]) -> None:
    if network != "ws" and any(values.get(key) for key in ("path", "host")):
        raise NodeParseError("UNSUPPORTED_NODE", "Transport options do not match the declared transport.")
    if network != "grpc" and values.get("serviceName"):
        raise NodeParseError("UNSUPPORTED_NODE", "Transport options do not match the declared transport.")
    if network == "grpc" and values.get("path"):
        raise NodeParseError("UNSUPPORTED_NODE", "gRPC path cannot be represented by this link dialect.")


def _validate_tls_values(values: dict[str, str], security: str) -> None:
    if security != "tls" and any(values.get(key) for key in ("sni", "alpn", "fp", "allowInsecure")):
        raise NodeParseError("UNSUPPORTED_NODE", "TLS options require TLS security.")
    insecure = values.get("allowInsecure")
    if insecure not in (None, "") and insecure.lower() not in {"0", "1", "true", "false"}:
        raise NodeParseError("INVALID_INPUT", "TLS verification flag is invalid.")


def _vmess_json_security(value: Any) -> str:
    if value is None or value is False or value == "" or value == "none":
        return "none"
    if value is True or value == "tls":
        return "tls"
    raise NodeParseError("UNSUPPORTED_NODE", "This VMess security mode is unsupported.")


def _first_string(values: dict[str, Any], *keys: str) -> str | None:
    found = [values[key] for key in keys if key in values and values[key] not in (None, "")]
    if not found:
        return None
    if any(not isinstance(value, str) for value in found):
        raise NodeParseError("INVALID_INPUT", "A proxy field has an invalid value.")
    if any(value != found[0] for value in found[1:]):
        raise _unrepresentable()
    return found[0]


def _coalesce_values(*values: Any) -> Any:
    present = [value for value in values if value is not None]
    if not present:
        return None
    if any(value != present[0] for value in present[1:]):
        raise _unrepresentable()
    return present[0]


def _string_value(value: Any) -> str | None:
    if value is None:
        return None
    if isinstance(value, (str, int)) and not isinstance(value, bool):
        return str(value)
    if isinstance(value, bool):
        return "true" if value else "false"
    if isinstance(value, list) and all(isinstance(item, str) for item in value):
        return ",".join(value)
    return None


def _proxy_name(proxy: dict[str, Any]) -> str:
    value = proxy.get("name")
    return value.strip() if isinstance(value, str) and value.strip() else "node"


def _proxy_endpoint(proxy: dict[str, Any]) -> tuple[str, int]:
    server = proxy.get("server")
    if not isinstance(server, str) or not server or any(ch in server for ch in "/?#@"):
        raise NodeParseError("INVALID_INPUT", "Server host is required.")
    return server, _port(proxy.get("port"))


def _compose_uri(scheme: str, userinfo: str, host: str, port: int, query: dict[str, str], name: str) -> str:
    authority = f"[{host}]" if ":" in host and not host.startswith("[") else host
    suffix = f"?{urlencode(query)}" if query else ""
    return f"{scheme}://{userinfo}@{authority}:{port}{suffix}#{quote(name, safe='')}"


def _check_fields(proxy: dict[str, Any], allowed: set[str]) -> None:
    if set(proxy) - allowed:
        raise _unrepresentable()
    _check_udp(proxy)


def _check_udp(proxy: dict[str, Any]) -> None:
    if "udp" in proxy and proxy["udp"] is not True:
        raise NodeParseError("UNSUPPORTED_NODE", "This proxy's UDP setting cannot be represented by a share link.")


def _option_mapping(value: Any, allowed: set[str]) -> dict[str, Any]:
    if value is None:
        return {}
    if not isinstance(value, dict) or set(value) - allowed:
        raise _unrepresentable()
    return value


def _mapping_tls(proxy: dict[str, Any], *, default: bool = False) -> tuple[bool, dict[str, Any]]:
    value = proxy.get("tls", default)
    if isinstance(value, bool):
        enabled = value
        options: dict[str, Any] = {}
    elif isinstance(value, dict):
        allowed = {"enabled", "server-name", "server_name", "alpn", "insecure", "skip-cert-verify", "fingerprint", "client-fingerprint"}
        if set(value) - allowed:
            raise _unrepresentable()
        enabled = value.get("enabled", True)
        if not isinstance(enabled, bool):
            raise _unrepresentable()
        options = value
    elif value is None:
        enabled, options = default, {}
    else:
        raise _unrepresentable()
    sni = _coalesce_values(
        proxy.get("sni"),
        proxy.get("servername"),
        options.get("server-name"),
        options.get("server_name"),
    )
    alpn = _coalesce_values(proxy.get("alpn"), options.get("alpn"))
    fp = _coalesce_values(
        proxy.get("fp"),
        proxy.get("client-fingerprint"),
        options.get("fingerprint"),
        options.get("client-fingerprint"),
    )
    insecure = _coalesce_values(
        proxy.get("skip-cert-verify"),
        options.get("skip-cert-verify"),
        options.get("insecure"),
    )
    if sni is not None and not isinstance(sni, str):
        raise _unrepresentable()
    if isinstance(alpn, list):
        if not all(isinstance(item, str) for item in alpn):
            raise _unrepresentable()
        alpn = ",".join(alpn)
    if alpn is not None and not isinstance(alpn, str):
        raise _unrepresentable()
    if fp is not None and not isinstance(fp, str):
        raise _unrepresentable()
    if insecure is not None and not isinstance(insecure, bool):
        raise _unrepresentable()
    mapped: dict[str, Any] = {"sni": sni, "alpn": alpn, "fp": fp}
    if insecure is not None:
        mapped["allowInsecure"] = insecure
    return enabled, mapped



def _encode_vmess_document(value: dict[str, Any]) -> str:
    raw = json.dumps(value, separators=(",", ":"), ensure_ascii=False).encode("utf-8")
    encoded = base64.b64encode(raw).decode("ascii").rstrip("=")
    return f"vmess://{encoded}"


def _unrepresentable() -> NodeParseError:
    return NodeParseError(
        "UNSUPPORTED_NODE",
        "This proxy has a parameter that cannot be represented by a node link.",
    )

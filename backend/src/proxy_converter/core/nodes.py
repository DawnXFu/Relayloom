"""Strict VLESS URI parsing — TLS/REALITY over TCP/WS/gRPC.

Design rules (architecture §6 / contract):

- one URI describes exactly one node; nothing is silently dropped;
- unknown query parameters are rejected with a field diagnostic;
- ``security`` is mandatory (``tls`` or ``reality``); ``type`` defaults to
  ``tcp`` and accepts ``tcp``/``raw``/``ws``/``grpc`` (``raw`` is the XHTTP
  alias of ``tcp`` and is normalized to ``tcp``);
- REALITY requires ``sni`` and ``pbk``; the flow rules follow the transport:
  TCP requires ``xtls-rprx-vision``, WS is not supported, gRPC takes no flow;
- TLS accepts an optional Vision flow on TCP only, and no flow on WS/gRPC;
- WS requires ``path`` (optional ``host`` Host header); gRPC requires
  ``serviceName``;
- ``alpn`` and ``allowInsecure`` are rendered by the mihomo emitter;
- parameters that no emitter can represent (``authority``, ``ech``,
  ``pcs``, ``vcn``, ``pinnedPeerCertSha256``, ``verifyPeerCertByName``,
  ``pqv``, ``mldsa65Verify``, ``mode``, ``extra``) are hard errors;
- ``encryption`` (if present) must be ``none``; ``headerType`` (if present)
  must be ``none``;
- the UUID plus server endpoint define a node identity within an inline
  source; duplicate submissions are handled by the source service.

Errors raise ``NodeParseError`` carrying a diagnostic code + field name;
NEVER the offending URI or any secret value.
"""
from __future__ import annotations

import base64
import binascii
import hashlib
import re
import uuid as _uuid
from dataclasses import dataclass, field
from urllib.parse import unquote, urlsplit

# Share-link vocabulary — the full XTLS/Xray spec (discussion #716) plus the
# sing-box PQ extension. Everything the ecosystem legitimately emits on a
# vless:// URI is accepted; anything else is still rejected, so typos and
# foreign-protocol params can never slip through as silent drops.
ALLOWED_PARAMS = frozenset(
    {
        # core security/transport/flow
        "security", "flow", "type", "sni", "pbk", "sid", "fp", "encryption",
        "headerType",
        # REALITY extensions — spx and the PQ marker get typed fields and
        # are rendered by the emitters; pqv/mldsa65Verify are unexpressible.
        "spx", "support-x25519mlkem768", "pqv", "mldsa65Verify",
        # TLS surface params
        "alpn", "ech", "pcs", "vcn", "pinnedPeerCertSha256",
        "verifyPeerCertByName", "allowInsecure",
        # transport params (ws/grpc; xhttp/httpupgrade remain unexpressible)
        "path", "host", "mode", "extra", "serviceName", "authority",
    }
)

# Accepted by the whitelist but impossible to express in a generated config.
# These are hard errors (never silent drops, never warnings): the user must
# remove them before the node can be saved.
UNEXPRESSIBLE_PARAMS = frozenset(
    {
        "pqv", "mldsa65Verify", "ech", "pcs", "vcn", "pinnedPeerCertSha256",
        "verifyPeerCertByName", "mode", "extra", "authority",
    }
)

# REALITY-only extension parameters; carrying one on a TLS node would be
# silently dropped, so the parser rejects it instead.
REALITY_ONLY_PARAMS = frozenset(
    {"pbk", "sid", "spx", "support-x25519mlkem768"}
)

# Transport-specific parameters and the transports that can express them.
TRANSPORT_PARAMS: dict[str, frozenset[str]] = {
    "path": frozenset({"ws"}),
    "host": frozenset({"ws"}),
    "serviceName": frozenset({"grpc"}),
}

KNOWN_FINGERPRINTS = frozenset(
    {"chrome", "firefox", "safari", "edge", "ios", "android", "random",
     "randomized"}
)

_FLOW_VISION = "xtls-rprx-vision"
_NO_FLOW = (None, "", "none")
_NETWORKS = ("tcp", "ws", "grpc")


class NodeParseError(Exception):
    """Structured parse failure; message/field are redaction-safe."""

    def __init__(self, code: str, message: str, field_: str | None = None) -> None:
        super().__init__(message)
        self.code = code
        self.message = message
        self.field = field_


@dataclass(frozen=True)
class ParsedNode:
    """Semantic, redaction-aware view of one accepted VLESS URI."""

    uuid: str
    host: str
    port: int
    # "tls" | "reality"
    security: str
    # "tcp" | "ws" | "grpc" (type=raw is normalized to tcp)
    network: str
    # None when the link declares no flow; Vision otherwise.
    flow: str | None
    sni: str
    # Only REALITY nodes carry a public key.
    pbk: str | None
    sid: str | None
    fp: str | None
    fragment: str | None
    # REALITY spiderX camouflage path ("/" when the param is present but
    # empty, per the share-link spec).
    spx: str | None
    # Server requires the X25519-MLKEM768 post-quantum key share
    # (Xray-core v26.9.8+ REALITY handshake).
    support_x25519mlkem768: bool
    # WS transport: request path (required) and optional Host header.
    path: str | None
    host_header: str | None
    # gRPC transport: service name (required).
    service_name: str | None
    alpn: tuple[str, ...]
    allow_insecure: bool
    raw_uri: str = field(repr=False)

    @property
    def identity(self) -> str:
        """Stable tuple key for a node within an inline source."""
        return f"{self.uuid.lower()}|{self.host.lower()}|{self.port}"


def parse_vless_uri(uri: str) -> ParsedNode:
    """Parse one ``vless://`` URI; raise NodeParseError on any violation."""
    if "\n" in uri or "\r" in uri:
        raise NodeParseError("INVALID_INPUT", "Node URI must be a single line.")
    stripped = uri.strip()
    try:
        parts = urlsplit(stripped)
    except ValueError:
        raise NodeParseError("INVALID_INPUT", "URI is not well-formed.",
                             "uri") from None
    if parts.scheme.lower() != "vless":
        raise NodeParseError(
            "UNSUPPORTED_NODE", "Only vless:// node URIs are supported.", "uri"
        )
    if parts.username is None or ":" in (parts.username or ""):
        raise NodeParseError("INVALID_INPUT", "Node identity must be a UUID.",
                             "uri")
    if parts.password is not None:
        # VLESS carries no password: silently dropping userinfo after ':' would
        # misconvert a different protocol's share link.
        raise NodeParseError(
            "INVALID_INPUT",
            "VLESS URIs take a bare UUID identity, not user:password.",
            "uri",
        )
    try:
        node_uuid = str(_uuid.UUID(parts.username))
    except (ValueError, AttributeError):
        raise NodeParseError(
            "INVALID_INPUT", "Node identity must be a UUID.", "uri"
        ) from None
    if not parts.hostname:
        raise NodeParseError("INVALID_INPUT", "Server host is required.", "uri")
    try:
        port = parts.port
    except ValueError:
        raise NodeParseError(
            "INVALID_INPUT", "Server port must be 1-65535.", "uri"
        ) from None
    if port is None or not (1 <= port <= 65535):
        raise NodeParseError(
            "INVALID_INPUT", "Server port must be 1-65535.", "uri"
        )

    params = _parse_query(parts.query)
    for index, key in enumerate(params):
        if key not in ALLOWED_PARAMS:
            raise NodeParseError(
                "INVALID_INPUT",
                "URI carries an unsupported parameter.",
                f"query.{index}",
            )
        if key in UNEXPRESSIBLE_PARAMS:
            # Redaction-safe: the message names neither the value nor the URI.
            raise NodeParseError(
                "UNSUPPORTED_NODE",
                "This parameter cannot be represented in generated configs.",
                key,
            )

    security = params.get("security")
    if security is None:
        raise NodeParseError(
            "INVALID_INPUT", "security is required (tls or reality).",
            "security",
        )
    if security not in ("tls", "reality"):
        raise NodeParseError(
            "UNSUPPORTED_NODE",
            "Only security=tls or security=reality is supported.",
            "security",
        )

    raw_type = params.get("type", "tcp").lower()
    if raw_type not in ("tcp", "raw", "ws", "grpc"):
        raise NodeParseError(
            "UNSUPPORTED_NODE",
            "Only type=tcp/raw/ws/grpc transports are supported.",
            "type",
        )
    # type=raw is the XHTTP alias of plain TCP in the share-link spec.
    network = "tcp" if raw_type in ("tcp", "raw") else raw_type

    if security == "reality" and network == "ws":
        raise NodeParseError(
            "UNSUPPORTED_NODE",
            "WebSocket transport is not supported with REALITY.",
            "type",
        )

    flow = _parse_flow(params.get("flow"), security, network)

    encryption = params.get("encryption")
    if encryption is not None and encryption != "none":
        raise NodeParseError(
            "UNSUPPORTED_NODE",
            "Only encryption=none is supported.",
            "encryption",
        )
    header_type = params.get("headerType")
    if header_type is not None and header_type != "none":
        raise NodeParseError(
            "UNSUPPORTED_NODE",
            "Only headerType=none is supported.",
            "headerType",
        )

    if security == "tls":
        for key in sorted(REALITY_ONLY_PARAMS):
            if key in params:
                raise NodeParseError(
                    "UNSUPPORTED_NODE",
                    "Only applies to REALITY nodes.",
                    key,
                )

    for key, transports in TRANSPORT_PARAMS.items():
        if key in params and network not in transports:
            raise NodeParseError(
                "UNSUPPORTED_NODE",
                "Parameter does not apply to this transport.",
                key,
            )

    sni = params.get("sni")
    if not sni:
        raise NodeParseError("INVALID_INPUT", "sni is required.", "sni")
    if not _is_hostname(sni):
        raise NodeParseError(
            "INVALID_INPUT", "sni must be a hostname.", "sni"
        )

    pbk: str | None = None
    sid: str | None = None
    spx: str | None = None
    support_pq = False
    if security == "reality":
        pbk = params.get("pbk")
        if not pbk:
            raise NodeParseError(
                "INVALID_INPUT", "pbk is required for REALITY.", "pbk"
            )
        if not _is_reality_pubkey(pbk):
            raise NodeParseError(
                "INVALID_INPUT", "pbk must be a 32-byte base64url key.",
                "pbk",
            )
        raw_sid = params.get("sid")
        if raw_sid is not None and not re.fullmatch(r"[0-9a-fA-F]{1,16}", raw_sid):
            raise NodeParseError(
                "INVALID_INPUT", "sid must be 1-16 hex characters.", "sid"
            )
        sid = raw_sid.lower() if raw_sid else None
        raw_spx = params.get("spx")
        if raw_spx is not None and raw_spx != "" and not raw_spx.startswith("/"):
            raise NodeParseError(
                "INVALID_INPUT", "spx must be a path starting with '/'.",
                "spx",
            )
        # Empty spx means the default camouflage root path.
        spx = raw_spx or ("/" if raw_spx is not None else None)
        raw_pq = params.get("support-x25519mlkem768")
        if raw_pq is not None and raw_pq.lower() not in ("true", "false"):
            raise NodeParseError(
                "INVALID_INPUT",
                "support-x25519mlkem768 must be true or false.",
                "support-x25519mlkem768",
            )
        support_pq = (raw_pq or "").lower() == "true"

    fp = params.get("fp")
    if fp is not None and fp.lower() not in KNOWN_FINGERPRINTS:
        raise NodeParseError(
            "UNSUPPORTED_NODE", "Unsupported TLS fingerprint value.", "fp"
        )

    path = params.get("path") if network == "ws" else None
    if network == "ws" and not path:
        raise NodeParseError(
            "INVALID_INPUT", "path is required for WebSocket transport.",
            "path",
        )
    host_header = (params.get("host") or None) if network == "ws" else None
    service_name = (
        params.get("serviceName") if network == "grpc" else None
    )
    if network == "grpc" and not service_name:
        raise NodeParseError(
            "INVALID_INPUT", "serviceName is required for gRPC transport.",
            "serviceName",
        )

    alpn = _parse_alpn(params.get("alpn"))
    allow_insecure = _parse_allow_insecure(params.get("allowInsecure"))

    fragment = unquote(parts.fragment) if parts.fragment else None
    return ParsedNode(
        uuid=node_uuid,
        host=parts.hostname,
        port=port,
        security=security,
        network=network,
        flow=flow,
        sni=sni,
        pbk=pbk,
        sid=sid,
        fp=fp.lower() if fp else None,
        fragment=fragment,
        spx=spx,
        support_x25519mlkem768=support_pq,
        path=path,
        host_header=host_header,
        service_name=service_name,
        alpn=alpn,
        allow_insecure=allow_insecure,
        raw_uri=stripped,
    )


def _parse_flow(
    raw: str | None, security: str, network: str
) -> str | None:
    """Normalize/validate ``flow`` against the (security, network) matrix."""
    if raw is not None and raw not in _NO_FLOW and raw != _FLOW_VISION:
        raise NodeParseError(
            "UNSUPPORTED_NODE",
            "Only flow=xtls-rprx-vision is supported.",
            "flow",
        )
    vision = raw == _FLOW_VISION
    if security == "reality" and network == "tcp":
        if not vision:
            raise NodeParseError(
                "UNSUPPORTED_NODE",
                "flow=xtls-rprx-vision is required for REALITY over TCP.",
                "flow",
            )
        return _FLOW_VISION
    if security == "reality":
        # REALITY over gRPC: flow must be absent or empty.
        if raw not in (None, ""):
            raise NodeParseError(
                "UNSUPPORTED_NODE",
                "flow must be omitted for REALITY over gRPC.",
                "flow",
            )
        return None
    # TLS: Vision is allowed on TCP only, absent/empty/none otherwise.
    if network != "tcp" and vision:
        raise NodeParseError(
            "UNSUPPORTED_NODE",
            "flow=xtls-rprx-vision is not supported for this transport.",
            "flow",
        )
    return _FLOW_VISION if vision else None


def _parse_alpn(raw: str | None) -> tuple[str, ...]:
    """Comma-separated ALPN list; an empty list is a hard error."""
    if raw is None:
        return ()
    values = tuple(part.strip() for part in raw.split(",") if part.strip())
    if not values:
        raise NodeParseError(
            "INVALID_INPUT", "alpn must list at least one protocol.", "alpn"
        )
    return values


def _parse_allow_insecure(raw: str | None) -> bool:
    """true/1 → verify is skipped; false/0 → default; anything else errors."""
    if raw is None:
        return False
    value = raw.strip().lower()
    if value in ("true", "1"):
        return True
    if value in ("false", "0"):
        return False
    raise NodeParseError(
        "INVALID_INPUT", "allowInsecure must be true/false/1/0.",
        "allowInsecure",
    )


def _parse_query(query: str) -> dict[str, str]:
    """Strict query parsing: percent-decoded pairs, duplicates rejected."""
    params: dict[str, str] = {}
    if not query:
        return params
    for index, pair in enumerate(query.split("&")):
        if not pair:
            continue
        key, _, value = pair.partition("=")
        key = unquote(key)
        if key in params:
            raise NodeParseError(
                "INVALID_INPUT", "URI parameter is duplicated.",
                f"query.{index}",
            )
        params[key] = unquote(value)
    return params


def _is_hostname(value: str) -> bool:
    if len(value) > 253 or not value:
        return False
    for label in value.rstrip(".").split("."):
        if not label or len(label) > 63:
            return False
        if not re.fullmatch(r"[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?", label):
            return False
    return True


def _is_reality_pubkey(value: str) -> bool:
    if not re.fullmatch(r"[A-Za-z0-9_-]{40,48}", value):
        return False
    try:
        raw = base64.urlsafe_b64decode(value + "=" * (-len(value) % 4))
    except (binascii.Error, ValueError):
        return False
    return len(raw) == 32


def node_id_for(identity: str) -> str:
    """Deterministic node_id from the (uuid|host|port) identity."""
    return "n" + hashlib.sha256(identity.encode("utf-8")).hexdigest()[:15]


def masked_endpoint(host: str, port: int) -> str:
    """Redacted endpoint: structure (label count, port) only."""
    if ":" in host:  # IPv6 literal
        return f"[***]:{port}"
    labels = host.split(".")
    masked = ".".join(_mask_label(lb) for lb in labels)
    return f"{masked}:{port}"


def _mask_label(label: str) -> str:
    if len(label) <= 1:
        return "*"
    return label[0] + "***"

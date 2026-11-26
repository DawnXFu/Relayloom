"""Static capability table for the supported output formats.

Deliberately conservative (architecture §3): target behaviour that is not
statically verified is reported as a limitation, never silently emulated.
``capability_revision`` is stamped on every configuration version so drift
between capability sets and published artifacts is auditable.
"""

from __future__ import annotations

# Bumped whenever the emitter vocabulary or limitation surface changes.
CAPABILITY_REVISION = 9

LIMITS = {
    "max_nodes_per_source": 64,
    "max_uri_bytes": 8192,
    "max_request_bytes": 4_194_304,
}

_TARGETS = [
    {
        "output_format": "mihomo",
        "supported_platforms": ["windows", "android", "macos"],
        "scope": "Full rule/group/DNS vocabulary: ordered rules, rule sets, select/url-test groups, per-domain nameserver policy.",
        "static_validation": True,
        "client_validation": "unverified",
        "limitations": [
            "Rule sources must serve YAML matching their declared classical/domain/ipcidr behavior; source contents are not fetched or verified by the backend.",
            "Subscription sources are emitted as proxy-providers: the mihomo kernel fetches and refreshes the URL at runtime (interval 3600s), so node availability and updates happen outside this application.",
            "Generated YAML is validated statically only; client import and connectivity are unverified.",
        ],
        "capability_revision": CAPABILITY_REVISION,
    },
    {
        "output_format": "node_links",
        "supported_platforms": ["ipados", "macos", "android", "windows"],
        "scope": "Node import only: vless:// share links (nodes.txt + QR). Routing and DNS use the client's own configuration.",
        "static_validation": True,
        "client_validation": "unverified",
        "limitations": [
            "No .conf is generated; the shared policy does not apply to Shadowrocket.",
            "Import node links or QR images and use the client's own routing and DNS configuration.",
            "Node links are validated statically only; iPad import and connectivity are unverified.",
        ],
        "capability_revision": CAPABILITY_REVISION,
    },
    {
        "output_format": "singbox",
        "supported_platforms": ["windows", "android", "macos"],
        "scope": "Complete sing-box JSON policy export: ordered routing, strategy groups, DNS rules, and node snapshots.",
        "static_validation": True,
        "client_validation": "unverified",
        "limitations": [
            "Active rule sets require a sing-box rule-set URL (source JSON, or binary .srs); active GeoIP and IP no_resolve rules and PASS are unsupported.",
            "Only representable subscription nodes are included; skipped nodes receive per-node diagnostics and required group references fail the target.",
            "The active policy must use one default resolver; sing-box cannot preserve the configured redundancy of multiple resolvers and fails only this target when more than one is configured.",
            "Generated JSON is validated statically only; client import and connectivity are unverified.",
        ],
        "capability_revision": CAPABILITY_REVISION,
    },
]


# Per-format render semantics — the single source of truth consulted by the
# policy validator (core.policy), the output generation and
# the adapters (unsupported targets). Extend this table when a format gains
# or loses a capability; do not fork copies into other modules.
TARGET_RULES: dict[str, dict] = {
    "mihomo": {
        "policy_config": True,
        "display_name": "mihomo",
        # Document field that must hold the per-client fetch URL.
        "rule_set_url": "mihomo_url",
        "rule_set_label": "mihomo rule-provider URL",
        # rule_set behaviors emitted through a format the URL may not serve.
        "approximated_behaviors": frozenset(),
        "approximation_note": "",
        # Built-in targets with no mihomo equivalent.
        "unsupported_targets": frozenset(),
        # Whether the emitter can map private_domains onto a per-domain
        # nameserver policy and honour client_supported_proxy resolution.
        "per_domain_nameserver": True,
        "proxy_resolution_intent": True,
    },
    "node_links": {
        "policy_config": False,
        "display_name": "Node links",
    },
    "singbox": {
        "policy_config": True,
        "display_name": "sing-box",
        "rule_set_url": "singbox_url",
        "rule_set_label": "sing-box rule-set URL",
        "approximated_behaviors": frozenset(),
        "approximation_note": "",
        "unsupported_targets": frozenset({"PASS"}),
        "per_domain_nameserver": True,
        "proxy_resolution_intent": True,
    },
}

# The public capability table and the rule semantics must describe the same
# format set — drift here is a consistency bug, fail at import time.
assert {t["output_format"] for t in _TARGETS} == set(TARGET_RULES)


def output_formats() -> tuple[str, ...]:
    """Capability-table format order (single source for validators)."""
    return tuple(t["output_format"] for t in _TARGETS)


def capability_for(output_format: str) -> dict | None:
    for t in _TARGETS:
        if t["output_format"] == output_format:
            return t
    return None


def capabilities_document() -> dict:
    """The contract-shaped /capabilities body."""
    return {
        "targets": [dict(t) for t in _TARGETS],
        "limits": dict(LIMITS),
        "capability_revision": CAPABILITY_REVISION,
    }

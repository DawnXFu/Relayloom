"""Shared test fixtures.

All inputs here are synthetic: no real node URIs, subscriptions, credentials
or runtime files are used anywhere in the suite.
"""

from __future__ import annotations

import json
import uuid
from pathlib import Path

import pytest
import yaml
from fastapi.testclient import TestClient

from proxy_converter.web.app import create_app
from proxy_converter.web.settings import Settings

REPO_ROOT = Path(__file__).resolve().parents[2]
POLICY_TEMPLATES = REPO_ROOT / "desktop" / "src" / "features" / "policy" / "templates"
CONTRACT_PATH = REPO_ROOT / "contracts" / "openapi.yaml"
COPY_PATH = REPO_ROOT / "docs" / "design" / "api-contract.yaml"
DESKTOP_TYPES_PATH = (
    REPO_ROOT / "desktop" / "src" / "api" / "generated" / "openapi-types.ts"
)

ALLOWED_ORIGIN = "http://127.0.0.1:17681"
BAD_ORIGIN = "http://evil.example.invalid"


def personal_rules() -> list[dict]:
    doc = json.loads((POLICY_TEMPLATES / "personal.json").read_text(encoding="utf-8"))
    return doc["rules"]


def compose_personal(doc: dict) -> dict:
    """Splice the personal rule layer into a fixed template, like the desktop UI."""
    from proxy_converter.core.policy import _is_private_literal

    personal = personal_rules()
    key = lambda r: (r["type"], r.get("value"))  # noqa: E731
    personal_keys = {key(r) for r in personal}
    suffixes = [r["value"].lower() for r in personal if r["type"] == "domain_suffix"]

    def covered(value: str) -> bool:
        value = value.lower()
        return any(value == s or value.endswith("." + s) for s in suffixes)

    def local(rule: dict) -> bool:
        value = (rule.get("value") or "").lower()
        return _is_private_literal(rule) or (
            rule["type"] in {"domain", "domain_suffix"} and value in {"lan", "local"}
        )

    # A personal suffix that wins anyway makes the family's own literal for that
    # host dead weight, and the validator rejects un-matchable rules.
    rules = [
        dict(r) for r in doc["ordered_rules"]
        if key(r) not in personal_keys
        and not (r["type"] in {"domain", "domain_suffix"} and r.get("value") and covered(r["value"]))
    ]
    at = 0
    while at < len(rules) and local(rules[at]):
        at += 1
    seen = {key(r) for r in rules}
    extra = [dict(r) for r in personal if key(r) not in seen]
    rules[at:at] = extra
    return {**doc, "ordered_rules": rules}


@pytest.fixture(scope="session")
def contract() -> dict:
    with open(CONTRACT_PATH, encoding="utf-8") as f:
        return yaml.safe_load(f)


def app_settings(run_dir) -> Settings:
    return Settings(
        allowed_origin=ALLOWED_ORIGIN,
        allowed_hosts=("testserver", "127.0.0.1"),
        contract_path=str(CONTRACT_PATH),
        run_dir=str(run_dir),
    )


@pytest.fixture()
def rig(run_dir):
    """App factory with access to service test hooks; always joined on
    teardown so gated workers can never outlive the test."""
    apps = []

    def spawn(hooks: dict | None = None) -> TestClient:
        app = create_app(app_settings(run_dir))
        if hooks:
            app.state.generation.hooks.update(hooks)
        apps.append(app)
        return TestClient(app)

    yield spawn
    for app in apps:
        app.state.generation.abort()  # release gates, stop workers silently
        app.state.workspace.close()


@pytest.fixture()
def run_dir(tmp_path) -> Path:
    """Isolated backend data directory per test."""
    return tmp_path / "runtime"


@pytest.fixture()
def app(run_dir):
    settings = Settings(
        allowed_origin=ALLOWED_ORIGIN,
        allowed_hosts=("testserver", "127.0.0.1"),
        contract_path=str(CONTRACT_PATH),
        run_dir=str(run_dir),
    )
    return create_app(settings)


@pytest.fixture()
def client(app) -> TestClient:
    return TestClient(app)


@pytest.fixture()
def session(client: TestClient) -> tuple[TestClient, str]:
    """Client holding a bootstrapped pc_session + its CSRF token."""
    resp = client.get("/api/v1/session", headers={"Origin": ALLOWED_ORIGIN})
    assert resp.status_code == 200, resp.text
    return client, resp.json()["data"]["csrf_token"]


def h(origin: str = ALLOWED_ORIGIN) -> dict[str, str]:
    return {"Origin": origin}


def hw(csrf: str, origin: str = ALLOWED_ORIGIN) -> dict[str, str]:
    return {"Origin": origin, "X-CSRF-Token": csrf}


def idem() -> dict[str, str]:
    return {"Idempotency-Key": str(uuid.uuid4())}


# --- Synthetic payloads (fixture inputs only, never real data) ---

# Strict VLESS/TCP+REALITY+Vision inputs. UUID/pbk/sni are fabricated test
# values, not real credentials.
SYNTH_UUID = "11111111-2222-3333-4444-555555555555"
SYNTH_PBK = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE"
SYNTH_NODE_URI = (
    f"vless://{SYNTH_UUID}@node.example.invalid:443"
    f"?security=reality&flow=xtls-rprx-vision&type=tcp"
    f"&sni=cdn.example.invalid&pbk={SYNTH_PBK}&sid=ab#synth-node"
)
SYNTH_NODE_URI_2 = (
    "vless://66666666-7777-8888-9999-000000000000@other.example.invalid:8443"
    f"?security=reality&flow=xtls-rprx-vision&type=raw"
    f"&sni=edge.example.invalid&pbk={SYNTH_PBK}#synth-node-2"
)
SYNTH_NODE_URI_3 = (
    "vless://aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee@third.example.invalid:443"
    f"?security=reality&flow=xtls-rprx-vision&type=tcp"
    f"&sni=cdn.example.invalid&pbk={SYNTH_PBK}#synth-node-3"
)
SYNTH_NODE_URI_4 = (
    "vless://12345678-1234-4321-8765-1234567890ab@fourth.example.invalid:443"
    f"?security=reality&flow=xtls-rprx-vision&type=tcp"
    f"&sni=edge.example.invalid&pbk={SYNTH_PBK}#synth-node-4"
)

VALID_POLICY_DOC = {
    "version": "synth-v1",
    "groups": [],
    "ordered_rules": [{"type": "match", "target": "DIRECT"}],
    "dns_intent": {
        "default_resolvers": ["https://dns.example.invalid/resolve"],
        "private_domains": ["lan.example.invalid"],
        "proxy_resolution": "client_supported_proxy",
        "ipv6": False,
    },
    "rule_sources": [],
}


def policy_body(expected: int = 1) -> dict:
    return {"expected_revision": expected, "document": VALID_POLICY_DOC}


def generation_body() -> dict:
    return {"config_id": "config1", "config_revision": 1, "targets": ["mihomo"]}


def nodes_body() -> dict:
    return {
        "expected_revision": 1,
        "nodes": [{"alias": "synth", "uri": SYNTH_NODE_URI}],
    }

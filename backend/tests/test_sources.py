"""Issue #31 acceptance: subscription sources → proxy-providers → one shared
config, refresh semantics, provider namespacing, redaction and device
decoupling.

Every response body is a synthetic fixture under
``backend/tests/fixtures/providers/``; the fetch hook replaces the network, so
no test reaches a real airport. Credentials are fabricated.
"""
from __future__ import annotations

import hashlib
import io
import json
import re
import zipfile
from pathlib import Path

import pytest
import yaml

from conftest import SYNTH_NODE_URI, SYNTH_NODE_URI_2, SYNTH_UUID, h, hw
from test_generation import (
    add_inline_source,
    gen_body,
    get_version,
    post_gen,
    sources_revision,
    wait_task,
)

REPO_ROOT = Path(__file__).resolve().parents[2]
FIXTURES = Path(__file__).resolve().parent / "fixtures" / "providers"

SUB_A = "https://airport-a.example.invalid/api/v1/client/subscribe?token=synthetic-token-a"
SUB_B = "https://airport-b.example.invalid/api/v1/client/subscribe?token=synthetic-token-b"

# The five accepted subscription response shapes (issue #31 acceptance).
FIXTURE_FORMATS = {
    "json": "json_proxies.json",
    "yaml": "proxies_section.yaml",
    "clash": "clash_config.yaml",
    "base64": "base64_uris.txt",
    "raw": "raw_uris.txt",
}


def fixture_text(name: str) -> str:
    return (FIXTURES / FIXTURE_FORMATS[name]).read_text(encoding="utf-8")


def set_fetch(client, mapping: dict[str, str]) -> list[str]:
    """Install a fake fetch hook; records every requested URL."""
    calls: list[str] = []

    def fetch(url: str) -> str:
        calls.append(url)
        if url not in mapping:
            raise AssertionError(f"unexpected subscription URL {url!r}")
        value = mapping[url]
        if isinstance(value, Exception):
            raise value
        return value

    client.app.state.sources.hooks["fetch"] = fetch
    return calls


def create_subscription(client, csrf, *, name="airport", url=SUB_A) -> dict:
    resp = client.post(
        "/api/v1/sources",
        headers=hw(csrf),
        json={"kind": "subscription", "name": name, "url": url},
    )
    assert resp.status_code == 201, resp.text
    return resp.json()["data"]


def refresh(client, csrf, source_id) -> dict:
    resp = client.post(f"/api/v1/sources/{source_id}/refresh", headers=hw(csrf))
    assert resp.status_code == 200, resp.text
    return resp.json()["data"]


def patch_source(client, csrf, source: dict, **changes) -> dict:
    body = {"expected_revision": source["revision"], **changes}
    resp = client.patch(
        f"/api/v1/sources/{source['id']}", headers=hw(csrf), json=body
    )
    assert resp.status_code == 200, resp.text
    return resp.json()["data"]


def generate(client, csrf) -> dict:
    resp = post_gen(client, csrf, gen_body())
    assert resp.status_code == 202, resp.text
    task = wait_task(client, resp.json()["data"]["id"])
    assert task["state"] == "succeeded", task
    return get_version(client, task["version_id"])


def download_artifact(client, release: dict, kind: str) -> bytes:
    artifact = next(a for a in release["artifacts"] if a["kind"] == kind)
    resp = client.get(
        f"/api/v1/versions/{release['id']}/artifacts/{artifact['id']}", headers=h()
    )
    assert resp.status_code == 200, resp.text
    return resp.content


# ---------------------------------------------------------------------------
# subscription → proxy-providers → generated YAML


@pytest.mark.parametrize("fmt", sorted(FIXTURE_FORMATS))
def test_subscription_formats_refresh_and_render_provider(session, fmt) -> None:
    """All five response shapes parse into preview nodes and one provider."""
    client, csrf = session
    source = create_subscription(client, csrf)
    calls = set_fetch(client, {SUB_A: fixture_text(fmt)})

    # No cache yet: the source is usable (the kernel fetches it) but preview
    # carries no nodes until an explicit refresh.
    assert source["node_count"] == 0
    assert source["preview"] == {"fetched_at": None, "error": None, "nodes": []}
    assert source["masked_url"] == "https://airport-a.example.invalid/…"
    assert "synthetic-token-a" not in json.dumps(source)

    refreshed = refresh(client, csrf, source["id"])
    assert calls == [SUB_A]
    assert refreshed["preview"]["error"] is None
    assert refreshed["preview"]["fetched_at"]
    nodes = refreshed["preview"]["nodes"]
    assert nodes, f"{fmt} fixture produced no nodes"
    for node in nodes:
        assert set(node) == {"name", "type", "masked_endpoint"}
        assert node["name"]
        assert node["masked_endpoint"]
        assert "example.invalid:443" not in node["masked_endpoint"] or node[
            "masked_endpoint"
        ].startswith("***")
    assert refreshed["node_count"] == len(nodes)
    assert refreshed["revision"] == source["revision"] + 1

    release = generate(client, csrf)
    config = yaml.safe_load(download_artifact(client, release, "mihomo_yaml"))

    providers = config["proxy-providers"]
    assert list(providers) == [source["id"]]
    provider = providers[source["id"]]
    assert provider["type"] == "http"
    assert provider["url"] == SUB_A
    assert provider["path"] == f"./providers/{source['id']}.yaml"
    assert provider["interval"] == 3600
    assert "filter" not in provider
    assert provider["override"]["additional-prefix"] == "[airport] "
    # Subscription nodes stay kernel-side: they are not copied into proxies.
    assert {n["name"] for n in config["proxies"]} == set()
    group = next(g for g in config["proxy-groups"] if g["name"] == "PROXY")
    assert group["use"] == [source["id"]]


def test_provider_node_changes_keep_purpose_groups_resolvable(session) -> None:
    """#35: purpose groups follow the provider, never hardcoded node names.

    Refresh the same subscription twice with two different node sets.  Both
    generations must succeed, every purpose group must keep ``use:`` pointing
    at the provider, and neither old nor new provider node names may appear
    inside a group (they stay kernel-side).
    """
    client, csrf = session
    source = create_subscription(client, csrf, name="airport-nodes")
    set_fetch(client, {SUB_A: fixture_text("json")})
    first = refresh(client, csrf, source["id"])["preview"]["nodes"]
    first_names = {node["name"] for node in first}
    assert first_names == {"JSON-HK-01", "JSON-US-01"}

    purpose = ("AI", "STREAMING", "SOCIAL", "DEV", "GAME")
    config = yaml.safe_load(
        download_artifact(client, generate(client, csrf), "mihomo_yaml")
    )
    groups = {g["name"]: g for g in config["proxy-groups"]}
    for name in purpose:
        assert groups[name]["use"] == [source["id"]]
        assert groups[name]["proxies"] == [f"{name}-AUTO"]
        assert not (set(groups[name]["proxies"]) & first_names)
    assert not ({node["name"] for node in config["proxies"]} & first_names)

    set_fetch(client, {SUB_A: fixture_text("yaml")})
    second = refresh(client, csrf, source["id"])["preview"]["nodes"]
    second_names = {node["name"] for node in second}
    assert second_names == {"YAML-HK-01", "YAML-JP-01"}
    assert second_names.isdisjoint(first_names)
    config = yaml.safe_load(
        download_artifact(client, generate(client, csrf), "mihomo_yaml")
    )
    groups = {g["name"]: g for g in config["proxy-groups"]}
    for name in purpose:
        assert groups[name]["use"] == [source["id"]]
        assert groups[name]["proxies"] == [f"{name}-AUTO"]
        assert not (set(groups[name]["proxies"]) & (first_names | second_names))


def test_inline_nodes_render_next_to_provider(session) -> None:
    """Inline sources stay local proxies; subscriptions contribute use:."""
    client, csrf = session
    inline = add_inline_source(
        client, csrf, [{"alias": "inline-hk", "uri": SYNTH_NODE_URI}],
        name="self-hosted",
    )
    source = create_subscription(client, csrf, name="airport-a")
    set_fetch(client, {SUB_A: fixture_text("json")})
    refresh(client, csrf, source["id"])

    config = yaml.safe_load(
        download_artifact(client, generate(client, csrf), "mihomo_yaml")
    )
    assert [n["name"] for n in config["proxies"]] == ["inline-hk"]
    group = next(g for g in config["proxy-groups"] if g["name"] == "PROXY")
    # The seeded policy's PROXY group is [AUTO, source_nodes]; only the
    # symbolic member expands to the inline node.
    assert group["proxies"] == ["AUTO", "inline-hk"]
    assert group["use"] == [source["id"]]
    assert config["proxy-providers"][source["id"]]["override"][
        "additional-prefix"
    ] == "[airport-a] "
    assert inline["node_count"] == 1


def test_two_subscriptions_with_same_node_names_stay_distinct(session) -> None:
    """Namespace = provider id + additional-prefix, asserted as strings."""
    client, csrf = session
    a = create_subscription(client, csrf, name="Airport A", url=SUB_A)
    b = create_subscription(client, csrf, name="Airport B", url=SUB_B)
    set_fetch(client, {SUB_A: fixture_text("json"), SUB_B: fixture_text("json")})
    a = refresh(client, csrf, a["id"])
    b = refresh(client, csrf, b["id"])
    assert {n["name"] for n in a["preview"]["nodes"]} == {"JSON-HK-01", "JSON-US-01"}
    assert {n["name"] for n in b["preview"]["nodes"]} == {"JSON-HK-01", "JSON-US-01"}

    config = yaml.safe_load(
        download_artifact(client, generate(client, csrf), "mihomo_yaml")
    )
    providers = config["proxy-providers"]
    assert set(providers) == {a["id"], b["id"]}
    assert providers[a["id"]]["path"] != providers[b["id"]]["path"]
    assert providers[a["id"]]["override"]["additional-prefix"] == "[Airport A] "
    assert providers[b["id"]]["override"]["additional-prefix"] == "[Airport B] "
    group = next(g for g in config["proxy-groups"] if g["name"] == "PROXY")
    assert set(group["use"]) == {a["id"], b["id"]}


def test_exclusion_lands_in_provider_filter(session) -> None:
    client, csrf = session
    source = create_subscription(client, csrf)
    set_fetch(client, {SUB_A: fixture_text("json")})
    source = refresh(client, csrf, source["id"])
    source = patch_source(client, csrf, source, excluded=["JSON-HK-01", "HK-omit`1"])
    assert source["excluded"] == ["JSON-HK-01", "HK-omit`1"]

    config = yaml.safe_load(
        download_artifact(client, generate(client, csrf), "mihomo_yaml")
    )
    provider = config["proxy-providers"][source["id"]]
    # A raw backtick is an invalid escape in Go's regexp (RE2); the filter must
    # emit the hex escape or the kernel cannot compile the exclude-filter.
    assert provider["exclude-filter"] == "^(?:JSON\\-HK\\-01|HK\\-omit\\x601)$"


def test_region_allowlists_reach_shared_artifacts(session) -> None:
    client, csrf = session
    airport = create_subscription(client, csrf)
    calls = set_fetch(client, {SUB_A: "proxies: []\n"})
    inline = add_inline_source(client, csrf, [
        {"alias": "香港自建", "uri": SYNTH_NODE_URI},
        {"alias": "unknown-01", "uri": SYNTH_NODE_URI_2},
    ])
    old_revision = sources_revision(client)
    airport = patch_source(client, csrf, airport, regions=[" hk ", "US", "HK"])
    inline = patch_source(client, csrf, inline, regions=["HK"])
    assert airport["regions"] == ["HK", "US"]
    assert sources_revision(client) == old_revision + 2
    assert len(inline["nodes"]) == 2

    invalid = client.patch(
        f"/api/v1/sources/{airport['id']}", headers=hw(csrf),
        json={"expected_revision": airport["revision"], "regions": ["MARS"]},
    )
    assert invalid.status_code == 422
    assert "REGION_UNKNOWN" in invalid.text
    assert sources_revision(client) == old_revision + 2

    # Mihomo-only generation leaves subscription fetching to the kernel; the
    # provider still carries the config-bound region filter.
    release = generate(client, csrf)
    config = yaml.safe_load(download_artifact(client, release, "mihomo_yaml"))
    whitelist = re.compile(config["proxy-providers"][airport["id"]]["filter"])
    assert all(whitelist.search(name) for name in ["香港01", "hk01", "US East"])
    assert not any(whitelist.search(name) for name in ["JP-01", "RUS", "node-01"])
    assert [proxy["name"] for proxy in config["proxies"]] == ["香港自建"]
    assert calls == []

    patch_source(client, csrf, airport, regions=[])
    patch_source(client, csrf, inline, regions=[])
    config = yaml.safe_load(
        download_artifact(client, generate(client, csrf), "mihomo_yaml")
    )
    assert "filter" not in config["proxy-providers"][airport["id"]]
    assert {proxy["name"] for proxy in config["proxies"]} == {"香港自建", "unknown-01"}
    assert calls == []


# ---------------------------------------------------------------------------
# refresh semantics


def test_refresh_failure_keeps_previous_nodes_and_reports_error(session) -> None:
    from proxy_converter.core.subscriptions import SubscriptionParseError

    client, csrf = session
    source = create_subscription(client, csrf)
    set_fetch(client, {SUB_A: fixture_text("yaml")})
    source = refresh(client, csrf, source["id"])
    good = [n["name"] for n in source["preview"]["nodes"]]
    assert good == ["YAML-HK-01", "YAML-JP-01"]

    set_fetch(
        client,
        {SUB_A: SubscriptionParseError("SUBSCRIPTION_HTTP",
                                       "The subscription server returned HTTP 503.")},
    )
    failed = refresh(client, csrf, source["id"])
    assert failed["preview"]["error"] == {
        "code": "SUBSCRIPTION_HTTP",
        "message": "The subscription server returned HTTP 503.",
    }
    assert [n["name"] for n in failed["preview"]["nodes"]] == good

    set_fetch(client, {SUB_A: "not a subscription"})
    parsed_badly = refresh(client, csrf, source["id"])
    assert parsed_badly["preview"]["error"]["code"] == "SUBSCRIPTION_PARSE"
    assert [n["name"] for n in parsed_badly["preview"]["nodes"]] == good

    set_fetch(client, {SUB_A: fixture_text("clash")})
    recovered = refresh(client, csrf, source["id"])
    assert recovered["preview"]["error"] is None
    assert {n["name"] for n in recovered["preview"]["nodes"]} == {
        "CLASH-SG-01", "CLASH-DE-01",
    }


def test_subscription_mutations_require_subscription_kind(session) -> None:
    client, csrf = session
    inline = add_inline_source(
        client, csrf, [{"alias": "only", "uri": SYNTH_NODE_URI}]
    )
    resp = client.post(f"/api/v1/sources/{inline['id']}/refresh", headers=hw(csrf))
    assert resp.status_code == 422, resp.text


# ---------------------------------------------------------------------------
# redaction


def test_subscription_url_and_node_credentials_never_leak(session, run_dir) -> None:
    client, csrf = session
    source = create_subscription(client, csrf)
    set_fetch(client, {SUB_A: fixture_text("raw")})
    source = refresh(client, csrf, source["id"])
    add_inline_source(
        client, csrf, [{"alias": "inline", "uri": SYNTH_NODE_URI}], name="inline"
    )

    for response in (
        client.get("/api/v1/sources", headers=h()),
        client.get(f"/api/v1/sources/{source['id']}", headers=h()),
        client.post(f"/api/v1/sources/{source['id']}/refresh", headers=hw(csrf)),
    ):
        assert response.status_code in (200, 404), response.text
        text = response.text
        assert "synthetic-token-a" not in text
        assert "api/v1/client/subscribe" not in text
        assert SYNTH_UUID not in text
        assert "11111111-2222-3333-4444-555555555555" not in text

    state_text = (Path(run_dir) / "state.json").read_text(encoding="utf-8")
    assert "synthetic-token-a" not in state_text
    assert SYNTH_UUID not in state_text
    assert SYNTH_NODE_URI not in state_text
    assert "node.example.invalid" not in state_text
    assert SUB_A not in state_text


# ---------------------------------------------------------------------------
# device decoupling


def test_zero_device_version_has_one_mihomo_artifact_and_stable_bundle(session) -> None:
    client, csrf = session
    add_inline_source(
        client, csrf,
        [
            {"alias": "shared-1", "uri": SYNTH_NODE_URI},
            {"alias": "shared-2", "uri": SYNTH_NODE_URI_2},
        ],
    )
    assert "devices" not in client.app.state.workspace.state
    release = generate(client, csrf)

    yamls = [a for a in release["artifacts"] if a["kind"] == "mihomo_yaml"]
    assert len(yamls) == 1
    assert yamls[0]["target"] == "mihomo"

    first = client.get(f"/api/v1/versions/{release['id']}/bundle", headers=h())
    second = client.get(f"/api/v1/versions/{release['id']}/bundle", headers=h())
    assert first.status_code == second.status_code == 200
    assert first.content == second.content
    assert hashlib.sha256(first.content).hexdigest() == hashlib.sha256(second.content).hexdigest()
    with zipfile.ZipFile(io.BytesIO(first.content)) as bundle:
        assert {Path(name).name for name in bundle.namelist()} == {
            artifact["filename"] for artifact in release["artifacts"]
        }

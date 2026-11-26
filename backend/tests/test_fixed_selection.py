"""#35 AC4: fixed-selection semantics — the structural preconditions.

A purpose group is ``select``; the client may pin ("fix") any member. What
happens when that member disappears is decided by the group's member order and
by ``profile.store-selected``: mihomo falls back to the *first remaining
member* and persists selections in its cache. This file pins the generated
shape those semantics rely on:

* every ``select`` group keeps its ``<G>-AUTO`` speed-test subgroup as the
  *first* member, so losing a pinned node lands back on the group's AUTO;
* ``profile.store-selected`` stays on, so selections survive kernel restarts;
* the AUTO subgroups are ``url-test`` (auto picks within the limited
  candidates), and no group pins a fixed node by itself.

The behavioural guarantees (deleted node -> AUTO, same-name node returns ->
restored, subscription-cache reload keeps the selection, a fresh client does
not inherit it) are proven against a real kernel in
``desktop/scripts/kernel-handshake/check-fixed-selection.py``; the conclusions
live in README.
"""
from __future__ import annotations

import yaml

from conftest import h
from test_generation import source_with_nodes, gen_body, get_version, post_gen, wait_task
from test_policy import get_current


def _generated_config(client, csrf) -> dict:
    device = source_with_nodes(client, csrf)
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


def test_selections_persist_across_kernel_restarts(session) -> None:
    """store-selected is the persistence channel for a pinned node."""
    client, csrf = session
    config = _generated_config(client, csrf)
    assert config["profile"]["store-selected"] is True


def test_every_select_group_falls_back_to_its_auto_group(session) -> None:
    """A pinned member that disappears must land on the group's AUTO, so the
    AUTO subgroup has to be the first member of every select group."""
    client, csrf = session
    config = _generated_config(client, csrf)
    groups = {g["name"]: g for g in config["proxy-groups"]}
    autos = {n for n, g in groups.items() if g["type"] == "url-test"}
    assert autos, "the shipped policy defines speed-test AUTO groups"
    selects = {n: g for n, g in groups.items() if g["type"] == "select"}
    assert selects, "the shipped policy defines client-selectable groups"
    for name, group in selects.items():
        first = group["proxies"][0]
        assert first in autos, (
            f"{name}'s first member must be its AUTO speed-test group: losing "
            "a pinned node falls back to the first member, i.e. back to AUTO"
        )
        assert group["proxies"].count(first) == 1
    for auto in autos:
        owner = auto.removesuffix("-AUTO")
        assert owner in selects or auto == "AUTO", f"{auto} is orphaned"

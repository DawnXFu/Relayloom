"""Version artifact filenames and download headers stay deterministic and safe."""

from __future__ import annotations

import re
from pathlib import Path
from urllib.parse import quote, unquote

import pytest

from conftest import SYNTH_NODE_URI, SYNTH_NODE_URI_2, h
from proxy_converter.adapters.common import safe_filename_stem
from test_generation import gen_body, get_version, post_gen, source_with_nodes, wait_task

_PARAMS = re.compile(r'(?P<key>filename\*?)=(?P<value>"(?:[^"\\]|\\.)*"|[^;]+)')


def _generate(client, csrf, sources):
    response = post_gen(client, csrf, gen_body(sources))
    assert response.status_code == 202, response.text
    task = wait_task(client, response.json()["data"]["id"])
    assert task["state"] == "succeeded", task
    return get_version(client, task["version_id"])


def _download(client, version, artifact):
    return client.get(
        f"/api/v1/versions/{version['id']}/artifacts/{artifact['id']}", headers=h()
    )


@pytest.mark.parametrize(
    ("raw", "expected"),
    [
        ("东京节点", "东京节点"),
        ("my  node", "my node"),
        ("a/b\\c", "a-b-c"),
        ("a\x00b\x07c", "abc"),
        ('a<b>c:d"e|f?g*h', "a-b-c-d-e-f-g-h"),
        ("  .hidden.  ", "hidden"),
        ("ＡＢＣ", "ABC"),
        ("CON", "_CON"),
        ("NUL", "_NUL"),
    ],
)
def test_safe_filename_stem_matrix(raw: str, expected: str) -> None:
    assert safe_filename_stem(raw, "node-fallback") == expected


@pytest.mark.parametrize("raw", ["", "   ", "...", "///", '<?*>"|:'])
def test_safe_filename_stem_falls_back_only_when_empty(raw: str) -> None:
    assert safe_filename_stem(raw, "node-fallback") == "node-fallback"


def test_safe_filename_stem_caps_length_and_drops_separators() -> None:
    assert safe_filename_stem("设" * 200, "node-fallback") == "设" * 64
    for raw in ("../x", "..\\x", "/etc/passwd", "C:\\Windows\\x"):
        stem = safe_filename_stem(raw, "node-fallback")
        assert "/" not in stem and "\\" not in stem and not stem.startswith(".")


def test_config_version_artifacts_have_stable_names_and_contained_paths(session, run_dir) -> None:
    client, csrf = session
    first = source_with_nodes(client, csrf, name="../../etc/passwd")
    second = source_with_nodes(client, csrf, name="东京来源", uris=[SYNTH_NODE_URI_2])
    version = _generate(client, csrf, [first, second])
    assert [artifact["filename"] for artifact in version["artifacts"]] == ["shared-config.yaml"]
    assert "device_id" not in version["artifacts"][0]
    base = (Path(run_dir) / "releases" / version["id"]).resolve()
    files = [item for item in base.rglob("*") if item.is_file()]
    assert len(files) == 1
    assert files[0].relative_to(base).parts[:2] == ("mihomo", "shared")
    response = _download(client, version, version["artifacts"][0])
    assert response.status_code == 200, response.text
    params = dict((match.group("key"), match.group("value").strip('"'))
                  for match in _PARAMS.finditer(response.headers["content-disposition"]))
    assert params["filename"] == "shared-config.yaml"
    assert params["filename*"] == "UTF-8''" + quote("shared-config.yaml", safe="")


def test_source_alias_cannot_inject_content_disposition(session) -> None:
    client, csrf = session
    source = source_with_nodes(client, csrf, name="safe", uris=[SYNTH_NODE_URI])
    version = _generate(client, csrf, [source])
    artifact = version["artifacts"][0]
    response = _download(client, version, artifact)
    disposition = response.headers["content-disposition"]
    assert "\r" not in disposition and "\n" not in disposition
    assert disposition.isascii()
    assert unquote(disposition.split("filename*=UTF-8''", 1)[1]) == artifact["filename"]


def test_regeneration_keeps_names_but_uses_new_artifact_ids(session) -> None:
    client, csrf = session
    source = source_with_nodes(client, csrf)
    first = _generate(client, csrf, [source])
    second = _generate(client, csrf, [source])
    assert first["id"] != second["id"]
    assert {a["filename"] for a in first["artifacts"]} == {
        a["filename"] for a in second["artifacts"]
    }
    assert {a["id"] for a in first["artifacts"]} != {
        a["id"] for a in second["artifacts"]
    }

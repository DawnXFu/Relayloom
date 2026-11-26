"""Contract parity: the served OpenAPI is contracts/openapi.yaml verbatim,
every declared operation is mounted, and generated artifacts stay in sync."""

from __future__ import annotations

from openapi_spec_validator import validate

from conftest import CONTRACT_PATH, COPY_PATH, DESKTOP_TYPES_PATH

METHODS = {"get", "post", "put", "patch", "delete"}


def contract_operations(contract: dict) -> list[tuple[str, str, str]]:
    ops = []
    for path, item in contract["paths"].items():
        for method, op in item.items():
            if method in METHODS:
                ops.append((path, method.upper(), op["operationId"]))
    return ops


def test_contract_is_valid_openapi_31(contract: dict) -> None:
    validate(contract)
    assert contract["openapi"].startswith("3.1")


def test_contract_matrix_is_21_paths_33_operations(contract: dict) -> None:
    ops = contract_operations(contract)
    assert len(contract["paths"]) == 21
    assert len(ops) == 33


def test_every_operation_declares_501_placeholder(contract: dict) -> None:
    for path, method, op_id in contract_operations(contract):
        op = contract["paths"][path][method.lower()]
        if op_id in ("getHealth", "getSession"):
            continue
        assert "501" in op["responses"], f"{op_id} missing 501 placeholder response"


def test_app_routes_match_contract_operations(contract: dict, app) -> None:
    expected = {(p, m): op for p, m, op in contract_operations(contract)}
    mounted = {}
    for route in app.routes:
        path = getattr(route, "path", "")
        if not path.startswith("/api/v1"):
            continue
        for method in getattr(route, "methods", set()):
            mounted.setdefault((path, method), []).append(getattr(route, "operation_id", None))
    for key, op_id in expected.items():
        assert key in mounted, f"contract operation {op_id} {key} has no mounted route"
    for key, op_ids in mounted.items():
        assert key in expected, f"mounted route {key} {op_ids} is not in the contract"


def test_operation_ids_match_route_implementations(contract: dict, app) -> None:
    expected = {(p, m): op for p, m, op in contract_operations(contract)}
    for route in app.routes:
        path = getattr(route, "path", "")
        if not path.startswith("/api/v1"):
            continue
        op_id = getattr(route, "operation_id", None)
        for method in getattr(route, "methods", set()):
            assert expected.get((path, method)) == op_id


def test_served_openapi_equals_contract(client, contract: dict) -> None:
    resp = client.get("/openapi.json")
    assert resp.status_code == 200
    assert resp.json() == contract


def test_design_copy_is_byte_identical() -> None:
    assert CONTRACT_PATH.read_bytes() == COPY_PATH.read_bytes()


def test_desktop_types_reference_contract(contract: dict) -> None:
    """All 33 contract operationIds must appear in the generated TS types.

    A missing generated file is a hard failure: `npm run contract:gen` must
    have run before this suite, and drift between contract and desktop types
    is what this test exists to catch.
    """
    assert DESKTOP_TYPES_PATH.exists(), (
        f"desktop types not generated: {DESKTOP_TYPES_PATH} "
        "(run `npm run contract:gen` in desktop/)"
    )
    content = DESKTOP_TYPES_PATH.read_text(encoding="utf-8")
    for path, method, op_id in contract_operations(contract):
        assert f'operations["{op_id}"]' in content, (
            f"{method} {path} ({op_id}) missing from generated openapi-types.ts"
        )


def test_capability_output_format_is_the_emitter_vocabulary(contract: dict) -> None:
    """``output_format`` is a closed enum, not a free-form string.

    A typo such as ``"node_link"`` must be rejected by the contract, the DTO
    and the generated TS union instead of round-tripping silently. The legal
    set is the emitter vocabulary itself (``shared.capabilities.TARGET_RULES``,
    the table generation actually renders from), so this test is what keeps the
    reviewed contract, the pydantic DTO and that table from drifting apart.
    """
    from typing import get_args

    from proxy_converter.shared.capabilities import TARGET_RULES
    from proxy_converter.web.schemas import TargetCapability

    declared = contract["components"]["schemas"]["TargetCapability"]["properties"][
        "output_format"
    ].get("enum")
    assert declared == ["mihomo", "node_links", "singbox"]

    dto = get_args(TargetCapability.model_fields["output_format"].annotation)
    generated = DESKTOP_TYPES_PATH.read_text(encoding="utf-8")
    assert tuple(declared) == dto == tuple(TARGET_RULES)
    assert 'output_format: "mihomo" | "node_links" | "singbox";' in generated


def test_generation_target_schema_matches_registered_capabilities(
    contract: dict,
) -> None:
    from typing import get_args

    from proxy_converter.shared.capabilities import output_formats
    from proxy_converter.web.schemas import (
        TargetId,
        TargetRun,
        TaskState,
        VersionArtifact,
    )

    expected_targets = output_formats()
    expected_target_states = (
        "queued",
        "running",
        "succeeded",
        "failed",
        "cancelled",
        "interrupted",
    )
    schemas = contract["components"]["schemas"]
    target_ids = schemas["TargetId"]["enum"]
    target_states = schemas["TargetRun"]["properties"]["state"]["enum"]

    assert tuple(target_ids) == expected_targets
    assert get_args(TargetId) == expected_targets
    assert tuple(target_states) == expected_target_states
    assert (
        get_args(TargetRun.model_fields["state"].annotation)
        == expected_target_states
    )
    assert "partial" in get_args(TaskState)

    artifact_kinds = get_args(VersionArtifact.model_fields["kind"].annotation)
    contract_artifact_kinds = (
        schemas["VersionArtifact"]["properties"]["kind"]["enum"]
    )
    assert "singbox_json" in artifact_kinds
    assert "singbox_json" in contract_artifact_kinds

    generated = DESKTOP_TYPES_PATH.read_text(encoding="utf-8")
    assert 'TargetId: "mihomo" | "node_links" | "singbox";' in generated
    target_run = (
        generated.split("TargetRun: {", maxsplit=1)[1]
        .split("};", maxsplit=1)[0]
    )
    task = (
        generated.split("GenerationTask: {", maxsplit=1)[1]
        .split("};", maxsplit=1)[0]
    )
    version_artifact = (
        generated.split("VersionArtifact: {", maxsplit=1)[1]
        .split("};", maxsplit=1)[0]
    )
    assert (
        'state: "queued" | "running" | "succeeded" | "failed" '
        '| "cancelled" | "interrupted";'
    ) in target_run
    assert (
        'state: "queued" | "running" | "succeeded" | "partial" '
        '| "failed" | "cancelled" | "interrupted";'
    ) in task
    assert (
        'kind: "mihomo_yaml" | "singbox_json" | "shadowrocket_conf" '
        '| "nodes_text" | "qr_png";'
    ) in version_artifact

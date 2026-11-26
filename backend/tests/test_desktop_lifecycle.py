"""Desktop bridge lifecycle (ticket #15 experiment surface).

Covers the *proposal-grade* additions the experiment needs:

- an additive, default-off runtime bearer token (``PC_RUNTIME_TOKEN``) that
  gates every ``/api/v1/*`` request except ``/api/v1/health`` and every
  ``/desktop/v1/*`` request; empty/whitespace tokens count as *unset* and the
  comparison is constant-time over bytes (a non-ASCII header is a clean 401);
- a desktop surface that is mounted *only* when a token is configured (the
  reviewed deployment answers 404 on the prefix, not 202) and that
  additionally requires the configured Origin;
- ``/api/v1/health`` staying public while carrying no identity field at all
  (identity proof is the token-bearing handshake);
- the ``/desktop/v1`` handshake / state / shutdown endpoints, where shutdown
  refuses (503 SHUTDOWN_UNAVAILABLE) instead of half-closing when the
  deployment installs no shutdown hook;
- the ``ExitGate`` that makes quit-vs-new-task admission atomic, and the
  worker teardown that frees its slot on *every* exit path (including the
  simulated crash and a failed thread start).

Default-off is asserted too: with no token configured the reviewed
session/CSRF gate behaves exactly as before. All fixtures are synthetic
(``.invalid`` hosts, ``1111...`` UUIDs); nothing here reads the real run
directory and nothing here is part of the reviewed business contract.
"""

from __future__ import annotations

import hashlib
import os
import threading
import time
import types
import uuid

import pytest
from conftest import (
    ALLOWED_ORIGIN,
    BAD_ORIGIN,
    CONTRACT_PATH,
    SYNTH_NODE_URI,
    h,
    hw,
)
from fastapi.testclient import TestClient
from test_placeholders import assert_error

from proxy_converter.application.exit_gate import ExitGate
from proxy_converter.shared.errors import ApiError, ErrorCode
from proxy_converter.web.app import create_app
from proxy_converter.web.settings import Settings

TOKEN = "pc-runtime-token-synthetic-0001"
OTHER_TOKEN = "pc-runtime-token-synthetic-0002"
INSTANCE_ID = "11111111-1111-4111-8111-111111111111"
SYNTH_SOURCE = "合成来源-实验"


def bearer(token: str = TOKEN, origin: str | None = ALLOWED_ORIGIN) -> dict[str, str]:
    """Bearer header for the desktop/business surface.

    Every ``/desktop/v1/*`` request must also carry the configured Origin
    (the launcher's main process sends it on *every* backend request), so it
    is included by default; pass ``origin=None`` to test that refusal.
    """
    headers = {"Authorization": f"Bearer {token}"}
    if origin is not None:
        headers["Origin"] = origin
    return headers


def install_hook(app) -> list[str]:
    """Install the launcher's shutdown hook; returns the call log.

    ``POST /desktop/v1/shutdown`` refuses with 503 SHUTDOWN_UNAVAILABLE while
    no hook is installed, so every test that expects an accepted shutdown has
    to install one first.
    """
    calls: list[str] = []
    app.state.request_shutdown = lambda: calls.append("stop")
    return calls


@pytest.fixture()
def secured(run_dir):
    """App factory with the runtime token + instance identity switched on."""
    apps = []

    def spawn(
        *,
        token: str | None = TOKEN,
        instance_id: str | None = INSTANCE_ID,
        hooks: dict | None = None,
    ) -> tuple[TestClient, object]:
        settings = Settings(
            allowed_origin=ALLOWED_ORIGIN,
            allowed_hosts=("testserver", "127.0.0.1"),
            contract_path=str(CONTRACT_PATH),
            run_dir=str(run_dir),
            runtime_token=token,
            instance_id=instance_id,
        )
        app = create_app(settings)
        if hooks:
            app.state.generation.hooks.update(hooks)
        apps.append(app)
        return TestClient(app), app

    yield spawn
    for app in apps:
        app.state.generation.abort()
        app.state.workspace.close()


# ---------------------------------------------------------------------------
# helpers


def login(client: TestClient) -> str:
    resp = client.get("/api/v1/session", headers={**h(), **bearer()})
    assert resp.status_code == 200, resp.text
    return resp.json()["data"]["csrf_token"]


def write_headers(csrf: str) -> dict[str, str]:
    return {**hw(csrf), **bearer()}


def seed_source(client: TestClient, csrf: str, name: str = "lifecycle-source") -> dict:
    created = client.post(
        "/api/v1/sources",
        headers=write_headers(csrf),
        json={"kind": "inline", "name": name,
              "nodes": [{"alias": "synth-node", "uri": SYNTH_NODE_URI}]},
    )
    assert created.status_code == 201, created.text
    return created.json()["data"]


def sources_revision(client: TestClient) -> int:
    resp = client.get("/api/v1/sources", headers={**h(), **bearer()})
    assert resp.status_code == 200, resp.text
    return resp.json()["data"]["revision"]


def policy_revision(client: TestClient) -> int:
    resp = client.get("/api/v1/policies/current", headers={**h(), **bearer()})
    assert resp.status_code == 200, resp.text
    return resp.json()["data"]["revision"]


def generation_request(client: TestClient, csrf: str) -> dict:
    sources = client.get("/api/v1/sources", headers={**h(), **bearer()})
    assert sources.status_code == 200, sources.text
    source_ids = tuple(source["id"] for source in sources.json()["data"]["items"])
    policy = policy_revision(client)
    cache = getattr(client.app.state, "_lifecycle_generation_configs", None)
    if cache is None:
        cache = {}
        client.app.state._lifecycle_generation_configs = cache
    cache_key = (source_ids, policy)
    config = cache.get(cache_key)
    if config is None:
        created = client.post(
            "/api/v1/configs",
            headers=write_headers(csrf),
            json={
                "name": f"lifecycle-{uuid.uuid4().hex[:10]}",
                "policy_revision": policy,
                "sources": [{"source_id": source_id} for source_id in source_ids],
            },
        )
        assert created.status_code == 201, created.text
        config = created.json()["data"]
        cache[cache_key] = config
    return {
        "config_id": config["id"],
        "config_revision": config["revision"],
        "targets": ["mihomo"],
        "retry_of": None,
    }


def post_generation(client: TestClient, csrf: str, _device: dict, key: str | None = None):
    return client.post(
        "/api/v1/generations",
        headers={**write_headers(csrf), "Idempotency-Key": key or str(uuid.uuid4())},
        json=generation_request(client, csrf),
    )


def seed_and_generate(client: TestClient, csrf: str) -> dict:
    """One inline source and one generation, asserting 202."""
    source = seed_source(client, csrf)
    created = post_generation(client, csrf, source)
    assert created.status_code == 202, created.text
    return created.json()["data"]


TERMINAL = frozenset({"succeeded", "partial", "failed", "cancelled", "interrupted"})

def wait_terminal(client: TestClient, task_id: str, timeout: float = 20.0) -> dict:
    deadline = time.monotonic() + timeout
    while True:
        resp = client.get(f"/api/v1/generations/{task_id}", headers={**h(), **bearer()})
        assert resp.status_code == 200, resp.text
        task = resp.json()["data"]
        if task["state"] in TERMINAL:
            return task
        assert time.monotonic() < deadline, f"task stayed {task['state']}"
        time.sleep(0.05)


# ---------------------------------------------------------------------------
# runtime bearer token


def test_health_is_public_and_carries_no_identity_field(secured) -> None:
    """The served contract declares status/version/active_generation only.

    Identity lives on the token-bearing handshake instead, so a public health
    probe can never be used to adopt — or fingerprint — a foreign service.
    """
    client, _ = secured()
    resp = client.get("/api/v1/health")
    assert resp.status_code == 200, resp.text
    data = resp.json()["data"]
    assert set(data) == {"status", "version", "active_generation"}
    assert "instance_id" not in resp.text
    assert data["status"] == "ready"


def test_health_is_identical_without_a_configured_identity(secured) -> None:
    client, _ = secured(token=None, instance_id=None)
    resp = client.get("/api/v1/health")
    assert resp.status_code == 200, resp.text
    assert set(resp.json()["data"]) == {"status", "version", "active_generation"}
    # ... and with no token there is no desktop surface to leak identity from.
    assert client.get("/desktop/v1/handshake", headers=bearer()).status_code == 404


def test_business_read_without_runtime_token_is_401(secured) -> None:
    client, _ = secured()
    login(client)  # a valid session is not enough without the token
    resp = client.get("/api/v1/sources", headers=h())
    assert_error(resp, 401, ErrorCode.RUNTIME_TOKEN_REQUIRED)


def test_business_read_with_wrong_runtime_token_is_401(secured) -> None:
    client, _ = secured()
    login(client)
    resp = client.get("/api/v1/sources", headers={**h(), **bearer(OTHER_TOKEN)})
    assert_error(resp, 401, ErrorCode.RUNTIME_TOKEN_REQUIRED)


def test_business_read_with_malformed_authorization_is_401(secured) -> None:
    client, _ = secured()
    login(client)
    resp = client.get(
        "/api/v1/sources", headers={**h(), "Authorization": f"Basic {TOKEN}"}
    )
    assert_error(resp, 401, ErrorCode.RUNTIME_TOKEN_REQUIRED)


def test_session_bootstrap_requires_runtime_token(secured) -> None:
    client, _ = secured()
    resp = client.get("/api/v1/session", headers=h())
    assert_error(resp, 401, ErrorCode.RUNTIME_TOKEN_REQUIRED)


def test_write_reaches_the_business_layer_with_token(secured) -> None:
    client, _ = secured()
    csrf = login(client)
    source = seed_source(client, csrf)
    assert source["name"] == "lifecycle-source"
    listed = client.get("/api/v1/sources", headers={**h(), **bearer()})
    assert listed.status_code == 200, listed.text
    assert [row["id"] for row in listed.json()["data"]["items"]] == [source["id"]]


def test_no_configured_token_keeps_the_reviewed_gate(client) -> None:
    """Default-off: an unconfigured runtime token changes nothing."""
    resp = client.get("/api/v1/sources", headers=h())
    assert_error(resp, 401, "SESSION_REQUIRED")


# ---------------------------------------------------------------------------
# instance identity handshake


def test_handshake_requires_the_runtime_token(secured) -> None:
    client, _ = secured()
    resp = client.get("/desktop/v1/handshake")
    assert_error(resp, 401, ErrorCode.RUNTIME_TOKEN_REQUIRED)


def test_handshake_reports_identity_and_contract_digest(secured) -> None:
    client, _ = secured()
    resp = client.get("/desktop/v1/handshake", headers=bearer())
    assert resp.status_code == 200, resp.text
    data = resp.json()["data"]
    assert data["instance_id"] == INSTANCE_ID
    assert data["pid"] == os.getpid()
    assert isinstance(data["version"], str) and data["version"]
    expected = hashlib.sha256(CONTRACT_PATH.read_bytes()).hexdigest()
    assert data["contract_sha256"] == expected


def test_handshake_echoes_this_instance_not_a_foreign_one(secured) -> None:
    client, _ = secured(instance_id="22222222-2222-4222-8222-222222222222")
    data = client.get("/desktop/v1/handshake", headers=bearer()).json()["data"]
    assert data["instance_id"] == "22222222-2222-4222-8222-222222222222"
    assert data["instance_id"] != INSTANCE_ID


# ---------------------------------------------------------------------------
# /desktop/v1 state + shutdown


def test_state_is_idle_before_any_task(secured) -> None:
    client, _ = secured()
    resp = client.get("/desktop/v1/state", headers=bearer())
    assert resp.status_code == 200, resp.text
    assert resp.json()["data"] == {
        "accepting_tasks": True,
        "active_task_id": None,
        "closing": False,
    }


def test_state_requires_the_runtime_token(secured) -> None:
    client, _ = secured()
    assert_error(client.get("/desktop/v1/state"), 401, ErrorCode.RUNTIME_TOKEN_REQUIRED)


def test_shutdown_when_idle_is_202_and_requests_process_stop(secured) -> None:
    client, app = secured()
    calls: list[str] = []
    app.state.request_shutdown = lambda: calls.append("stop")

    resp = client.post("/desktop/v1/shutdown", headers=bearer())
    assert resp.status_code == 202, resp.text
    assert resp.json()["data"] == {"closing": True}
    assert calls == ["stop"]

    state = client.get("/desktop/v1/state", headers=bearer()).json()["data"]
    assert state == {
        "accepting_tasks": False,
        "active_task_id": None,
        "closing": True,
    }


def test_shutdown_while_a_task_is_active_is_409_generator_busy(secured) -> None:
    gate = threading.Event()
    client, app = secured(hooks={"gate_rendering": gate})
    calls: list[str] = []
    app.state.request_shutdown = lambda: calls.append("stop")
    csrf = login(client)
    device = seed_source(client, csrf)

    created = post_generation(client, csrf, device)
    assert created.status_code == 202, created.text
    task_id = created.json()["data"]["id"]

    resp = client.post("/desktop/v1/shutdown", headers=bearer())
    assert_error(resp, 409, ErrorCode.GENERATOR_BUSY)
    # Nothing stopped, nothing flipped: the window stays operable.
    assert calls == []
    assert client.get("/desktop/v1/state", headers=bearer()).json()["data"] == {
        "accepting_tasks": True,
        "active_task_id": task_id,
        "closing": False,
    }
    gate.set()


def test_create_after_shutdown_is_409_app_closing(secured) -> None:
    client, app = secured()
    install_hook(app)
    csrf = login(client)
    device = seed_source(client, csrf)
    assert client.post("/desktop/v1/shutdown", headers=bearer()).status_code == 202

    resp = post_generation(client, csrf, device)
    assert_error(resp, 409, ErrorCode.APP_CLOSING)


def test_shutdown_then_create_race_for_new_task_is_refused(secured) -> None:
    """Shutdown admitted first, then a new task: the gate refuses it."""
    client, app = secured()
    install_hook(app)
    csrf = login(client)
    device = seed_source(client, csrf)
    assert client.post("/desktop/v1/shutdown", headers=bearer()).status_code == 202
    assert_error(post_generation(client, csrf, device), 409, ErrorCode.APP_CLOSING)


def test_create_then_shutdown_race_refuses_the_quit(secured) -> None:
    """Task admitted first, then quit: the gate refuses the shutdown."""
    gate = threading.Event()
    client, app = secured(hooks={"gate_rendering": gate})
    install_hook(app)
    csrf = login(client)
    device = seed_source(client, csrf)
    task_id = post_generation(client, csrf, device).json()["data"]["id"]

    assert_error(
        client.post("/desktop/v1/shutdown", headers=bearer()),
        409,
        ErrorCode.GENERATOR_BUSY,
    )
    assert (
        client.get("/desktop/v1/state", headers=bearer()).json()["data"][
            "active_task_id"
        ]
        == task_id
    )
    gate.set()


def test_shutdown_is_idempotent_while_already_closing(secured) -> None:
    client, app = secured()
    install_hook(app)
    assert client.post("/desktop/v1/shutdown", headers=bearer()).status_code == 202
    again = client.post("/desktop/v1/shutdown", headers=bearer())
    assert again.status_code == 202, again.text
    assert again.json()["data"] == {"closing": True}


def test_idempotent_replay_of_a_finished_task_still_works_while_closing(secured) -> None:
    """A replay is not new work: it must not be turned into APP_CLOSING."""
    client, app = secured()
    install_hook(app)
    csrf = login(client)
    device = seed_source(client, csrf)
    key = str(uuid.uuid4())
    first = post_generation(client, csrf, device, key=key)
    assert first.status_code == 202, first.text
    task_id = first.json()["data"]["id"]
    wait_terminal(client, task_id)
    assert client.post("/desktop/v1/shutdown", headers=bearer()).status_code == 202

    replay = post_generation(client, csrf, device, key=key)
    assert replay.status_code in (200, 202), replay.text
    assert replay.json()["data"]["id"] == task_id


# ---------------------------------------------------------------------------
# ExitGate (unit seam) — deterministic interleavings, both orders


def _admit(gate: ExitGate, task_id: str) -> str:
    try:
        with gate.admission(task_id):
            return "admitted"
    except ApiError as exc:
        return exc.code


def test_exit_gate_admits_a_task_then_refuses_to_close() -> None:
    gate = ExitGate()
    with gate.admission("t1"):
        # While the task holds the slot, closing is refused (and the gate is
        # left open) — the "quit refused" outcome of the race.
        accepted, active = gate.close_decision()
        assert accepted is False
        assert active == "t1"
        assert gate.active_task_id == "t1"
    # The admission block kept the slot (the worker holds it until it
    # finishes); a refused close never flipped the gate.
    assert gate.closing is False
    assert gate.accepting_tasks is True
    gate.release("t1")
    assert gate.active_task_id is None
    # ... and once the slot is free, the same gate accepts the shutdown.
    assert gate.close_decision() == (True, None)


def test_exit_gate_closes_first_then_rejects_admission() -> None:
    gate = ExitGate()
    accepted, active = gate.close_decision()
    assert accepted is True
    assert active is None
    assert gate.closing is True
    assert _admit(gate, "t1") == ErrorCode.APP_CLOSING


def test_exit_gate_busy_admission_is_generator_busy() -> None:
    gate = ExitGate()
    with gate.admission("t1"):
        assert _admit(gate, "t2") == ErrorCode.GENERATOR_BUSY


def test_exit_gate_releases_the_slot_when_admission_body_raises() -> None:
    gate = ExitGate()
    with pytest.raises(RuntimeError):
        with gate.admission("t1"):
            raise RuntimeError("boom")
    assert gate.active_task_id is None
    assert _admit(gate, "t2") == "admitted"


def test_exit_gate_concurrent_contention_is_atomic() -> None:
    """Real threads on one gate: never both admitted, never a lost refusal."""
    for _ in range(200):
        gate = ExitGate()
        barrier = threading.Barrier(3)
        outcome: dict[str, object] = {}

        def create() -> None:
            barrier.wait()
            outcome["create"] = _admit(gate, "t1")

        def close() -> None:
            barrier.wait()
            outcome["close"] = gate.close_decision()

        threads = [
            threading.Thread(target=create),
            threading.Thread(target=close),
        ]
        for thread in threads:
            thread.start()
        barrier.wait()
        for thread in threads:
            thread.join()

        accepted, active = outcome["close"]  # type: ignore[misc]
        if accepted:
            assert active is None
            assert outcome["create"] == ErrorCode.APP_CLOSING
        else:
            assert active == "t1"
            assert outcome["create"] == "admitted"


def test_exit_gate_close_decision_does_not_flip_when_busy() -> None:
    gate = ExitGate()
    with gate.admission("t1"):
        assert gate.close_decision() == (False, "t1")
        assert gate.closing is False
        assert gate.accepting_tasks is True


# ---------------------------------------------------------------------------
# token semantics: blank is unset, comparison is byte-wise (2026-10-17 review)


def test_settings_treats_blank_tokens_as_unset() -> None:
    assert Settings(runtime_token=None).runtime_token is None
    assert Settings(runtime_token="").runtime_token is None
    assert Settings(runtime_token="   ").runtime_token is None
    assert Settings(runtime_token="\t\n ").runtime_token is None
    assert Settings(runtime_token="  synth-token  ").runtime_token == "synth-token"


@pytest.mark.parametrize("blank", ["", "   ", "\t \n"])
def test_blank_configured_token_unmounts_the_surface(secured, blank) -> None:
    """B2: PC_RUNTIME_TOKEN="" used to count as configured and a bare
    ``Authorization: Bearer`` header opened the gate. Blank means *unset*."""
    client, app = secured(token=blank)
    assert app.state.desktop_surface_mounted is False
    for headers in (bearer(blank), h(), {**h(), "Authorization": "Bearer"}):
        assert client.get("/desktop/v1/state", headers=headers).status_code == 404
        assert client.post("/desktop/v1/shutdown", headers=headers).status_code == 404
    # The reviewed gate is unchanged (session still required, health public)...
    assert_error(client.get("/api/v1/sources", headers=h()), 401, "SESSION_REQUIRED")
    assert client.get("/api/v1/health").status_code == 200
    # ... and admission was never closed.
    csrf = login(client)
    assert seed_and_generate(client, csrf)["state"] in ("queued", "running")


def test_bare_bearer_header_is_rejected(secured) -> None:
    """B2: ``Authorization: Bearer`` with no (or blank) value must never pass."""
    client, _ = secured()
    for header in ("Bearer", "Bearer ", "Bearer   ", "Bearer\t"):
        resp = client.get(
            "/desktop/v1/state", headers={**h(), "Authorization": header}
        )
        assert_error(resp, 401, ErrorCode.RUNTIME_TOKEN_REQUIRED)


def test_non_ascii_bearer_is_a_401_envelope_not_a_500(secured) -> None:
    """B2: comparing ``str`` tokens raised TypeError for non-ASCII bytes,
    which surfaced as 500 INTERNAL_ERROR instead of a 401 envelope."""
    client, _ = secured()
    resp = client.get(
        "/desktop/v1/state",
        headers=[
            (b"origin", ALLOWED_ORIGIN.encode("ascii")),
            (b"authorization", "Bearer s\u00ffnth-t\u00f6k\u00e9n".encode("utf-8")),
        ],
    )
    assert resp.status_code == 401, resp.text
    body = resp.json()
    assert set(body) == {"error", "request_id"}
    assert body["error"]["code"] == ErrorCode.RUNTIME_TOKEN_REQUIRED


# ---------------------------------------------------------------------------
# B1 regression: the desktop surface is mounted only with a token, needs the
# configured Origin, and never half-closes when it cannot stop the process


def test_default_deployment_serves_no_desktop_surface(session) -> None:
    """B1: with default settings an unauthenticated POST /desktop/v1/shutdown
    used to return 202 and permanently close generation admission."""
    client, csrf = session
    for headers in (h(), {**h(), "Authorization": "Bearer anything"}):
        assert client.post("/desktop/v1/shutdown", headers=headers).status_code == 404
        assert client.get("/desktop/v1/state", headers=headers).status_code == 404
    assert client.app.state.desktop_surface_mounted is False
    # Admission is still open: the generation is accepted, not 409 APP_CLOSING.
    assert seed_and_generate(client, csrf)["state"] in ("queued", "running")


def test_mounted_desktop_surface_without_a_token_fails_closed(client) -> None:
    """B1: if a future caller mounts the prefix without configuring a token,
    the request must be refused rather than waved through."""
    assert client.app.state.desktop_surface_mounted is False
    client.app.state.desktop_surface_mounted = True  # simulate that mistake
    resp = client.post("/desktop/v1/shutdown", headers=h())
    assert_error(resp, 401, ErrorCode.RUNTIME_TOKEN_REQUIRED)
    assert client.app.state.exit_gate.closing is False
    assert client.app.state.exit_gate.accepting_tasks is True


def test_shutdown_without_a_hook_is_503_and_keeps_admission_open(secured) -> None:
    """B1: a token holder must not be able to brick admission by omission."""
    client, app = secured()
    assert app.state.request_shutdown is None
    resp = client.post("/desktop/v1/shutdown", headers=bearer())
    assert_error(resp, 503, ErrorCode.SHUTDOWN_UNAVAILABLE)
    assert client.get("/desktop/v1/state", headers=bearer()).json()["data"] == {
        "accepting_tasks": True,
        "active_task_id": None,
        "closing": False,
    }
    csrf = login(client)
    assert seed_and_generate(client, csrf)["state"] in ("queued", "running")


def test_desktop_prefix_requires_the_configured_origin(secured) -> None:
    """B1: unlike /api/v1, an absent Origin is rejected on /desktop/v1."""
    client, _ = secured()
    assert_error(
        client.get("/desktop/v1/state", headers=bearer(origin=None)),
        403,
        ErrorCode.REQUEST_FORBIDDEN,
    )
    assert_error(
        client.get("/desktop/v1/state", headers={**bearer(), "Origin": BAD_ORIGIN}),
        403,
        ErrorCode.REQUEST_FORBIDDEN,
    )
    assert client.get("/desktop/v1/state", headers=bearer()).status_code == 200
    # The reviewed /api/v1 behaviour is untouched: a same-origin browser GET
    # legitimately omits Origin.
    login(client)
    assert client.get(
        "/api/v1/session", headers={"Authorization": f"Bearer {TOKEN}"}
    ).status_code == 200


# ---------------------------------------------------------------------------
# B3 regression: the exit-gate slot is freed on every worker exit path


def wait_stage(
    client: TestClient, task_id: str, stage: str, timeout: float = 15.0
) -> dict:
    """Poll until the task reports ``stage`` (i.e. the worker waits there)."""
    deadline = time.monotonic() + timeout
    task: dict = {}
    while True:
        resp = client.get(
            f"/api/v1/generations/{task_id}", headers={**h(), **bearer()}
        )
        assert resp.status_code == 200, resp.text
        task = resp.json()["data"]
        target_stages = {run.get("stage") for run in task.get("targets", [])}
        if task["stage"] == stage or stage in target_stages:
            return task
        assert time.monotonic() < deadline, (
            f"task never reached {stage} (task={task['stage']}, targets={target_stages})"
        )
        time.sleep(0.02)


def wait_slot_free(client: TestClient, timeout: float = 15.0) -> dict:
    """Poll the desktop view until no task holds the execution slot."""
    deadline = time.monotonic() + timeout
    state: dict = {}
    while time.monotonic() < deadline:
        state = client.get("/desktop/v1/state", headers=bearer()).json()["data"]
        if state["active_task_id"] is None:
            return state
        time.sleep(0.02)
    raise AssertionError(f"the exit-gate slot was never released: {state}")


def test_abort_parked_worker_then_shutdown_is_accepted(secured) -> None:
    """B3: ``_run`` used to return on ``_Aborted`` without releasing the slot,
    so shutdown stayed 409 GENERATOR_BUSY until the process restarted."""
    gate = threading.Event()
    client, app = secured(hooks={"gate_rendering": gate})
    calls = install_hook(app)
    csrf = login(client)
    device = seed_source(client, csrf)
    task_id = post_generation(client, csrf, device).json()["data"]["id"]
    wait_stage(client, task_id, "rendering")

    # While the worker holds the slot: refused, and nothing changed.
    assert_error(
        client.post("/desktop/v1/shutdown", headers=bearer()),
        409,
        ErrorCode.GENERATOR_BUSY,
    )
    assert calls == []

    app.state.generation.abort()  # the worker now exits via the _Aborted path

    assert wait_slot_free(client) == {
        "accepting_tasks": True,
        "active_task_id": None,
        "closing": False,
    }
    accepted = client.post("/desktop/v1/shutdown", headers=bearer())
    assert accepted.status_code == 202, accepted.text
    assert calls == ["stop"]
    assert client.get("/desktop/v1/state", headers=bearer()).json()["data"] == {
        "accepting_tasks": False,
        "active_task_id": None,
        "closing": True,
    }
    # The gate is closed once and stays closed (idempotent repeat).
    again = client.post("/desktop/v1/shutdown", headers=bearer())
    assert again.status_code == 202, again.text
    assert again.json()["data"] == {"closing": True}


class _StartFailureThread:
    """Stand-in Thread whose ``start()`` fails (the no-worker path)."""

    def __init__(self, *args, **kwargs) -> None:  # noqa: ARG002
        pass

    def start(self) -> None:
        raise OSError("cannot start worker thread")


def test_thread_start_failure_frees_the_slot_and_reports_failed(
    secured, monkeypatch
) -> None:
    """B3: no worker ever runs, so ``create`` must tear the slot down itself."""
    client, app = secured()
    install_hook(app)
    csrf = login(client)
    device = seed_source(client, csrf)

    import proxy_converter.application.generation as generation_module

    monkeypatch.setattr(
        generation_module,
        "threading",
        types.SimpleNamespace(Thread=_StartFailureThread, Event=threading.Event),
    )
    created = post_generation(client, csrf, device)
    assert created.status_code == 202, created.text
    task_id = created.json()["data"]["id"]
    # The worker never ran, so the persisted task must be the failed one (the
    # 202 body is the admission-time view, so read the task back instead).
    task = client.get(
        f"/api/v1/generations/{task_id}", headers={**h(), **bearer()}
    ).json()["data"]
    assert task["state"] == "failed"
    assert any(d["code"] == "LOCAL_IO_FAILED" for d in task["diagnostics"])

    assert client.get("/desktop/v1/state", headers=bearer()).json()["data"] == {
        "accepting_tasks": True,
        "active_task_id": None,
        "closing": False,
    }
    monkeypatch.undo()
    assert client.post("/desktop/v1/shutdown", headers=bearer()).status_code == 202


def test_shutdown_is_accepted_after_the_worker_finishes(secured) -> None:
    """B3: the success path frees the slot too (single owner = _run's finally)."""
    gate = threading.Event()
    gate.set()
    client, app = secured(hooks={"gate_rendering": gate})
    calls = install_hook(app)
    csrf = login(client)
    device = seed_source(client, csrf)
    task_id = post_generation(client, csrf, device).json()["data"]["id"]
    done = wait_terminal(client, task_id)
    assert done["state"] == "succeeded", done

    assert wait_slot_free(client)["active_task_id"] is None
    assert client.post("/desktop/v1/shutdown", headers=bearer()).status_code == 202
    assert calls == ["stop"]

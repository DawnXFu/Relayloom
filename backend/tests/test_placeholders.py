"""Skeleton conventions that survive business implementation: health and
session behavior, error envelopes and gate ordering. Every operation is
implemented as of issue #6 — no 501 placeholders remain."""

from __future__ import annotations

from conftest import (
    generation_body,
    h,
    hw,
)


def assert_error(resp, status: int, code: str) -> dict:
    assert resp.status_code == status, resp.text
    body = resp.json()
    assert set(body.keys()) == {"error", "request_id"}
    assert body["error"]["code"] == code
    assert isinstance(body["error"]["details"], list)
    return body


def test_health_is_real(client) -> None:
    resp = client.get("/api/v1/health")
    assert resp.status_code == 200, resp.text
    body = resp.json()
    assert body["data"]["status"] in ("ready", "starting")
    assert isinstance(body["data"]["version"], str)
    assert body["data"]["active_generation"] is None
    assert body["request_id"]


def test_health_ignores_origin(client) -> None:
    resp = client.get("/api/v1/health", headers={"Origin": "http://anything.invalid"})
    assert resp.status_code == 200


def test_session_bootstrap_sets_cookie_and_csrf(client) -> None:
    resp = client.get("/api/v1/session", headers=h())
    assert resp.status_code == 200, resp.text
    body = resp.json()
    assert len(body["data"]["csrf_token"]) >= 32
    assert body["data"]["api_version"] == "2"
    cookie = resp.headers.get("set-cookie", "")
    assert "pc_session=" in cookie
    assert "HttpOnly" in cookie
    assert "SameSite=strict" in cookie.lower() or "samesite=strict" in cookie.lower()
    assert "Path=/api/v1" in cookie


def test_session_rejects_wrong_origin(client) -> None:
    resp = client.get("/api/v1/session", headers={"Origin": "http://evil.invalid"})
    assert_error(resp, 403, "REQUEST_FORBIDDEN")


def test_session_is_reusable(client) -> None:
    first = client.get("/api/v1/session", headers=h())
    second = client.get("/api/v1/session", headers=h())
    assert first.json()["data"]["csrf_token"] == second.json()["data"]["csrf_token"]


def test_create_generation_needs_idempotency_key(session) -> None:
    client, csrf = session
    resp = client.post(
        "/api/v1/generations", headers=hw(csrf), json=generation_body()
    )
    assert_error(resp, 422, "INVALID_INPUT")


def test_create_generation_rejects_bad_idempotency_key(session) -> None:
    client, csrf = session
    headers = hw(csrf)
    headers["Idempotency-Key"] = "not-a-uuid"
    resp = client.post("/api/v1/generations", headers=headers, json=generation_body())
    assert_error(resp, 422, "INVALID_INPUT")


def test_unknown_field_in_dto_is_422(session) -> None:
    client, csrf = session
    resp = client.post(
        "/api/v1/sources",
        headers=hw(csrf),
        json={"kind": "subscription", "name": "x", "url": "https://example.invalid/sub", "extra": 1},
    )
    assert_error(resp, 422, "INVALID_INPUT")


def test_validation_error_does_not_echo_secret_input(session) -> None:
    client, csrf = session
    secret_marker = "s3cr3t-marker-value"
    resp = client.post(
        "/api/v1/sources",
        headers=hw(csrf),
        json={
            "kind": "inline", "name": "secret-check",
            "nodes": [{"alias": "x", "uri": secret_marker, "unknown": 1}],
        },
    )
    assert_error(resp, 422, "INVALID_INPUT")
    assert secret_marker not in resp.text


def test_list_generations_limit_bounds(session) -> None:
    client, _ = session
    assert_error(
        client.get("/api/v1/generations?limit=0", headers=h()), 422, "INVALID_INPUT"
    )
    assert_error(
        client.get("/api/v1/generations?limit=101", headers=h()), 422, "INVALID_INPUT"
    )


def test_host_header_restricted(app) -> None:
    from fastapi.testclient import TestClient

    c = TestClient(app)
    resp = c.get("/api/v1/health", headers={"Host": "192.168.1.50:17680"})
    assert_error(resp, 403, "REQUEST_FORBIDDEN")

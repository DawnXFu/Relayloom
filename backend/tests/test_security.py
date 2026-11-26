"""Session / Origin / CSRF gates on the skeleton.

These are the review examples for issue #2's security conventions: reads need
Origin + session, writes additionally need X-CSRF-Token, and every failure is
a redacted ErrorResponse.
"""

from __future__ import annotations

import json

from conftest import ALLOWED_ORIGIN, VALID_POLICY_DOC, h, hw
from test_placeholders import assert_error


def test_read_without_session_is_401(client) -> None:
    resp = client.get("/api/v1/sources", headers=h())
    assert_error(resp, 401, "SESSION_REQUIRED")


def test_read_with_bad_session_cookie_is_401(client) -> None:
    resp = client.get(
        "/api/v1/sources", headers={**h(), "Cookie": "pc_session=bogus"}
    )
    assert_error(resp, 401, "SESSION_REQUIRED")


def test_read_with_bad_origin_is_403(session) -> None:
    client, _ = session
    resp = client.get("/api/v1/sources", headers={"Origin": "http://evil.invalid"})
    assert_error(resp, 403, "REQUEST_FORBIDDEN")


def test_read_without_origin_reaches_route(session) -> None:
    """Same-origin GETs carry no Origin header; with a session they pass the
    gate and reach the source list route."""
    client, _ = session
    resp = client.get("/api/v1/sources")
    assert resp.status_code == 200, resp.text


def test_session_bootstrap_without_origin_is_allowed(client) -> None:
    """Same-origin browser bootstrap: GET /session without Origin still
    creates the session (Origin only checked when present)."""
    resp = client.get("/api/v1/session")
    assert resp.status_code == 200


def test_write_without_csrf_is_403(session) -> None:
    client, _ = session
    resp = client.post(
        "/api/v1/sources",
        headers=h(),
        json={"name": "x", "platform": "windows",},
    )
    assert_error(resp, 403, "REQUEST_FORBIDDEN")


def test_write_with_wrong_csrf_is_403(session) -> None:
    client, _ = session
    headers = {"Origin": ALLOWED_ORIGIN, "X-CSRF-Token": "0" * 32}
    resp = client.post(
        "/api/v1/sources",
        headers=headers,
        json={"name": "x", "platform": "windows",},
    )
    assert_error(resp, 403, "REQUEST_FORBIDDEN")


def test_write_checks_session_before_body(client) -> None:
    """No session at all -> 401 even with a malformed body."""
    resp = client.post(
        "/api/v1/sources",
        headers={"Origin": ALLOWED_ORIGIN, "X-CSRF-Token": "0" * 32},
        content=b"{not json",
    )
    assert_error(resp, 401, "SESSION_REQUIRED")


def test_csrf_checked_before_body_validation(session) -> None:
    client, _ = session
    resp = client.post(
        "/api/v1/sources",
        headers=h(),
        content=b"{not json",
    )
    assert_error(resp, 403, "REQUEST_FORBIDDEN")


def test_cors_preflight_allowed_for_frontend(client) -> None:
    resp = client.options(
        "/api/v1/sources",
        headers={
            "Origin": ALLOWED_ORIGIN,
            "Access-Control-Request-Method": "POST",
            "Access-Control-Request-Headers": "content-type,x-csrf-token",
        },
    )
    assert resp.status_code == 200
    assert resp.headers["access-control-allow-origin"] == ALLOWED_ORIGIN
    assert "x-csrf-token" in resp.headers["access-control-allow-headers"].lower()


def test_cors_preflight_rejects_other_origin(client) -> None:
    resp = client.options(
        "/api/v1/sources",
        headers={
            "Origin": "http://evil.invalid",
            "Access-Control-Request-Method": "GET",
        },
    )
    # Starlette rejects with plain 400 and no allow-origin header.
    assert resp.status_code == 400
    assert "access-control-allow-origin" not in resp.headers


def _chunks(payload: bytes, size: int = 65536):
    """Yield a synthetic body as multiple ASGI chunks (no Content-Length)."""
    for i in range(0, len(payload), size):
        yield payload[i : i + size]


def test_oversized_declared_content_length_is_422(client) -> None:
    resp = client.post(
        "/api/v1/sources",
        headers={"Origin": ALLOWED_ORIGIN, "Content-Type": "application/json"},
        content=b"x" * (4_194_304 + 1),
    )
    assert_error(resp, 422, "INVALID_INPUT")


def test_oversized_chunked_body_is_422(client) -> None:
    """Chunked upload has no Content-Length; the cap must still hold."""
    resp = client.post(
        "/api/v1/sources",
        headers={"Origin": ALLOWED_ORIGIN, "Content-Type": "application/json"},
        content=_chunks(b"x" * (4_194_304 + 1)),
    )
    assert_error(resp, 422, "INVALID_INPUT")


def test_chunked_body_within_limit_is_replayed(session) -> None:
    """A measured chunked body is replayed downstream intact: a valid JSON
    payload reaches the implemented route and validates instead of failing
    parse (policy validation is implemented — issue #5)."""
    client, csrf = session
    payload = json.dumps(VALID_POLICY_DOC).encode()
    resp = client.post(
        "/api/v1/policies/validate",
        headers={
            "Origin": ALLOWED_ORIGIN,
            "X-CSRF-Token": csrf,
            "Content-Type": "application/json",
        },
        content=_chunks(payload, 64),
    )
    assert resp.status_code == 200, resp.text


def test_malformed_content_length_is_measured(session) -> None:
    """A non-numeric Content-Length cannot disable the cap: the real body is
    measured instead. Under the cap the request reaches route validation."""
    client, csrf = session
    over = client.post(
        "/api/v1/policies/validate",
        headers={
            "Origin": ALLOWED_ORIGIN,
            "X-CSRF-Token": csrf,
            "Content-Type": "application/json",
            "Content-Length": "banana",
        },
        content=b"x" * (4_194_304 + 1),
    )
    assert_error(over, 422, "INVALID_INPUT")


def test_api_responses_are_no_store(session) -> None:
    """Issue #8: no API response may land in a long-term browser cache —
    bodies can carry session tokens, drafts or generated credentials."""
    client, _csrf = session
    reads = [
        client.get("/api/v1/health"),
        client.get("/api/v1/session", headers=h()),
        client.get("/api/v1/sources", headers=h()),
        client.get("/api/v1/policies/current", headers=h()),
        client.get("/api/v1/generations", headers=h()),
        client.get("/api/v1/configs", headers=h()),
        client.get("/api/v1/versions", headers=h()),
    ]
    for resp in reads:
        assert resp.status_code == 200, resp.text
        assert resp.headers["cache-control"] == "no-store"


def test_api_error_responses_are_no_store(client, session) -> None:
    """Early gate rejections and route errors are no-store as well."""
    authed, csrf = session
    # The session fixture shares the TestClient, so a forged cookie drives 401.
    gated = client.get(
        "/api/v1/sources",
        headers={**h(), "Cookie": "pc_session=forged-synthetic-session-id"},
    )
    assert_error(gated, 401, "SESSION_REQUIRED")
    assert gated.headers["cache-control"] == "no-store"
    conflict = authed.post(
        "/api/v1/policies/validate",
        headers={**hw(csrf), "Content-Type": "application/json"},
        content=b"{not json",
    )
    assert_error(conflict, 422, "INVALID_INPUT")
    assert conflict.headers["cache-control"] == "no-store"

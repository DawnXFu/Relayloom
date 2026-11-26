"""In-memory session store.

Sessions are ephemeral and held in process memory only: a new backend
process invalidates all sessions, which matches the architecture requirement
that the frontend re-initializes on 401. The store is bounded — entries idle
longer than ``idle_ttl_seconds`` expire on next access, and at most
``max_sessions`` sessions are retained (oldest-idle evicted first) — so a
hostile or buggy client cannot grow it without bound.
"""

from __future__ import annotations

import secrets
import time
from dataclasses import dataclass, field


SESSION_COOKIE = "pc_session"

# Conservative local defaults: a workday of inactivity logs the session out;
# the cap is far above plausible browser instances on one workstation.
MAX_SESSIONS = 256
IDLE_TTL_SECONDS = 8 * 3600


@dataclass
class LocalSession:
    session_id: str
    csrf_token: str
    # Monotonic timestamp of last accepted use — survives clock changes.
    last_seen: float = field(default_factory=time.monotonic)


@dataclass
class SessionStore:
    idle_ttl_seconds: float = IDLE_TTL_SECONDS
    max_sessions: int = MAX_SESSIONS
    _sessions: dict[str, LocalSession] = field(default_factory=dict)

    def _expired(self, session: LocalSession) -> bool:
        return time.monotonic() - session.last_seen > self.idle_ttl_seconds

    def _evict(self) -> None:
        """Drop expired sessions; still over cap → evict the idle-oldest."""
        for sid in [
            sid
            for sid, s in self._sessions.items()
            if self._expired(s)
        ]:
            del self._sessions[sid]
        while len(self._sessions) >= self.max_sessions:
            oldest = min(
                self._sessions.values(), key=lambda s: s.last_seen
            )
            del self._sessions[oldest.session_id]

    def get(self, session_id: str | None) -> LocalSession | None:
        if session_id is None:
            return None
        session = self._sessions.get(session_id)
        if session is None:
            return None
        if self._expired(session):
            del self._sessions[session_id]
            return None
        session.last_seen = time.monotonic()
        return session

    def get_or_create(self, session_id: str | None) -> LocalSession:
        existing = self.get(session_id)
        if existing is not None:
            return existing
        self._evict()
        session = LocalSession(
            session_id=secrets.token_urlsafe(32),
            csrf_token=secrets.token_urlsafe(32),
        )
        self._sessions[session.session_id] = session
        return session

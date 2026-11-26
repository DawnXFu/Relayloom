"""Atomic quit-vs-new-task admission (ticket #15 experiment seam).

The desktop launcher has to answer one question without a race: *when the user
quits, is a generation task still queued or running?* Two independent checks
(idle check, then "stop accepting") would let a new task slip in between them,
and the app would exit while a worker still owns the datastore.

``ExitGate`` is the single lock behind both sides:

- ``admission(task_id)`` — used by ``GenerationService.create`` — reserves the
  one execution slot, or raises ``GENERATOR_BUSY`` when a task already holds it
  and ``APP_CLOSING`` once shutdown has been accepted;
- ``close_decision()`` — used by the shutdown endpoint — either refuses
  (a task holds the slot; ``GENERATOR_BUSY``) or flips the gate closed so no
  further task can be admitted.

Because both decisions happen under the same lock, exactly one of the two
sides wins, in either order. No other "accepting tasks" flag exists, and
nothing outside this lock may consult one.
"""

from __future__ import annotations

import threading
from contextlib import contextmanager
from typing import Any, Iterator

from ..shared.errors import ApiError, ErrorCode


class ExitGate:
    """Owns "is a task active" and "are we closing", under one lock."""

    def __init__(self) -> None:
        self._lock = threading.Lock()
        self._closing = False
        self._active_task_id: str | None = None

    # ---- reads (each one takes the lock; no cached copy outside it) -----

    @property
    def closing(self) -> bool:
        with self._lock:
            return self._closing

    @property
    def accepting_tasks(self) -> bool:
        with self._lock:
            return not self._closing

    @property
    def active_task_id(self) -> str | None:
        with self._lock:
            return self._active_task_id

    def snapshot(self) -> dict[str, Any]:
        """Consistent view of all three fields at one instant."""
        with self._lock:
            return {
                "accepting_tasks": not self._closing,
                "active_task_id": self._active_task_id,
                "closing": self._closing,
            }

    # ---- writes ---------------------------------------------------------

    @contextmanager
    def admission(self, task_id: str) -> Iterator[None]:
        """Reserve the single execution slot for ``task_id``.

        Raises ``APP_CLOSING`` (409) once the gate is closed and
        ``GENERATOR_BUSY`` (409) while another task holds the slot. The slot is
        released again if the guarded block raises, so a rejected request never
        wedges the gate.
        """
        with self._lock:
            if self._closing:
                raise ApiError(
                    409,
                    ErrorCode.APP_CLOSING,
                    "The application is shutting down; no new task can start.",
                    [],
                )
            if self._active_task_id is not None:
                raise ApiError(
                    409,
                    ErrorCode.GENERATOR_BUSY,
                    "A generation task is already active.",
                    [],
                )
            self._active_task_id = task_id
        try:
            yield
        except BaseException:
            self.release(task_id)
            raise

    def release(self, task_id: str) -> None:
        """Free the slot when ``task_id`` is the holder (idempotent)."""
        with self._lock:
            if self._active_task_id == task_id:
                self._active_task_id = None

    def close_decision(self) -> tuple[bool, str | None]:
        """Atomic idle check + close.

        Returns ``(True, None)`` when shutdown is accepted and the gate is now
        closed, or ``(False, active_task_id)`` when a task still holds the slot
        (the gate stays open so the window remains usable).
        """
        with self._lock:
            if self._active_task_id is not None:
                return False, self._active_task_id
            self._closing = True
            return True, None


__all__ = ["ExitGate"]

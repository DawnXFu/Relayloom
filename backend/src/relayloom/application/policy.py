"""PolicyService — the single shared policy document with revisions and an
immutable version history (issue #5).

Storage shape (inside ``state["policy"]``)::

    {
      "revision": int,           # bumps on every successful savePolicy
      "document": PolicyDocument # live canonical policy (plain JSON)
      "updated_at": iso8601,
      "versions": [ {            # every saved revision incl. the current one
          "revision": int,
          "is_current": bool,
          "created_at": iso8601,
          "document": PolicyDocument,
      } ],
    }

A fresh run directory is seeded with the canonical default policy
(``core.policy_seed.default_policy_document``) at revision 1, mirroring the
policy version semantics: every save keeps the previous document in
history, the live revision is ``is_current`` and cannot be deleted (409).
The document carries no secrets, so history snapshots are plain JSON.
"""

from __future__ import annotations

from copy import deepcopy
from typing import Any

from ..core.references import KIND_POLICY_REVISION, ObjectRef, referrers
from ..shared.capabilities import output_formats
from ..core.policy import build_plan, validate_policy
from ..core.policy_seed import default_policy_document
from ..shared.errors import ApiError, ErrorCode
from ..storage.workspace import Workspace
from ..web.schemas import PolicyDocument, SavePolicy
from .common import (
    not_found as _not_found,
    now as _now,
    revision_conflict as _revision_conflict,
)


class PolicyService:
    def __init__(self, ws: Workspace) -> None:
        self._ws = ws
        if ws.state.get("policy") is None:
            # First boot on this run directory: seed the canonical default so
            # getCurrentPolicy always serves a real document at revision 1.
            with ws.transaction() as state:
                if state.get("policy") is None:
                    state["policy"] = self._fresh_record()

    # -- record ---------------------------------------------------------------

    @staticmethod
    def _fresh_record() -> dict[str, Any]:
        doc = default_policy_document()
        return {
            "revision": 1,
            "document": doc,
            "updated_at": _now(),
            "versions": [
                {
                    "revision": 1,
                    "is_current": True,
                    "created_at": _now(),
                    "document": deepcopy(doc),
                }
            ],
        }

    @staticmethod
    def _record(state: dict[str, Any]) -> dict[str, Any]:
        return state["policy"]

    # -- reads ------------------------------------------------------------------

    def get_current(self) -> dict[str, Any]:
        record = self._record(self._ws.state)
        return {
            "revision": record["revision"],
            "document": deepcopy(record["document"]),
            "updated_at": record["updated_at"],
        }

    def list_versions(self) -> dict[str, Any]:
        record = self._record(self._ws.state)
        return {
            "items": [
                {
                    "revision": v["revision"],
                    "is_current": v["is_current"],
                    "document_version": v["document"]["version"],
                    "created_at": v["created_at"],
                }
                for v in record["versions"]
            ]
        }

    def get_version(self, revision: int) -> dict[str, Any]:
        record = self._record(self._ws.state)
        for v in record["versions"]:
            if v["revision"] == revision:
                return {
                    "revision": v["revision"],
                    "document": deepcopy(v["document"]),
                    "created_at": v["created_at"],
                }
        raise _not_found()

    # -- validation -------------------------------------------------------------

    def validate(self, document: PolicyDocument) -> dict[str, Any]:
        report = validate_policy(
            document.model_dump(mode="json", exclude_none=True),
            # Target-specific rendering limits are enforced when that target is
            # generated so one client cannot block saving a shared policy.
            in_use_formats=tuple(fmt for fmt in output_formats() if fmt != "singbox"),
        )
        return report

    # -- writes -----------------------------------------------------------------

    def save(self, body: SavePolicy) -> dict[str, Any]:
        with self._ws.transaction() as state:
            record = self._record(state)
            if record["revision"] != body.expected_revision:
                raise _revision_conflict(
                    "expected_revision does not match the current revision."
                )
            document = body.document.model_dump(
                mode="json", exclude_none=True
            )
            report = validate_policy(
                document,
                # Target-specific rendering limits are enforced when that target is
                # generated so one client cannot block saving a shared policy.
                in_use_formats=tuple(fmt for fmt in output_formats() if fmt != "singbox"),
            )
            errors = [
                d for d in report["diagnostics"] if d["severity"] == "error"
            ]
            if errors:
                raise ApiError(
                    422,
                    ErrorCode.POLICY_INVALID,
                    "Policy document failed validation; see details.",
                    errors,
                )

            record["revision"] += 1
            record["document"] = document
            record["updated_at"] = _now()
            for v in record["versions"]:
                v["is_current"] = False
            record["versions"].append(
                {
                    "revision": record["revision"],
                    "is_current": True,
                    "created_at": _now(),
                    "document": deepcopy(document),
                }
            )
            return {
                "revision": record["revision"],
                "document": deepcopy(document),
                "updated_at": record["updated_at"],
            }

    def delete_version(self, revision: int) -> None:
        with self._ws.transaction() as state:
            record = self._record(state)
            for i, v in enumerate(record["versions"]):
                if v["revision"] == revision:
                    if v["is_current"]:
                        raise _revision_conflict(
                            "The current policy revision cannot be deleted; "
                            "use PUT policies/current to change the live "
                            "policy."
                        )
                    # Configurations pin a revision, and published versions
                    # record the revision they were built from. Deleting it
                    # would make both point at a revision that no longer
                    # explains how their output was produced.
                    edges = referrers(state, ObjectRef(KIND_POLICY_REVISION, str(revision)))
                    if edges:
                        holders = sorted({edge.source.id for edge in edges})
                        raise _revision_conflict(
                            "A policy revision referenced by a configuration or "
                            "a published version cannot be deleted."
                            f" ({', '.join(holders)})"
                        )
                    del record["versions"][i]
                    return
            raise _not_found()

    # -- adapter-facing plan ------------------------------------------------------

    def public_plan(self):
        """Compiled PublicPlan for the future output adapters (#6+)."""
        record = self._record(self._ws.state)
        return build_plan(record["document"])

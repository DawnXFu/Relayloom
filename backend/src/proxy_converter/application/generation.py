"""Configuration-bound generation in a single execution slot.

Snapshots contain only saved configuration, policy and sources. Each target
publishes immutable version artifacts independently.
"""

from __future__ import annotations

import hashlib
import json
import logging
import re
import secrets
import threading
import time
from copy import deepcopy
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Callable

import yaml

from ..adapters import TARGETS
from ..adapters.assets import nodes_text, qr_pngs
from ..adapters.models import ArtifactFailure, RenderedArtifact
from ..adapters.common import conf_node_names
from ..core.nodes import NodeParseError, parse_vless_uri
from ..core.subscriptions import (
    SubscriptionParseError,
    parse_subscription,
    parse_subscription_node_links,
)
from ..core.regions import name_in_regions
from ..core.personal import compose_personal, conflicts_for, generation_shadow_rewording
from ..core.policy import build_plan, validate_policy
from ..core.rehearsal import personal_rule_keys, rehearse, rehearsal_failure_message
from ..shared.capabilities import CAPABILITY_REVISION, output_formats
from ..shared.errors import ApiError, ErrorCode
from ..storage import releases as release_fs
from ..storage.workspace import Workspace
from .exit_gate import ExitGate
from .personal import book_of as personal_book_of
from .sources import book_of, fetch_subscription, redacted_subscription_error
from .common import (
    cursor_page,
    ledger_lookup,
    request_fingerprint,
    diag as _diag,
    not_found as _not_found,
    now as _now,
    revision_conflict as _revision_conflict,
)

def _safe_node_link_label(value: Any) -> str:
    if not isinstance(value, str):
        return "unnamed"
    cleaned = " ".join(value.split())
    cleaned = "".join(ch for ch in cleaned if ch.isprintable())
    return cleaned[:48] or "unnamed"


def _target_node_failure_code(code: str) -> str:
    return "TARGET_SKIPPED_NODE" if code == "UNSUPPORTED_NODE" else code


STAGES = (
    "snapshot",
    "parsing",
    "compiling",
    "validating",
    "rendering",
    "staging",
    "committing",
)
TERMINAL_STATES = frozenset(
    {"succeeded", "partial", "failed", "cancelled", "interrupted"}
)

_COMMIT_STAGE = "committing"

# Configuration output is shared across client installations.
SHARED_STEM = "shared-config"

_LABEL_BAD = re.compile(r"[\[\]\r\n,=]+")


def _render_nodes(
    pairs: list[tuple[str, Any]],
) -> list[tuple[str, Any]]:
    """Display names for the shared node list.

    ``conf_node_names`` maps alias → name, which cannot keep two sources that
    happen to share an alias; dedupe here instead so both nodes survive.
    """
    taken: set[str] = set()
    out: list[tuple[str, Any]] = []
    for alias, node in pairs:
        base = conf_node_names([alias]).get(alias) or "Proxy"
        name = base
        suffix = 2
        while name in taken:
            name = f"{base}-{suffix}"
            suffix += 1
        taken.add(name)
        out.append((name, node))
    return out


def _provider_labels(sources: list[dict[str, Any]]) -> dict[str, str]:
    """Unique, bracket-safe labels used for the provider namespace prefix.

    Two airports may carry identically named nodes; the label (derived from
    the source name) plus mihomo's ``additional-prefix`` keeps them apart.
    """
    labels: dict[str, str] = {}
    taken: set[str] = set()
    for source in sources:
        base = _LABEL_BAD.sub(" ", str(source.get("name") or ""))
        base = " ".join(base.split())[:40].strip() or source["source_id"]
        label = base
        suffix = 2
        while label in taken:
            label = f"{base}-{suffix}"
            suffix += 1
        taken.add(label)
        labels[source["source_id"]] = label
    return labels


class _Cancelled(Exception):
    pass


class _Aborted(Exception):
    """Simulated crash: the worker dies without touching persisted state."""



# _now/_diag/_not_found/_revision_conflict are bound from .common above —
# the application layer shares one implementation instead of per-service
# copies that drifted apart.

class GenerationService:
    def __init__(
        self,
        ws: Workspace,
        exit_gate: ExitGate | None = None,
        source_fetch: Callable[[str], str] | None = None,
    ) -> None:
        self._ws = ws
        self._source_fetch = source_fetch or fetch_subscription
        # Single source of truth for "is a task active" + "are we closing"
        # (ticket #15). Owned here by default so the service stays usable on
        # its own; create_app shares one gate with /desktop/v1/shutdown.
        self._gate = exit_gate or ExitGate()
        self.hooks: dict[str, Any] = {}
        self._abort = threading.Event()
        self._snapshots: dict[str, dict[str, Any]] = {}
        self._cancel_flags: dict[str, threading.Event] = {}
        self._thread: threading.Thread | None = None
        self._recover()

    # ------------------------------------------------------------------
    # restart recovery (architecture §5)
    # ------------------------------------------------------------------

    def _recover(self) -> None:
        with self._ws.transaction() as state:
            tasks = state.get("tasks", {})
            for task in tasks.values():
                if task["state"] not in ("queued", "running"):
                    continue
                version_id = task.get("version_id")
                version = state.get("versions", {}).get(version_id)
                if version is not None:
                    artifact_by_id = {
                        artifact["id"]: artifact
                        for artifact in version.get("artifacts", [])
                    }
                    for run in task.get("targets", []):
                        target_id = run["target"]
                        if run.get("state") in ("queued", "running"):
                            run["state"] = "interrupted"
                            run["stage"] = None
                            run.setdefault("diagnostics", []).append(
                                _diag(
                                    "INTERRUPTED",
                                    "The backend restarted before this target finished.",
                                    target=target_id,
                                    severity="warning",
                                )
                            )
                            continue
                        run["stage"] = None
                        if run.get("state") != "succeeded":
                            continue

                        artifact_ids = list(run.get("artifact_ids", []))
                        if not artifact_ids:
                            artifact_ids = list(
                                version.get("targets", {})
                                .get(target_id, {})
                                .get("artifact_ids", [])
                            )
                            run["artifact_ids"] = artifact_ids
                        artifacts = [artifact_by_id.get(item) for item in artifact_ids]
                        target_artifacts = [
                            artifact
                            for artifact in version.get("artifacts", [])
                            if artifact.get("target") == target_id
                        ]
                        if not artifacts and target_artifacts:
                            artifacts = target_artifacts
                            run["artifact_ids"] = [
                                artifact["id"] for artifact in target_artifacts
                            ]
                        intact = bool(artifacts) and all(
                            artifact is not None
                            and artifact.get("target") == target_id
                            and self._artifact_integrity(version, artifact)
                            for artifact in artifacts
                        )
                        if not intact and (artifacts or target_artifacts):
                            run.setdefault("diagnostics", []).append(
                                _diag(
                                    "RECOVERY_ARTIFACT_CORRUPT",
                                    "A published target artifact failed its integrity check during recovery.",
                                    target=target_id,
                                    severity="error",
                                )
                            )

                    version["state"] = "complete"
                    version["targets"] = {
                        run["target"]: {
                            "state": run["state"],
                            "artifact_ids": list(run.get("artifact_ids", [])),
                            "diagnostics": deepcopy(run.get("diagnostics", [])),
                        }
                        for run in task.get("targets", [])
                    }
                    task["state"] = "interrupted"
                    task.setdefault("diagnostics", []).append(
                        _diag(
                            "INTERRUPTED",
                            "The backend restarted before this task finished; "
                            "its inputs snapshot is gone, resubmit to retry.",
                            severity="warning",
                        )
                    )
                    task["diagnostics"] = [
                        diagnostic
                        for run in task.get("targets", [])
                        for diagnostic in run.get("diagnostics", [])
                    ] + [
                        item
                        for item in task.get("diagnostics", [])
                        if item.get("code") in {"RECOVERY_COMPLETED", "INTERRUPTED"}
                        and item.get("target") is None
                    ]
                    task["stage"] = None
                    task["_stage"] = None
                else:
                    task["state"] = "interrupted"
                    task["stage"] = None
                    task["_stage"] = None
                    for run in task.get("targets", []):
                        if run.get("state") in ("queued", "running"):
                            run["state"] = "interrupted"
                            run["stage"] = None
                            run.setdefault("diagnostics", []).append(
                                _diag(
                                    "INTERRUPTED",
                                    "The backend restarted before this target finished.",
                                    target=run["target"],
                                    severity="warning",
                                )
                            )
                    task["diagnostics"] = [
                        diagnostic
                        for run in task.get("targets", [])
                        for diagnostic in run.get("diagnostics", [])
                    ]
                    if not task["diagnostics"]:
                        task["diagnostics"].append(
                            _diag(
                                "INTERRUPTED",
                                "The backend restarted before this task finished; "
                                "its inputs snapshot is gone, resubmit to retry.",
                                severity="warning",
                            )
                        )
                    # Keep the idempotency ledger: replaying the same key
                    # returns this interrupted task and cannot duplicate work.
                task["updated_at"] = _now()
        retained = set(self._ws.state.get("versions", {}))
        if not retained and release_fs.has_release_dirs(self._ws.run_dir):
            # An empty version index next to releases on disk means state.json
            # was reset or replaced. Those directories are the only copy of the
            # user's published configs, so deleting them is unrecoverable:
            # skip the sweep and leave the evidence for a human.
            logging.getLogger(__name__).warning(
                "skipping release sweep: the version index is empty but %s "
                "still holds published releases",
                self._ws.run_dir / "releases",
            )
        else:
            release_fs.sweep_unreferenced(self._ws.run_dir, retained)

    def _artifact_integrity(self, version: dict, artifact: dict) -> bool:
        try:
            path = release_fs.resolve_artifact(
                self._ws.run_dir, version["id"], artifact["_path"]
            )
            data = path.read_bytes()
        except (OSError, ValueError, KeyError):
            return False
        return hashlib.sha256(data).hexdigest() == artifact.get("sha256")

    # ------------------------------------------------------------------
    # create / read / cancel
    # ------------------------------------------------------------------

    def create(self, body, idempotency_key: str) -> tuple[dict, int]:
        """Accept a generation request. Returns (task view, http status)."""
        request_doc = body.model_dump(mode="json")
        request_hash = request_fingerprint(request_doc)

        with self._ws.transaction() as state:
            ledger = state["idempotency"]["generations"]
            existing = ledger.get(idempotency_key)
            if existing is not None and existing.get("request_hash") != request_hash:
                legacy_upgrade = state.get("legacy_upgrade")
                migration_refs = (
                    legacy_upgrade.get("refs")
                    if isinstance(legacy_upgrade, dict)
                    else None
                )
                replay_bindings = (
                    migration_refs.get("generation_idempotency")
                    if isinstance(migration_refs, dict)
                    else None
                )
                binding = (
                    replay_bindings.get(idempotency_key)
                    if isinstance(replay_bindings, dict)
                    else None
                )
                if not (
                    isinstance(binding, dict)
                    and binding.get("task_id") == existing.get("task_id")
                    and binding.get("request_hash") == request_hash
                ):
                    ledger_lookup(ledger, idempotency_key, request_hash)
            if existing:
                original = state["tasks"].get(existing["task_id"])
                if original is None:
                    raise _not_found()
                status = (
                    200
                    if original["state"] in TERMINAL_STATES
                    else 202
                )
                return self._task_view(original), status

            # Admission is atomic with the shutdown check: ExitGate decides
            # under one lock whether this task may start (a task already holds
            # the slot → GENERATOR_BUSY) or whether the app is already closing
            # → APP_CLOSING. Nothing outside that lock may consult a separate
            # "accepting" flag.
            task_id = "g" + secrets.token_hex(8)
            with self._gate.admission(task_id):
                target_ids = self._normalize_targets(body.targets)
                policy, snapshot_sources = self._validate_inputs(state, body, target_ids)
                config = state["configs"][body.config_id]

                personal_book = personal_book_of(state)
                now = _now()
                state["task_seq"] += 1
                snapshot_revisions = {
                    "config_id": config["id"],
                    "config_revision": config["revision"],
                    "policy_revision": policy["revision"],
                    "source_book_revision": snapshot_sources["revision"],
                    "personal_rules_revision": personal_book["revision"],
                    "capability_revision": CAPABILITY_REVISION,
                }
                task = {
                    "id": task_id,
                    "state": "queued",
                    "stage": None,
                    "_stage": None,
                    "cancel_requested": False,
                    "snapshot_revisions": snapshot_revisions,
                    "targets": [
                        {
                            "target": target,
                            "state": "queued",
                            "stage": None,
                            "artifact_ids": [],
                            "diagnostics": [],
                        }
                        for target in target_ids
                    ],
                    "source_fetches": [],
                    "diagnostics": [],
                    "rehearsal": None,
                    "version_id": None,
                    "created_at": now,
                    "updated_at": now,
                    "_seq": state["task_seq"],
                    "_config_id": config["id"],
                    "_config_name": config["name"],
                    "_config_revision": config["revision"],
                    "_policy_revision": policy["revision"],
                    "_source_book_revision": snapshot_sources["revision"],
                    "_personal_rules_revision": personal_book["revision"],
                    "_capability_revision": CAPABILITY_REVISION,
                }
                state["tasks"][task_id] = task
                state["idempotency"]["generations"][idempotency_key] = {
                    "task_id": task_id,
                    "request_hash": request_hash,
                    "created_at": now,
                }
                # Immutable snapshot: deep copies + sealed URIs only. Plaintext
                # is decrypted inside the worker and never crosses this
                # boundary.
                document = compose_personal(
                    policy["document"], personal_book["items"]
                )
                self._snapshots[task_id] = {
                    "config": deepcopy(config),
                    "targets": list(target_ids),
                    # The personal exception table is applied at snapshot
                    # time: enabled rows are spliced in, disabled rows still
                    # remove their key from the document.
                    "policy_document": deepcopy(document),
                    # Kept only to name rows in shadow diagnostics; the
                    # composed document above is what actually renders.
                    "personal_items": deepcopy(personal_book["items"]),
                    "sources": snapshot_sources,
                }
                self._cancel_flags[task_id] = threading.Event()

        try:
            thread = threading.Thread(
                target=self._run,
                args=(task_id,),
                name=f"generation-{task_id}",
                daemon=True,
            )
            thread.start()
            # Keep the handle: ``abort()`` (test seam and teardown) joins this
            # thread. Without it a gated worker cannot be stopped, and a parked
            # worker keeps the exit-gate slot for the life of the process.
            self._thread = thread
        except Exception:
            self._finish(
                task_id,
                "failed",
                [_diag("LOCAL_IO_FAILED", "The worker could not start.")],
            )
            # The slot was reserved before the thread existed, and no worker
            # will ever run `_run`'s finally: release it here, under exactly
            # the same ordering (staging dir and queues first, slot last).
            self._teardown_worker(task_id)
        return self._task_view(state["tasks"][task_id]), 202

    @staticmethod
    def _normalize_targets(requested: list[str] | None) -> list[str]:
        """Validate a target subset and return it in capability-table order."""
        supported = output_formats()
        selected = list(supported) if requested is None else requested
        if (
            not selected
            or len(set(selected)) != len(selected)
            or any(target not in supported for target in selected)
        ):
            raise ApiError(
                422,
                ErrorCode.INVALID_INPUT,
                "Select one or more supported targets.",
                [_diag("INVALID_INPUT", "Select only supported targets.", field="targets")],
            )
        chosen = set(selected)
        return [target for target in supported if target in chosen]

    def _validate_retry(
        self, state: dict[str, Any], body, target_ids: list[str]
    ) -> None:
        if body.retry_of is None:
            return
        original = state.get("tasks", {}).get(body.retry_of)
        if original is None:
            raise _not_found()
        if original.get("state") not in TERMINAL_STATES:
            raise ApiError(
                409,
                ErrorCode.RETRY_CONFLICT,
                "Only a completed task can be retried.",
                [],
            )
        if original.get("_config_id") != body.config_id:
            raise ApiError(
                422,
                ErrorCode.INVALID_INPUT,
                "A retry must use the original configuration.",
                [_diag("INVALID_INPUT", "retry_of must use the same config_id.", field="config_id")],
            )
        retryable = {
            run["target"]
            for run in original.get("targets", [])
            if run.get("state") in {"failed", "cancelled", "interrupted"}
        }
        if not target_ids or not set(target_ids).issubset(retryable):
            raise ApiError(
                422,
                ErrorCode.INVALID_INPUT,
                "Retry targets must be a non-empty subset of unsuccessful targets.",
                [_diag("INVALID_INPUT", "Select only failed, cancelled, or interrupted targets.", field="targets")],
            )

    def _validate_inputs(
        self, state: dict[str, Any], body, target_ids: list[str]
    ) -> tuple[dict, dict[str, Any]]:
        """Resolve a saved config and seal only its ordered source references."""
        self._validate_retry(state, body, target_ids)
        config = state.get("configs", {}).get(body.config_id)
        if config is None:
            raise _not_found()
        if config["revision"] != body.config_revision:
            raise _revision_conflict(
                "The configuration changed since it was selected; refresh and resubmit."
            )

        policy_state = state.get("policy") or {}
        policy_version = next(
            (v for v in policy_state.get("versions", [])
             if v.get("revision") == config["policy_revision"]),
            None,
        )
        if policy_version is None:
            raise _revision_conflict(
                "The policy revision pinned by this configuration is no longer available."
            )
        book = book_of(state)
        snapshot_sources = self._snapshot_sources(book, config["sources"])
        policy = {
            "revision": config["policy_revision"],
            "document": deepcopy(policy_version["document"]),
        }
        return policy, snapshot_sources

    @staticmethod
    def _snapshot_sources(
        book: dict[str, Any], references: list[dict[str, Any]] | None = None
    ) -> dict[str, Any]:
        """Seal the referenced sources in configuration order with overrides."""
        subscriptions: list[dict[str, Any]] = []
        inline: list[dict[str, Any]] = []
        items = {item["id"]: item for item in book["items"]}
        selected = references if references is not None else [
            {"source_id": item["id"]} for item in book["items"] if item.get("enabled")
        ]
        for reference in selected:
            item = items.get(reference["source_id"])
            if item is None:
                raise _revision_conflict(
                    "A source referenced by this configuration no longer exists."
                )
            common = {
                "source_id": item["id"],
                "name": item["name"],
                "regions": list(reference.get("regions", item.get("regions", []))),
                "excluded": list(reference.get("excluded", item.get("excluded", []))),
            }
            if item["kind"] == "subscription":
                subscriptions.append({
                    **common,
                    "url_sealed": item["url_sealed"],
                    "last_good_snapshot": deepcopy(item.get("last_good_snapshot")),
                })
            elif item.get("nodes"):
                inline.append({**common, "nodes": deepcopy(item["nodes"])})
        return {
            "revision": book["revision"],
            "subscriptions": subscriptions,
            "inline": inline,
        }

    def get_task(self, task_id: str) -> dict:
        task = self._ws.state.get("tasks", {}).get(task_id)
        if task is None:
            raise _not_found()
        return self._task_view(task)

    def list_tasks(self, cursor: str | None, limit: int) -> dict:
        tasks = sorted(
            self._ws.state.get("tasks", {}).values(),
            key=lambda t: t["_seq"],
            reverse=True,
        )
        return cursor_page(tasks, cursor, limit, self._task_view)

    def cancel(self, task_id: str) -> dict:
        """Cooperative cancel: flips cancel_requested (202), refuses during
        commit (409 COMMIT_IN_PROGRESS), echoes terminal tasks unchanged."""
        with self._ws.transaction() as state:
            task = state["tasks"].get(task_id)
            if task is None:
                raise _not_found()
            if task["state"] in TERMINAL_STATES:
                return self._task_view(task)
            if task.get("_stage") in ("staging", _COMMIT_STAGE):
                raise ApiError(
                    409,
                    ErrorCode.COMMIT_IN_PROGRESS,
                    "The task is publishing; cancellation is no longer "
                    "possible.",
                    [],
                )
            task["cancel_requested"] = True
            for run in task.get("targets", []):
                if run["state"] == "queued":
                    run["state"] = "cancelled"
                    run["stage"] = None
            self._sync_version_targets(state, task)
            task["updated_at"] = _now()
            flag = self._cancel_flags.get(task_id)
            if flag is not None:
                flag.set()
            return self._task_view(task)

    def active_task_id(self) -> str | None:
        """Current slot holder (None when idle). Read from the exit gate, so
        this and the shutdown decision can never disagree."""
        return self._gate.active_task_id

    def abort(self) -> None:
        """Simulate a crash / stop the worker cleanly for teardown."""
        self._abort.set()
        if self._thread is not None:
            self._thread.join(timeout=10)
            self._thread = None

    # ------------------------------------------------------------------
    # worker
    # ------------------------------------------------------------------

    def _set_source_fetch_stage(self, task_id: str) -> None:
        with self._ws.transaction() as state:
            task = state["tasks"].get(task_id)
            if task is None:
                return
            task["state"] = "running"
            task["stage"] = "preparing"
            task["_stage"] = "snapshot"
            task["updated_at"] = _now()

    def _record_source_fetches(
        self, task_id: str, records: list[dict[str, Any]]
    ) -> None:
        with self._ws.transaction() as state:
            task = state["tasks"].get(task_id)
            if task is None:
                return
            task["source_fetches"] = deepcopy(records)
            task["updated_at"] = _now()

    def _persist_subscription_snapshot(
        self, source: dict[str, Any], snapshot: dict[str, str]
    ) -> None:
        """Cache last-good encrypted content without changing config revisions."""
        with self._ws.transaction() as state:
            current = next(
                (
                    item
                    for item in book_of(state)["items"]
                    if item.get("id") == source["source_id"]
                ),
                None,
            )
            if (
                current is not None
                and current.get("kind") == "subscription"
                and current.get("url_sealed") == source["url_sealed"]
            ):
                current["last_good_snapshot"] = deepcopy(snapshot)

    def _prepare_subscription_snapshots(
        self, task_id: str, snapshot: dict[str, Any]
    ) -> None:
        """Fetch each referenced subscription once and share it across targets."""
        subscriptions = snapshot["sources"]["subscriptions"]
        if not subscriptions:
            return
        self._set_source_fetch_stage(task_id)
        records: list[dict[str, Any]] = []
        for source in subscriptions:
            attempted_at = _now()
            fetched_at: str | None = None
            nodes: list[tuple[str, Any]] = []
            status = "unavailable"
            fallback_reason: dict[str, str] | None = None
            try:
                url = self._ws.secrets.open(source["url_sealed"])
                content = self._source_fetch(url)
                # Keep preview validation and per-node compatibility results
                # in one source snapshot transaction; valid empty lists are usable.
                parse_subscription(content)
                nodes = parse_subscription_node_links(content)
                fetched_at = _now()
                last_good = {
                    "fetched_at": fetched_at,
                    "content_sealed": self._ws.secrets.seal(content),
                }
                self._persist_subscription_snapshot(source, last_good)
                source["last_good_snapshot"] = last_good
                status = "fresh"
            except SubscriptionParseError as exc:
                fallback_reason = redacted_subscription_error(exc)
            except Exception as exc:  # noqa: BLE001 - never expose fetch exceptions
                fallback_reason = redacted_subscription_error(exc)

            if status != "fresh":
                last_good = source.get("last_good_snapshot")
                if isinstance(last_good, dict) and last_good.get("content_sealed"):
                    try:
                        cached_content = self._ws.secrets.open(
                            last_good["content_sealed"]
                        )
                        parse_subscription(cached_content)
                        nodes = parse_subscription_node_links(cached_content)
                        fetched_at = last_good.get("fetched_at")
                        status = "fallback"
                    except Exception:  # noqa: BLE001 - corrupted cache is unavailable
                        nodes = []
                        fetched_at = None
                        status = "unavailable"
                else:
                    nodes = []
                    fetched_at = None
                    status = "unavailable"

            source["subscription_nodes"] = nodes
            source["fetch_status"] = status
            record = {
                "source_id": source["source_id"],
                "source_name": source["name"],
                "status": status,
                "fetched_at": fetched_at,
                "attempted_at": attempted_at,
                "fallback_reason": fallback_reason,
                "node_count": len(nodes),
            }
            source["fetch_record"] = record
            records.append(record)
            self._record_source_fetches(task_id, records)

    def _run(self, task_id: str) -> None:
        staging = release_fs.staging_dir(self._ws.run_dir, task_id)
        try:
            snapshot = self._snapshots[task_id]
            if {"node_links", "singbox"} & set(snapshot["targets"]):
                self._prepare_subscription_snapshots(task_id, snapshot)
            for target_id in snapshot["targets"]:
                if self._is_cancelled(task_id):
                    self._cancel_queued_targets(task_id)
                    break
                try:
                    self._run_target(task_id, target_id, snapshot, staging)
                except _Aborted:
                    raise
                except _Cancelled:
                    self._set_target_result(task_id, target_id, "cancelled", [])
                    self._cancel_queued_targets(task_id)
                    break
                except ArtifactFailure as exc:
                    diags = [_diag(
                        exc.code,
                        exc.message,
                        target=target_id,
                    )]
                    self._set_target_result(task_id, target_id, "failed", diags)
                except ApiError as exc:
                    diags = [_diag(exc.code, exc.message, target=target_id)]
                    diags.extend(
                        {**item, "target": target_id}
                        for item in exc.details
                    )
                    self._set_target_result(task_id, target_id, "failed", diags)
                except OSError:
                    self._set_target_result(
                        task_id,
                        target_id,
                        "failed",
                        [_diag(
                            "LOCAL_IO_FAILED",
                            "A local write or read failed.",
                            target=target_id,
                        )],
                    )
                except Exception:
                    self._set_target_result(
                        task_id,
                        target_id,
                        "failed",
                        [_diag(
                            "INTERNAL_ERROR",
                            "Generation failed with an unexpected error.",
                            target=target_id,
                        )],
                    )

            task = self._ws.state["tasks"][task_id]
            runs = task.get("targets", [])
            if task.get("cancel_requested"):
                final_state = "cancelled"
            elif runs and all(run["state"] == "succeeded" for run in runs):
                final_state = "succeeded"
            elif any(run["state"] == "succeeded" for run in runs):
                final_state = "partial"
            else:
                final_state = "failed"
            diagnostics = [
                diagnostic
                for run in runs
                for diagnostic in run.get("diagnostics", [])
            ]
            self._finish(task_id, final_state, diagnostics)
        except _Aborted:
            return  # simulated crash: no state writes
        except Exception:
            diagnostic = _diag(
                "INTERNAL_ERROR",
                "Generation failed with an unexpected error.",
            )
            self._finish(task_id, "failed", [diagnostic])
        finally:
            # Single owner of the per-task teardown, for every exit from the
            # worker including the simulated crash (`_Aborted`) and a
            # BaseException: the staging dir and the worker's queues go first,
            # and only then is the exit-gate slot freed — so a shutdown
            # accepted right after the release cannot close the workspace
            # while this worker still touches storage.
            self._teardown_worker(task_id)

    def _run_target(
        self,
        task_id: str,
        target_id: str,
        snapshot: dict[str, Any],
        staging: Path,
    ) -> None:
        diagnostics: list[dict[str, Any]] = []
        if target_id in {"mihomo", "singbox"} and snapshot["policy_document"].get("ad_block"):
            diagnostics.append({
                "code": "AD_BLOCK_RETIRED",
                "severity": "warning",
                "message": "旧版内置广告名单已停用，本次生成不会自动加入该名单。",
            })
        bound = self._stage_parse(task_id, snapshot, diagnostics, target_id)
        plan = None
        if target_id in {"mihomo", "singbox"}:
            self._enter(task_id, "compiling", target_id)
            plan = build_plan(snapshot["policy_document"])
            self._enter(task_id, "validating", target_id)
            diagnostics.extend(
                self._stage_validate(
                    plan,
                    snapshot.get("personal_items") or [],
                    {target_id},
                )
            )
        self._enter(task_id, "rendering", target_id)
        rendered = self._stage_render(plan, bound, diagnostics, [target_id])
        rehearsal = self._stage_rehearse(rendered, snapshot)
        if rehearsal is not None:
            # Record BEFORE publication: a failed target keeps its rehearsal.
            self._record_rehearsal(task_id, rehearsal)
            failure = rehearsal_failure_message(rehearsal)
            if failure is not None:
                raise ArtifactFailure("SCENARIO_REHEARSAL_FAILED", failure)
        self._enter(task_id, "staging", target_id)
        target_staging = staging / target_id
        files = self._stage_write(task_id, rendered, target_staging)
        self._enter(task_id, "committing", target_id)
        self._stage_commit_target(
            task_id, target_id, snapshot, files, target_staging, diagnostics
        )

    def _teardown_worker(self, task_id: str) -> None:
        """Remove this task's staging dir and queues, then free the slot.

        ``_run``'s ``finally`` and the thread-start-failure path both call
        this, so neither can leak the single execution slot (a leaked slot
        makes every later ``/desktop/v1/shutdown`` 409 GENERATOR_BUSY forever)
        nor leave a snapshot behind. ``ExitGate.release`` is identity-checked,
        so a double release is a no-op.
        """
        release_fs.remove_staging_dir(self._ws.run_dir, task_id)
        self._snapshots.pop(task_id, None)
        self._cancel_flags.pop(task_id, None)
        self._gate.release(task_id)

    def _enter(
        self, task_id: str, stage: str, target_id: str | None = None
    ) -> None:
        """Stage boundary: persist the stage, honour cancel, wait at gates."""
        if self._abort.is_set():
            raise _Aborted()
        self._check_cancel(task_id)
        self._set_stage(task_id, stage, target_id)
        public_stage = {
            "snapshot": "preparing",
            "parsing": "preparing",
            "compiling": "rendering",
            "validating": "validating",
            "rendering": "rendering",
            "staging": "publishing",
            "committing": "publishing",
        }[stage]
        gate_names = []
        if target_id is not None:
            gate_names.extend(
                (f"gate_{target_id}_{stage}", f"gate_{target_id}_{public_stage}")
            )
        gate_names.extend((f"gate_{stage}", f"gate_{public_stage}"))
        gate = next(
            (self.hooks[name] for name in gate_names if self.hooks.get(name) is not None),
            None,
        )
        while gate is not None and not gate.is_set():
            if self._abort.is_set():
                raise _Aborted()
            if stage not in ("staging", _COMMIT_STAGE) and self._is_cancelled(task_id):
                raise _Cancelled()
            time.sleep(0.01)
        if self._abort.is_set():
            raise _Aborted()
        if stage not in ("staging", _COMMIT_STAGE):
            self._check_cancel(task_id)

    def _check_cancel(self, task_id: str) -> None:
        if self._is_cancelled(task_id):
            raise _Cancelled()

    def _is_cancelled(self, task_id: str) -> bool:
        flag = self._cancel_flags.get(task_id)
        return bool(flag and flag.is_set())

    def _set_stage(
        self, task_id: str, stage: str, target_id: str | None = None
    ) -> None:
        public_stage = {
            "snapshot": "preparing",
            "parsing": "preparing",
            "compiling": "rendering",
            "validating": "validating",
            "rendering": "rendering",
            "staging": "publishing",
            "committing": "publishing",
        }[stage]
        with self._ws.transaction() as state:
            task = state["tasks"][task_id]
            task["_stage"] = stage
            task["stage"] = public_stage
            task["state"] = "running"
            for run in task.get("targets", []):
                if target_id is None or run["target"] == target_id:
                    if run["state"] == "queued":
                        run["state"] = "running"
                    run["stage"] = public_stage
            self._sync_version_targets(state, task)
            task["updated_at"] = _now()

    def _set_target_result(
        self,
        task_id: str,
        target_id: str,
        state_name: str,
        diagnostics: list[dict[str, Any]],
        artifact_ids: list[str] | None = None,
    ) -> None:
        with self._ws.transaction() as state:
            task = state["tasks"].get(task_id)
            if task is None:
                return
            normalized = [
                {**item, "target": item.get("target") or target_id}
                for item in diagnostics
            ]
            for run in task.get("targets", []):
                if run["target"] == target_id:
                    run.update({
                        "state": state_name,
                        "stage": None,
                        "diagnostics": deepcopy(normalized),
                    })
                    if artifact_ids is not None:
                        run["artifact_ids"] = list(artifact_ids)
                    break
            task["diagnostics"] = [
                diagnostic
                for run in task.get("targets", [])
                for diagnostic in run.get("diagnostics", [])
            ]
            self._sync_version_targets(state, task)
            task["updated_at"] = _now()

    def _cancel_queued_targets(self, task_id: str) -> None:
        with self._ws.transaction() as state:
            task = state["tasks"].get(task_id)
            if task is None:
                return
            for run in task.get("targets", []):
                if run["state"] == "queued":
                    run["state"] = "cancelled"
                    run["stage"] = None
            self._sync_version_targets(state, task)
            task["updated_at"] = _now()

    @staticmethod
    def _sync_version_targets(state: dict[str, Any], task: dict[str, Any]) -> None:
        version = state.get("versions", {}).get(task.get("version_id"))
        if version is None:
            return
        version["targets"] = {
            run["target"]: {
                "state": run["state"],
                "artifact_ids": list(run.get("artifact_ids", [])),
                "diagnostics": deepcopy(run.get("diagnostics", [])),
            }
            for run in task.get("targets", [])
        }

    # ---- stages --------------------------------------------------------

    def _stage_parse(
        self,
        task_id: str,
        snapshot: dict[str, Any],
        diagnostics: list[dict[str, Any]],
        target_id: str,
    ) -> dict[str, Any]:
        """Decrypt + re-parse every inline source node and subscription URL.

        Plaintext (node URIs, subscription URLs) lives only in the returned
        dict for the worker's lifetime.
        """
        self._enter(task_id, "parsing", target_id)
        inline: list[tuple[str, Any]] = []
        inline_source_ids: list[dict[str, str]] = []
        for source in snapshot["sources"]["inline"]:
            source_regions = list(source.get("regions", []))
            excluded = set(source.get("excluded", []))
            region_matched = 0
            for stored in source["nodes"]:
                if not name_in_regions(stored["alias"], source_regions):
                    continue
                region_matched += 1
                if stored["alias"] in excluded:
                    continue
                try:
                    uri = self._ws.secrets.open(stored["enc_uri"])
                except Exception:
                    diagnostics.append(
                        _diag(
                            "STORAGE_CORRUPT",
                            "Stored node secret could not be opened.",
                            node_id=stored["node_id"],
                        )
                    )
                    continue
                try:
                    parsed = parse_vless_uri(uri)
                except NodeParseError as exc:
                    diagnostics.append(
                        _diag(
                            _target_node_failure_code(exc.code),
                            exc.message,
                            node_id=stored["node_id"],
                            severity=(
                                "warning"
                                if exc.code == "UNSUPPORTED_NODE"
                                else "error"
                            ),
                        )
                    )
                    continue
                inline.append((stored["alias"], parsed))
                inline_source_ids.append({
                    "source_id": source["source_id"],
                    "source_kind": "inline",
                })
            if source_regions and source["nodes"] and region_matched == 0:
                diagnostics.append(
                    {
                        "code": "SOURCE_REGION_EMPTY",
                        "message": "该来源没有节点属于所选地区，生成产物中不会包含它的节点。",
                        "source_id": source["source_id"],
                        "target": target_id,
                        "severity": "warning",
                    }
                )

        subscriptions = snapshot["sources"]["subscriptions"]
        labels = _provider_labels(subscriptions)
        providers: list[dict[str, Any]] = []
        if target_id == "mihomo":
            for source in subscriptions:
                try:
                    url = self._ws.secrets.open(source["url_sealed"])
                except Exception:
                    diagnostics.append(
                        _diag(
                            "STORAGE_CORRUPT",
                            "Stored subscription URL could not be opened.",
                        )
                    )
                    continue
                providers.append(
                    {
                        "source_id": source["source_id"],
                        "prefix": f"[{labels[source['source_id']]}] ",
                        "url": url,
                        "excluded": list(source.get("excluded", [])),
                        "regions": list(source.get("regions", [])),
                    }
                )

        nodes_for_links = list(inline)
        nodes_for_singbox = list(inline)
        singbox_node_sources = list(inline_source_ids)
        if target_id in {"node_links", "singbox"}:
            unavailable = [
                source
                for source in subscriptions
                if source.get("fetch_status") == "unavailable"
            ]
            if unavailable:
                raise ArtifactFailure(
                    "SOURCE_SNAPSHOT_UNAVAILABLE",
                    "A subscription refresh failed and no usable snapshot is available; node-based targets cannot be complete.",
                )
            for source in subscriptions:
                source_nodes = source.get("subscription_nodes", [])
                excluded = set(source.get("excluded", []))
                regions = list(source.get("regions", []))
                region_matched = 0
                for candidate_index, candidate in enumerate(source_nodes, start=1):
                    alias = candidate.name
                    if not name_in_regions(alias, regions):
                        continue
                    region_matched += 1
                    if alias in excluded:
                        continue
                    if candidate.node is None:
                        if target_id == "singbox":
                            message = (
                                f"Subscription node #{candidate_index} was skipped because "
                                "its share-link fields are invalid or unsupported."
                            )
                        else:
                            message = (
                                f"Source '{_safe_node_link_label(source.get('name'))}', "
                                f"node '{_safe_node_link_label(alias)}' was skipped: "
                                f"{candidate.failure or 'Node link cannot be represented.'}"
                            )[:256]
                        failure_code = _target_node_failure_code(
                            candidate.failure_code or "TARGET_SKIPPED_NODE"
                        )
                        diagnostics.append(
                            {
                                "code": failure_code,
                                "message": message,
                                "source_id": source["source_id"],
                                "target": target_id,
                                "severity": "warning",
                            }
                        )
                        continue
                    if target_id == "node_links":
                        nodes_for_links.append((alias, candidate.node))
                    else:
                        nodes_for_singbox.append((alias, candidate.node))
                        singbox_node_sources.append({
                            "source_id": source["source_id"],
                            "source_kind": "subscription",
                        })
                if regions and source_nodes and region_matched == 0:
                    diagnostics.append(
                        {
                            "code": "SOURCE_REGION_EMPTY",
                            "message": "该来源没有节点属于所选地区，生成产物中不会包含它的节点。",
                            "source_id": source["source_id"],
                            "target": target_id,
                            "severity": "warning",
                        }
                    )

        errors = [d for d in diagnostics if d["severity"] == "error"]
        if errors:
            raise ArtifactFailure(
                errors[0]["code"],
                "Generation aborted; see task diagnostics.",
            )
        return {
            "inline": inline,
            "nodes_for_links": nodes_for_links,
            "nodes_for_singbox": nodes_for_singbox,
            "singbox_node_sources": singbox_node_sources,
            "providers": providers,
        }

    def _stage_validate(
        self,
        plan,
        personal_items: list[dict[str, Any]] | None = None,
        target_ids: set[str] | None = None,
    ) -> list[dict[str, Any]]:
        diags: list[dict[str, Any]] = []
        in_use = set(target_ids) if target_ids is not None else set(TARGETS)
        target_scope = next(iter(in_use)) if len(in_use) == 1 else None
        # Node-only deliveries have no dependency on routing or DNS intent.
        if not any(TARGETS[family].emit is not None for family in in_use):
            return diags
        document = _plan_document(plan)
        report = validate_policy(document, in_use_formats=in_use)
        for d in report["diagnostics"]:
            if target_scope is not None and d.get("target") not in (None, target_scope):
                continue
            if d["severity"] == "error":
                if d["code"] == "RULE_SHADOWED" and personal_items:
                    # A shadowed personal row gets the panel banner's Chinese
                    # wording (both rows named) plus an executable next step;
                    # document-row shadows keep the English baseline.
                    line = d.get("line")
                    if isinstance(line, int):
                        reworded = generation_shadow_rewording(
                            document.get("ordered_rules") or [],
                            line - 1,
                            personal_items,
                        )
                        if reworded:
                            d = {**d, "message": reworded}
                raise ArtifactFailure(d["code"], d["message"])
            diags.append(d)
        # Personal-rule conflicts against the composed document (L62: a
        # failed static check must block the export). PERSONAL_RULE_SHADOWED
        # duplicates validate_policy's RULE_SHADOWED (reworded above, so the
        # panel is not spammed twice); OVERRIDES_POLICY cannot fire on the
        # composed document because compose_personal removes same-key
        # document rows — both are skipped here.
        for d in conflicts_for(document, personal_items or []):
            if d["severity"] == "error":
                raise ArtifactFailure(d["code"], d["message"])
            if d["code"] in ("PERSONAL_RULE_SHADOWED", "PERSONAL_RULE_OVERRIDES_POLICY"):
                continue
            diags.append(d)
        return diags

    def _stage_render(
        self,
        plan,
        bound: dict[str, Any],
        diagnostics: list[dict[str, Any]],
        target_ids: list[str],
    ) -> list[RenderedArtifact]:
        """Render the one shared configuration (issue #31).

        Every client importing one version receives the same bytes.
        """
        nodes = _render_nodes(bound["inline"])
        nodes_for_links = _render_nodes(
            bound.get("nodes_for_links", bound["inline"])
        )
        nodes_for_singbox = _render_nodes(
            bound.get("nodes_for_singbox", bound["inline"])
        )
        artifacts: list[RenderedArtifact] = []
        emit_qr = False
        for target_id, descriptor in TARGETS.items():
            if target_id not in target_ids:
                continue
            emit_qr = emit_qr or descriptor.uri_qr
            if descriptor.emit is None:
                continue
            try:
                if target_id == "singbox":
                    content, extra = descriptor.emit(
                        plan,
                        nodes_for_singbox,
                        bound.get("singbox_node_sources", []),
                    )
                else:
                    content, extra = descriptor.emit(
                        plan, nodes, bound["providers"]
                    )
            except ArtifactFailure as exc:
                raise ArtifactFailure(exc.code, exc.message) from exc
            diagnostics.extend(extra)
            config_name = f"{SHARED_STEM}{descriptor.ext}"
            artifacts.append(RenderedArtifact(
                rel_path=f"shared/{config_name}",
                filename=config_name,
                kind=descriptor.kind,
                media_type=descriptor.media_type,
                content=content,
            ))
        if "node_links" in target_ids:
            artifacts.append(
                RenderedArtifact(
                    rel_path="shared/node-links.txt",
                    filename=f"{SHARED_STEM}-nodes.txt",
                    kind="nodes_text",
                    media_type="text/plain",
                    content=nodes_text(nodes_for_links),
                )
            )
        if emit_qr:
            for qr_name, png in qr_pngs(nodes_for_links):
                artifacts.append(
                    RenderedArtifact(
                        rel_path=f"shared/qr/{qr_name}",
                        filename=qr_name,
                        kind="qr_png",
                        media_type="image/png",
                        content=png,
                    )
                )
        return artifacts

    @staticmethod
    def _stage_rehearse(
        rendered: list[RenderedArtifact],
        snapshot: dict[str, Any],
    ) -> dict[str, Any] | None:
        """Pre-export scenario rehearsal over the real rendered artifact.

        Loads the mihomo YAML that is about to be staged and walks its rules
        with first-match-wins semantics, one row per representative traffic
        scenario (L62).

        Scope is the unified routing scheme only, and the scheme is recognised
        by the *rendered structure* — the three rule providers plus the closing
        ``MATCH,REJECT`` — never by ``document.version``: that field is a
        user-editable label (the policy page lets the user rename the document),
        so gating on it made the rehearsal silently disappear for anyone who
        renamed their policy. Pre-unified saved documents (for example
        ``geo-split-mihomo-v4`` with ``MATCH,PROXY``) keep generating
        untouched: their migration is the separate #33 checklist, and judging
        them by unified-scheme expectations would block the user's existing
        configuration outright. Node-only deliveries are skipped too — they
        carry no routing decision.
        """
        artifact = next(
            (a for a in rendered if a.kind == "mihomo_yaml"),
            None,
        )
        if artifact is None:
            return None
        config = yaml.safe_load(artifact.content)
        if not isinstance(config, dict):
            raise ArtifactFailure(
                "INTERNAL_ERROR", "渲染产物不是合法的 YAML 映射，无法预演场景"
            )
        providers = config.get("rule-providers") or {}
        rules = config.get("rules") or []
        closing = str(rules[-1]).strip().upper() if rules else ""
        if not {"foreign-domain", "cn-domain", "cn-ip"}.issubset(providers):
            return None
        if closing != "MATCH,REJECT":
            return None
        keys = personal_rule_keys(snapshot.get("personal_items") or [])
        return rehearse(config, keys)

    def _record_rehearsal(self, task_id: str, rehearsal: dict[str, Any]) -> None:
        """Persist the rehearsal on the task inside one state transaction."""
        with self._ws.transaction() as state:
            task = state["tasks"].get(task_id)
            if task is None:
                return
            task["rehearsal"] = deepcopy(rehearsal)
            task["updated_at"] = _now()

    def _stage_write(
        self,
        task_id: str,
        rendered: list[RenderedArtifact],
        staging: Path,
    ) -> list[dict]:
        """Write all artifacts to staging and verify integrity (sha256)."""
        files: list[dict] = []
        for art in rendered:
            if (
                self.hooks.get("fail_write")
                and art.rel_path.endswith(self.hooks["fail_write"])
            ):
                raise OSError("injected write failure")
            meta = release_fs.write_staged(
                staging, art.rel_path, art.content
            )
            meta["filename"] = art.filename
            meta["kind"] = art.kind
            meta["media_type"] = art.media_type
            files.append(meta)
        if not release_fs.verify_staged(staging, files):
            raise OSError("integrity check failed after staging")
        # Structural checks catch broken serialization before target publication.
        for meta in files:
            path = staging / meta["path"]
            if meta["kind"] == "mihomo_yaml":
                try:
                    parsed = yaml.safe_load(path.read_text(encoding="utf-8"))
                except yaml.YAMLError as exc:
                    raise ArtifactFailure(
                        "INTERNAL_ERROR", "Rendered YAML failed to re-parse."
                    ) from exc
                if not isinstance(parsed, dict):
                    raise ArtifactFailure(
                        "INTERNAL_ERROR", "Rendered YAML is not a mapping."
                    )
            elif meta["kind"] == "singbox_json":
                try:
                    parsed = json.loads(path.read_text(encoding="utf-8"))
                except (json.JSONDecodeError, UnicodeDecodeError) as exc:
                    raise ArtifactFailure(
                        "INTERNAL_ERROR", "Rendered sing-box JSON failed to re-parse."
                    ) from exc
                required = {"log", "dns", "inbounds", "outbounds", "route"}
                if not isinstance(parsed, dict) or not required.issubset(parsed):
                    raise ArtifactFailure(
                        "INTERNAL_ERROR", "Rendered sing-box JSON is incomplete."
                    )
        return files

    def _stage_commit_target(
        self,
        task_id: str,
        target_id: str,
        snapshot: dict[str, Any],
        files: list[dict[str, Any]],
        staging: Path,
        diagnostics: list[dict[str, Any]],
    ) -> None:
        """Atomically publish one target into a building version."""
        hook: Callable | None = self.hooks.get("before_commit")
        if hook is not None:
            hook(self._ws)

        task_before = self._ws.state["tasks"][task_id]
        version_id = task_before.get("version_id") or "v" + secrets.token_hex(8)
        first_target = task_before.get("version_id") is None
        target_dir = release_fs.target_dir(
            self._ws.run_dir, version_id, target_id
        )
        try:
            release_fs.commit_staging(staging, target_dir)
            with self._ws.transaction() as state:
                self._verify_config_snapshot(state, snapshot, task_id)
                task = state["tasks"][task_id]
                config = snapshot["config"]
                artifacts = []
                artifact_ids = []
                for meta in files:
                    relative_path = f"{target_id}/{meta['path']}"
                    artifact_id = hashlib.sha256(
                        f"{version_id}:{relative_path}".encode()
                    ).hexdigest()[:24]
                    artifacts.append({
                        "id": artifact_id,
                        "target": target_id,
                        "filename": meta["filename"],
                        "kind": meta["kind"],
                        "media_type": meta["media_type"],
                        "size_bytes": meta["size_bytes"],
                        "sha256": meta["sha256"],
                        "sensitive": True,
                        "_path": relative_path,
                    })
                    artifact_ids.append(artifact_id)

                version = state["versions"].get(version_id)
                if version is None:
                    version = {
                        "id": version_id,
                        "task_id": task_id,
                        "config_id": config["id"],
                        "config_name": config["name"],
                        "config_revision": config["revision"],
                        "policy_revision": task["_policy_revision"],
                        "policy_version": snapshot["policy_document"]["version"],
                        "source_book_revision": task["_source_book_revision"],
                        "personal_rules_revision": task["_personal_rules_revision"],
                        "capability_revision": task["_capability_revision"],
                        "state": "building",
                        "targets": {},
                        "artifacts": [],
                        "created_at": _now(),
                    }
                    state["versions"][version_id] = version
                version["artifacts"].extend(artifacts)
                task["version_id"] = version_id
                run = next(
                    item for item in task["targets"]
                    if item["target"] == target_id
                )
                target_diagnostics = [
                    {**item, "target": item.get("target") or target_id}
                    for item in diagnostics
                ]
                run.update({
                    "state": "succeeded",
                    "stage": None,
                    "artifact_ids": list(artifact_ids),
                    "diagnostics": deepcopy(target_diagnostics),
                })
                task["diagnostics"] = [
                    diagnostic
                    for target_run in task["targets"]
                    for diagnostic in target_run.get("diagnostics", [])
                ]
                self._sync_version_targets(state, task)
                task["updated_at"] = _now()
        except Exception:
            if first_target:
                release_fs.remove_release_dir(self._ws.run_dir, version_id)
            else:
                release_fs.remove_target_dir(
                    self._ws.run_dir, version_id, target_id
                )
            raise

    def _verify_config_snapshot(
        self, state: dict[str, Any], snapshot: dict[str, Any], task_id: str
    ) -> None:
        task = state["tasks"][task_id]
        stale = []
        config = state.get("configs", {}).get(task["_config_id"])
        if config is None or config["revision"] != task["_config_revision"]:
            stale.append(_diag("STALE_INPUT", "The configuration changed during generation."))
        policy = state.get("policy") or {}
        if not any(v.get("revision") == task["_policy_revision"] for v in policy.get("versions", [])):
            stale.append(_diag("STALE_INPUT", "The pinned policy revision is no longer available."))
        if book_of(state)["revision"] != task["_source_book_revision"]:
            stale.append(_diag("STALE_INPUT", "The source book changed during generation."))
        if personal_book_of(state)["revision"] != task["_personal_rules_revision"]:
            stale.append(_diag("STALE_INPUT", "The personal exception table changed during generation."))
        if task["_capability_revision"] != CAPABILITY_REVISION:
            stale.append(_diag("STALE_INPUT", "The capability revision changed during generation."))
        if stale:
            raise ApiError(409, ErrorCode.STALE_INPUT, "Inputs changed during generation.", stale)

    # ---- completion -----------------------------------------------------

    def _finish(
        self,
        task_id: str,
        state_name: str,
        diagnostics: list[dict[str, Any]],
    ) -> None:
        """Persist the terminal task record.

        The exit-gate slot is *not* released here: ``_run``'s finally (via
        ``_teardown_worker``) is the single owner, which keeps the ordering
        "state written → staging removed → slot freed" in one place.
        """
        with self._ws.transaction() as state:
            task = state["tasks"].get(task_id)
            if task is None:
                return
            task["state"] = state_name
            task["stage"] = None
            task["_stage"] = None
            for run in task.get("targets", []):
                if run["state"] in ("queued", "running"):
                    run["state"] = (
                        "cancelled" if state_name == "cancelled" else "failed"
                    )
                    run["stage"] = None
                    run["diagnostics"] = [
                        {**item, "target": item.get("target") or run["target"]}
                        for item in diagnostics
                    ]
            task["diagnostics"] = [
                diagnostic
                for run in task.get("targets", [])
                for diagnostic in run.get("diagnostics", [])
            ]
            if not task.get("targets"):
                task["diagnostics"] = deepcopy(diagnostics)
            self._sync_version_targets(state, task)
            version = state.get("versions", {}).get(task.get("version_id"))
            if version is not None:
                version["state"] = "complete"
            task["updated_at"] = _now()

    # ---- views -----------------------------------------------------------

    @staticmethod
    def _task_view(task: dict) -> dict[str, Any]:
        return {
            "id": task["id"],
            "state": task["state"],
            "stage": task.get("stage"),
            "cancel_requested": task.get("cancel_requested", False),
            "snapshot_revisions": deepcopy(task.get("snapshot_revisions", {})),
            "targets": deepcopy(task.get("targets", [])),
            "source_fetches": deepcopy(task.get("source_fetches", [])),
            "diagnostics": deepcopy(task.get("diagnostics", [])),
            "rehearsal": deepcopy(task.get("rehearsal")),
            "version_id": task.get("version_id"),
            "created_at": task["created_at"],
            "updated_at": task["updated_at"],
        }


def _plan_document(plan) -> dict[str, Any]:
    """Re-materialize the document a PublicPlan was compiled from, for the
    validating stage's semantic re-check."""
    return {
        "version": plan.version,
        "groups": [
            {
                "name": g.name,
                "type": g.type,
                "members": list(g.members),
                **({"default_member": g.default_member}
                   if g.default_member is not None else {}),
                **({"test_url": g.test_url} if g.test_url else {}),
                **({"interval_seconds": g.interval_seconds}
                   if g.interval_seconds is not None else {}),
                **({"tolerance": g.tolerance} if g.tolerance is not None else {}),
                **({"timeout": g.timeout} if g.timeout is not None else {}),
                **({"max_failed_times": g.max_failed_times}
                   if g.max_failed_times is not None else {}),
            }
            for g in plan.groups
        ],
        "ordered_rules": [
            {
                "type": r.type,
                **({"value": r.value} if r.value is not None else {}),
                "target": r.target,
                **({"no_resolve": r.no_resolve} if r.no_resolve else {}),
            }
            for r in sorted(plan.rules, key=lambda r: r.order)
        ],
        "dns_intent": {
            "default_resolvers": list(plan.dns.default_resolvers),
            "private_domains": list(plan.dns.private_domains),
            "proxy_resolution": plan.dns.proxy_resolution,
            "ipv6": plan.dns.ipv6,
        },
        "rule_sources": [
            {
                "id": s.id,
                "behavior": s.behavior,
                **({"mihomo_url": s.mihomo_url} if s.mihomo_url else {}),
                **({"shadowrocket_url": s.shadowrocket_url}
                   if s.shadowrocket_url else {}),
                **({"singbox_url": s.singbox_url}
                   if s.singbox_url else {}),
                "update_seconds": s.update_seconds,
                "source_ref": s.source_ref,
            }
            for s in plan.sources
        ],
    }

"""Object and reference model for the persisted workspace (I01).

The state document is a set of typed records plus the edges between them. This
module derives both from the snapshot alone: it never writes, never caches and
never imports a service, so the same functions describe a legacy workspace, a
migrated one and a test fixture.

Objects (``kind`` -> record source)::

    source           state["source_book"]["items"][*].id
    config           state["configs"][*]
    policy_revision  state["policy"]["versions"][*].revision (and the current one)
    version          state["versions"][*]
    task             state["tasks"][*]

References (``from.field -> to``)::

    config.sources[*].source_id   -> source
    config.policy_revision        -> policy_revision
    version.config_id             -> config
    version.policy_revision       -> policy_revision
    version.task_id               -> task
    task.config_id                -> config      (runtime "_config_id" or
                                                 snapshot_revisions.config_id)
    task.version_id               -> version

A reference whose target is absent is reported as *dangling* rather than
dropped: it is the evidence a deletion guard is supposed to make unreachable,
and the failure a half-restored workspace would show.

Why derived instead of stored: the layout question in the C-06 decision (single
state file versus per-object records) is still open, and a derived index works
on either. When I02/I03 add records, they extend the two extractors below and
every caller — snapshots, reverse lookups, deletion guards — follows.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any, Iterable

KIND_SOURCE = "source"
KIND_CONFIG = "config"
KIND_POLICY_REVISION = "policy_revision"
KIND_VERSION = "version"
KIND_TASK = "task"

KINDS = (KIND_SOURCE, KIND_CONFIG, KIND_POLICY_REVISION, KIND_VERSION, KIND_TASK)


@dataclass(frozen=True, order=True)
class ObjectRef:
    """One persisted record, addressed by kind and id."""

    kind: str
    id: str

    def as_dict(self) -> dict[str, str]:
        return {"kind": self.kind, "id": self.id}


@dataclass(frozen=True, order=True)
class Reference:
    """A directed edge from one object's field to another object."""

    source: ObjectRef
    field: str
    target: ObjectRef

    def as_dict(self) -> dict[str, Any]:
        return {
            "from": self.source.as_dict(),
            "field": self.field,
            "to": self.target.as_dict(),
        }


def object_refs(state: dict[str, Any]) -> list[ObjectRef]:
    """Every object this state document holds, sorted and deduplicated."""
    found: dict[ObjectRef, None] = {}
    for ref in _source_objects(state):
        found.setdefault(ref, None)
    for ref in _config_objects(state):
        found.setdefault(ref, None)
    for ref in _policy_objects(state):
        found.setdefault(ref, None)
    for ref in _version_objects(state):
        found.setdefault(ref, None)
    for ref in _task_objects(state):
        found.setdefault(ref, None)
    return sorted(found)


def references(state: dict[str, Any]) -> list[Reference]:
    """Every edge between objects, sorted and deduplicated.

    An edge is emitted even when its target is missing; see
    :func:`dangling_references`.
    """
    found: dict[Reference, None] = {}
    for edge in _edges(state):
        found.setdefault(edge, None)
    return sorted(found)


def dangling_references(state: dict[str, Any]) -> list[Reference]:
    """Edges whose target object is not in the state document."""
    present = set(object_refs(state))
    return [edge for edge in references(state) if edge.target not in present]


def referrers(state: dict[str, Any], target: ObjectRef) -> list[Reference]:
    """Edges pointing at ``target``, sorted; used by deletion guards."""
    return [edge for edge in references(state) if edge.target == target]


def is_referenced(state: dict[str, Any], kind: str, object_id: str | int) -> bool:
    return bool(referrers(state, ObjectRef(kind, _text(object_id))))


def snapshot(state: dict[str, Any]) -> dict[str, Any]:
    """Stable evidence document: objects, edges and dangling edges.

    Comparing two snapshots proves whether a migration, a retry or a repeated
    startup changed the object set or any relationship. It intentionally holds
    no timestamps, paths or credentials, so it can be written to a report.
    """
    edges = references(state)
    present = set(object_refs(state))
    return {
        "objects": [ref.as_dict() for ref in sorted(present)],
        "references": [edge.as_dict() for edge in edges],
        "dangling": [
            edge.as_dict() for edge in edges if edge.target not in present
        ],
    }


def counts(state: dict[str, Any]) -> dict[str, int]:
    """Object counts per kind, for compact evidence lines."""
    result = {kind: 0 for kind in KINDS}
    for ref in object_refs(state):
        result[ref.kind] = result.get(ref.kind, 0) + 1
    return result


# ---- extractors ---------------------------------------------------------


def _text(value: Any) -> str:
    return value if isinstance(value, str) else str(value)


def _records(state: dict[str, Any], key: str) -> Iterable[tuple[str, dict[str, Any]]]:
    container = state.get(key)
    if not isinstance(container, dict):
        return ()
    return [
        (_text(record_id), record)
        for record_id, record in container.items()
        if isinstance(record, dict)
    ]


def _source_objects(state: dict[str, Any]) -> Iterable[ObjectRef]:
    book = state.get("source_book")
    items = book.get("items") if isinstance(book, dict) else None
    if not isinstance(items, list):
        return ()
    return [
        ObjectRef(KIND_SOURCE, _text(item["id"]))
        for item in items
        if isinstance(item, dict) and item.get("id") is not None
    ]


def _config_objects(state: dict[str, Any]) -> Iterable[ObjectRef]:
    return [ObjectRef(KIND_CONFIG, record_id) for record_id, _ in _records(state, "configs")]


def _policy_objects(state: dict[str, Any]) -> Iterable[ObjectRef]:
    policy = state.get("policy")
    if not isinstance(policy, dict):
        return ()
    refs: dict[ObjectRef, None] = {}
    for version in policy.get("versions") or []:
        if isinstance(version, dict) and version.get("revision") is not None:
            refs.setdefault(ObjectRef(KIND_POLICY_REVISION, _text(version["revision"])), None)
    if policy.get("revision") is not None:
        refs.setdefault(ObjectRef(KIND_POLICY_REVISION, _text(policy["revision"])), None)
    return refs


def _version_objects(state: dict[str, Any]) -> Iterable[ObjectRef]:
    return [ObjectRef(KIND_VERSION, record_id) for record_id, _ in _records(state, "versions")]


def _task_objects(state: dict[str, Any]) -> Iterable[ObjectRef]:
    return [ObjectRef(KIND_TASK, record_id) for record_id, _ in _records(state, "tasks")]


def _edges(state: dict[str, Any]) -> Iterable[Reference]:
    for config_id, config in _records(state, "configs"):
        owner = ObjectRef(KIND_CONFIG, config_id)
        for entry in config.get("sources") or []:
            source_id = entry.get("source_id") if isinstance(entry, dict) else None
            if source_id is not None:
                yield Reference(owner, "sources", ObjectRef(KIND_SOURCE, _text(source_id)))
        revision = config.get("policy_revision")
        if revision is not None:
            yield Reference(
                owner, "policy_revision", ObjectRef(KIND_POLICY_REVISION, _text(revision))
            )

    for version_id, version in _records(state, "versions"):
        owner = ObjectRef(KIND_VERSION, version_id)
        config_id = version.get("config_id")
        if config_id is not None:
            yield Reference(owner, "config_id", ObjectRef(KIND_CONFIG, _text(config_id)))
        revision = version.get("policy_revision")
        if revision is not None:
            yield Reference(
                owner, "policy_revision", ObjectRef(KIND_POLICY_REVISION, _text(revision))
            )
        task_id = version.get("task_id")
        if task_id is not None:
            yield Reference(owner, "task_id", ObjectRef(KIND_TASK, _text(task_id)))

    for task_id, task in _records(state, "tasks"):
        owner = ObjectRef(KIND_TASK, task_id)
        config_id = task.get("_config_id")
        if config_id is None:
            snapshot_revisions = task.get("snapshot_revisions")
            if isinstance(snapshot_revisions, dict):
                config_id = snapshot_revisions.get("config_id")
        if config_id is not None:
            yield Reference(owner, "config_id", ObjectRef(KIND_CONFIG, _text(config_id)))
        version_id = task.get("version_id")
        if version_id is not None:
            yield Reference(owner, "version_id", ObjectRef(KIND_VERSION, _text(version_id)))

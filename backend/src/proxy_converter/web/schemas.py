"""Pydantic DTOs mirroring contracts/openapi.yaml components.schemas.

All models forbid unknown fields, matching the contract requirement that
request DTOs reject extra properties. Field names stay snake_case because the
contract itself uses snake_case JSON.

Nullability mirrors the contract exactly: fields whose schema is
``anyOf: [type, null]`` accept explicit ``null``; other omittable fields use
``= None`` as a sentinel default so an explicit ``null`` is still rejected.
"""

from __future__ import annotations

from datetime import datetime
from typing import Annotated, Literal

from fastapi import Query
from pydantic import BaseModel, ConfigDict, Field, StringConstraints, model_validator

SafeId = Annotated[
    str, StringConstraints(min_length=1, max_length=64, pattern=r"^[A-Za-z0-9_-]+$")
]
MessageText = Annotated[str, StringConstraints(max_length=256)]
Revision = Annotated[int, Field(ge=1)]
HttpsUrl = Annotated[str, StringConstraints(pattern=r"^https://")]

# Shared list-pagination query shapes; single source for the identical
# cursor/limit pair declared on listGenerations and listReleases.
CursorQuery = Annotated[str | None, Query(max_length=256)]
LimitQuery = Annotated[int, Query(ge=1, le=100)]


class ContractModel(BaseModel):
    model_config = ConfigDict(extra="forbid")


class Diagnostic(ContractModel):
    """Never contains raw input, credentials, secrets or stack traces."""

    code: SafeId
    message: MessageText
    source_id: SafeId | None = None
    target: SafeId | None = None
    node_id: SafeId | None = None
    line: int = Field(default=None, ge=1)  # type: ignore[assignment]
    field: Annotated[str, StringConstraints(max_length=80)] = None  # type: ignore[assignment]
    severity: Literal["error", "warning"]


class ApiErrorBody(ContractModel):
    """components.schemas.Error"""

    code: SafeId
    message: MessageText
    details: list[Diagnostic]


class ErrorResponse(ContractModel):
    error: ApiErrorBody
    request_id: str


class ValidationReport(ContractModel):
    valid: bool
    diagnostics: list[Diagnostic]
    checks: list[Annotated[str, StringConstraints(max_length=80)]]


class Health(ContractModel):
    status: Literal["ready", "starting"]
    version: str
    active_generation: SafeId | None
    # No identity field here on purpose: ``/api/v1/health`` belongs to the
    # reviewed contract (contracts/openapi.yaml), which declares exactly these
    # three properties, and the served OpenAPI document is that file verbatim.
    # Identity proof for the launcher is ``/desktop/v1/handshake`` — a
    # token-bearing call that reports instance id, pid and contract digest.


class TargetCapability(ContractModel):
    """One output-format capability row.

    ``output_format`` is the emitter vocabulary, not a free-form string: the
    legal values are the keys of ``shared.capabilities.TARGET_RULES`` (the
    single source of truth), and ``tests/test_contract.py`` fails if this
    literal and that table ever drift apart.
    """

    output_format: Literal["mihomo", "node_links", "singbox"]
    supported_platforms: list[str]
    scope: str
    static_validation: bool
    client_validation: Literal["unverified", "verified_for_recorded_versions"]
    limitations: list[MessageText]
    capability_revision: Revision


class Limits(ContractModel):
    max_nodes_per_source: int
    max_uri_bytes: int
    max_request_bytes: int


class Session(ContractModel):
    csrf_token: Annotated[str, StringConstraints(min_length=32)]
    api_version: Literal["2"] = "2"
    targets: list[TargetCapability]
    limits: Limits
    capability_revision: Revision


class NodeSummary(ContractModel):
    node_id: SafeId
    alias: Annotated[str, StringConstraints(max_length=120)]
    protocol: Literal["vless"]
    masked_endpoint: MessageText
    flow: str | None
    network: Literal["tcp", "ws", "grpc"]
    security: Literal["tls", "reality"]
    warnings: list[Diagnostic]


class NodeInput(ContractModel):
    """Inline node URI supplied when creating a source; responses are redacted."""

    alias: Annotated[str, StringConstraints(max_length=120)] = None  # type: ignore[assignment]
    uri: Annotated[str, StringConstraints(min_length=1, max_length=8192)]


class SourcePreviewError(ContractModel):
    code: SafeId
    message: MessageText


class SourcePreviewNode(ContractModel):
    """One remote node, redacted: name is needed for exclusion filters."""

    name: Annotated[str, StringConstraints(min_length=1, max_length=512)]
    type: SafeId
    masked_endpoint: MessageText


class SourcePreview(ContractModel):
    fetched_at: datetime | None
    error: SourcePreviewError | None
    nodes: list[SourcePreviewNode]


class Source(ContractModel):
    id: SafeId
    name: Annotated[str, StringConstraints(min_length=1, max_length=80)]
    kind: Literal["subscription", "inline"]
    enabled: bool
    revision: Revision
    created_at: datetime
    updated_at: datetime
    node_count: int = Field(ge=0)
    masked_url: str | None
    excluded: list[Annotated[str, StringConstraints(max_length=512)]]
    regions: list[Annotated[str, StringConstraints(max_length=8)]]
    preview: SourcePreview | None
    nodes: list[NodeSummary]


class SourceList(ContractModel):
    revision: Revision
    items: list[Source]


class CreateSource(ContractModel):
    kind: Literal["subscription", "inline"]
    name: Annotated[str, StringConstraints(min_length=1, max_length=80)]
    url: HttpsUrl | None = None
    nodes: list[NodeInput] | None = Field(default=None, max_length=64)


class PatchSource(ContractModel):
    expected_revision: Revision
    name: Annotated[str, StringConstraints(min_length=1, max_length=80)] = None  # type: ignore[assignment]
    enabled: bool = None  # type: ignore[assignment]
    excluded: list[Annotated[str, StringConstraints(max_length=512)]] = None  # type: ignore[assignment]
    regions: list[Annotated[str, StringConstraints(max_length=8)]] = None  # type: ignore[assignment]

    @model_validator(mode="after")
    def _requires_a_change(self) -> "PatchSource":
        if (
            self.name is None
            and self.enabled is None
            and self.excluded is None
            and self.regions is None
        ):
            raise ValueError("at least one changed field is required")
        return self


class ConfigSourceRef(ContractModel):
    source_id: SafeId
    regions: list[Annotated[str, StringConstraints(max_length=8)]] = Field(
        default=None, exclude_if=lambda value: value is None
    )  # type: ignore[assignment]
    excluded: list[Annotated[str, StringConstraints(max_length=512)]] = Field(
        default=None, exclude_if=lambda value: value is None
    )  # type: ignore[assignment]


class Config(ContractModel):
    id: SafeId
    name: Annotated[str, StringConstraints(min_length=1, max_length=80)]
    revision: Revision
    policy_revision: Revision
    sources: list[ConfigSourceRef] = Field(max_length=64)
    created_at: datetime
    updated_at: datetime
    version_count: int = Field(ge=0)
    last_version_id: SafeId | None


class ConfigList(ContractModel):
    items: list[Config]


class CreateConfig(ContractModel):
    name: Annotated[str, StringConstraints(min_length=1, max_length=80)]
    policy_revision: Revision
    sources: list[ConfigSourceRef] = Field(max_length=64)


class PatchConfig(ContractModel):
    expected_revision: Revision
    name: Annotated[str, StringConstraints(min_length=1, max_length=80)] = None  # type: ignore[assignment]
    policy_revision: Revision = None  # type: ignore[assignment]
    sources: list[ConfigSourceRef] = Field(default=None, max_length=64)  # type: ignore[assignment]

    @model_validator(mode="after")
    def _requires_a_change(self) -> "PatchConfig":
        if self.name is None and self.policy_revision is None and self.sources is None:
            raise ValueError("at least one changed field is required")
        return self


PersonalRuleType = Literal[
    "domain",
    "domain_suffix",
    "domain_keyword",
    "process_name",
    "ip_cidr",
    "ip_cidr6",
]


class PersonalRule(ContractModel):
    id: SafeId
    type: PersonalRuleType
    value: Annotated[str, StringConstraints(min_length=1, max_length=1024)]
    target: Annotated[str, StringConstraints(min_length=1, max_length=120)]
    note: Annotated[str, StringConstraints(max_length=256)]
    enabled: bool
    source: Literal["builtin", "user"]
    revision: Revision
    created_at: datetime
    updated_at: datetime


class PersonalRuleList(ContractModel):
    revision: Revision
    items: list[PersonalRule]
    conflicts: list[Diagnostic]


class CreatePersonalRule(ContractModel):
    type: PersonalRuleType
    value: Annotated[str, StringConstraints(min_length=1, max_length=1024)]
    target: Annotated[str, StringConstraints(min_length=1, max_length=120)]
    note: Annotated[str, StringConstraints(max_length=256)] = ""
    enabled: bool | None = None


class PatchPersonalRule(ContractModel):
    expected_revision: Revision
    type: PersonalRuleType = None  # type: ignore[assignment]
    value: Annotated[str, StringConstraints(min_length=1, max_length=1024)] = None  # type: ignore[assignment]
    target: Annotated[str, StringConstraints(min_length=1, max_length=120)] = None  # type: ignore[assignment]
    note: Annotated[str, StringConstraints(max_length=256)] = None  # type: ignore[assignment]
    enabled: bool = None  # type: ignore[assignment]

    @model_validator(mode="after")
    def _requires_a_change(self) -> "PatchPersonalRule":
        if (
            self.type is None
            and self.value is None
            and self.target is None
            and self.note is None
            and self.enabled is None
        ):
            raise ValueError("at least one changed field is required")
        return self


class PersonalRuleOrder(ContractModel):
    expected_revision: Revision
    ids: list[SafeId] = Field(min_length=1, max_length=512)


class PersonalRuleOrderResult(ContractModel):
    revision: Revision
    items: list[PersonalRule]


class PolicyGroup(ContractModel):
    name: Annotated[str, StringConstraints(min_length=1, max_length=120)]
    type: Literal["select", "url_test"]
    members: list[Annotated[str, StringConstraints(min_length=1, max_length=120)]]
    # default_member is nullable in the contract; test_url / interval_seconds
    # are absent-or-value, so they drop out of responses instead of
    # serializing a contract-illegal null.
    default_member: str | None = None
    test_url: HttpsUrl = Field(  # type: ignore[assignment]
        default=None, exclude_if=lambda v: v is None
    )
    interval_seconds: int = Field(  # type: ignore[assignment]
        default=None, ge=0, exclude_if=lambda v: v is None
    )
    tolerance: int = Field(  # type: ignore[assignment]
        default=None, ge=0, exclude_if=lambda v: v is None
    )
    timeout: int = Field(  # type: ignore[assignment]
        default=None, ge=0, exclude_if=lambda v: v is None
    )
    max_failed_times: int = Field(  # type: ignore[assignment]
        default=None, ge=0, exclude_if=lambda v: v is None
    )


class OrderedRule(ContractModel):
    type: Literal["domain", "domain_suffix", "domain_keyword", "process_name", "ip_cidr", "ip_cidr6", "geoip", "rule_set", "match"]
    value: Annotated[str, StringConstraints(max_length=1024)] = Field(  # type: ignore[assignment]
        default=None, exclude_if=lambda v: v is None
    )
    target: Annotated[str, StringConstraints(min_length=1, max_length=120)]
    no_resolve: bool = Field(  # type: ignore[assignment]
        default=None, exclude_if=lambda v: v is None
    )


class RuleSource(ContractModel):
    id: SafeId
    behavior: Literal["classical", "domain", "ipcidr"]
    mihomo_url: HttpsUrl = Field(  # type: ignore[assignment]
        default=None, exclude_if=lambda v: v is None
    )
    shadowrocket_url: HttpsUrl = Field(  # type: ignore[assignment]
        default=None, exclude_if=lambda v: v is None
    )
    singbox_url: HttpsUrl = Field(  # type: ignore[assignment]
        default=None, exclude_if=lambda v: v is None
    )
    update_seconds: int = Field(ge=0)
    source_ref: MessageText

class DnsIntent(ContractModel):
    default_resolvers: list[HttpsUrl]
    private_domains: list[Annotated[str, StringConstraints(max_length=256)]]
    proxy_resolution: Literal["client_supported_proxy", "client_default"]
    ipv6: bool


class PolicyDocument(ContractModel):
    version: Annotated[str, StringConstraints(min_length=1, max_length=80)]
    groups: list[PolicyGroup] = Field(max_length=128)
    ordered_rules: list[OrderedRule] = Field(max_length=30000)
    dns_intent: DnsIntent
    rule_sources: list[RuleSource] = Field(max_length=256)
    # Legacy flag retained for saved policies; generation reports its retirement.
    ad_block: bool = False


class CurrentPolicy(ContractModel):
    revision: Revision
    document: PolicyDocument
    updated_at: datetime


class SavePolicy(ContractModel):
    expected_revision: Revision
    document: PolicyDocument


class PolicyVersionSummary(ContractModel):
    revision: Revision
    is_current: bool
    document_version: MessageText
    created_at: datetime


class PolicyVersionList(ContractModel):
    items: list[PolicyVersionSummary]


class PolicyVersion(ContractModel):
    """Full document of one saved policy revision, for diffing a draft."""
    revision: Revision
    document: PolicyDocument
    created_at: datetime

class GenerationRequest(ContractModel):
    """A generation run is pinned to one saved configuration revision."""

    config_id: SafeId
    config_revision: Revision
    targets: list[SafeId] | None = Field(default=None, min_length=1, max_length=8)
    retry_of: SafeId | None = None

    @model_validator(mode="after")
    def _check_targets(self) -> "GenerationRequest":
        if self.targets is not None and len(set(self.targets)) != len(self.targets):
            raise ValueError("targets must be unique")
        return self


TaskState = Literal[
    "queued", "running", "succeeded", "partial", "failed", "cancelled", "interrupted"
]
TargetState = Literal[
    "queued", "running", "succeeded", "failed", "cancelled", "interrupted"
]
TaskStage = Literal["preparing", "rendering", "validating", "publishing"]
TargetId = Literal["mihomo", "node_links", "singbox"]
TargetStage = TaskStage

ScenarioVerdict = Literal["ok", "warning", "error"]
ScenarioOrigin = Literal["personal", "document", "fallback"]


class GenerationSnapshotRevisions(ContractModel):
    config_id: SafeId
    config_revision: Revision
    policy_revision: Revision
    source_book_revision: Revision
    personal_rules_revision: Revision
    capability_revision: Revision


class TargetRun(ContractModel):
    target: TargetId
    state: TargetState
    stage: TargetStage | None
    artifact_ids: list[SafeId]
    diagnostics: list[Diagnostic]


class GenerationScenarioResult(ContractModel):
    """One representative traffic scenario walked against the rendered rules."""
    scenario: SafeId
    label: MessageText
    input: MessageText
    verdict: ScenarioVerdict
    reason: MessageText
    matched_line: int | None = None
    matched_rule: MessageText | None = None
    matched_origin: ScenarioOrigin | None = None
    exit_target: MessageText | None = None
    group_type: MessageText | None = None
    group_members: list[MessageText] | None = None
    opaque_rule_sets: list[MessageText] | None = None


class GenerationRehearsalResult(ContractModel):
    """Pre-export rehearsal of representative scenarios (spec L62)."""
    scenarios: list[GenerationScenarioResult]
    error_count: int = Field(ge=0)
    warning_count: int = Field(ge=0)


class SubscriptionFetchReason(ContractModel):
    code: SafeId
    message: MessageText


class GenerationSourceFetch(ContractModel):
    source_id: SafeId
    source_name: Annotated[str, StringConstraints(min_length=1, max_length=80)]
    status: Literal["fresh", "fallback", "unavailable"]
    fetched_at: datetime | None
    attempted_at: datetime
    fallback_reason: SubscriptionFetchReason | None
    node_count: int = Field(ge=0)


class GenerationTask(ContractModel):
    id: SafeId
    state: TaskState
    stage: TaskStage | None
    cancel_requested: bool
    snapshot_revisions: GenerationSnapshotRevisions
    targets: list[TargetRun]
    source_fetches: list[GenerationSourceFetch]
    diagnostics: list[Diagnostic]
    rehearsal: GenerationRehearsalResult | None
    version_id: SafeId | None
    created_at: datetime
    updated_at: datetime


class TaskList(ContractModel):
    items: list[GenerationTask]
    next_cursor: str | None


class VersionArtifact(ContractModel):
    id: SafeId
    target: TargetId
    filename: Annotated[str, StringConstraints(max_length=160)]
    kind: Literal["mihomo_yaml", "singbox_json", "shadowrocket_conf", "nodes_text", "qr_png"]
    media_type: str
    size_bytes: int = Field(ge=0)
    sha256: Annotated[str, StringConstraints(pattern=r"^[a-f0-9]{64}$")]
    sensitive: bool


class VersionTarget(ContractModel):
    state: Literal["queued", "running", "succeeded", "failed", "cancelled", "interrupted"]
    artifact_ids: list[SafeId]
    diagnostics: list[Diagnostic]


class Version(ContractModel):
    id: SafeId
    task_id: SafeId
    config_id: SafeId
    config_name: Annotated[str, StringConstraints(min_length=1, max_length=80)]
    config_revision: Revision
    policy_revision: Revision
    policy_version: str
    source_book_revision: Revision
    personal_rules_revision: Revision
    capability_revision: Revision
    state: Literal["building", "complete"]
    targets: dict[str, VersionTarget]
    artifacts: list[VersionArtifact]
    created_at: datetime


class VersionList(ContractModel):
    items: list[Version]
    next_cursor: str | None

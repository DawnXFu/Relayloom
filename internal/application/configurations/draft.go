package configurations

import (
	"context"
	"errors"
	"reflect"
	"slices"

	"relayloom/internal/domain/resources"
)

// DraftPorts is the persistence the configuration-definition lifecycle
// consumes. It embeds the read ports so impact and diagnostics keep one adapter.
type DraftPorts interface {
	Ports
	// Configuration reports ErrNotFound when the configuration is absent.
	Configuration(ctx context.Context, id string) (resources.Configuration, error)
	RoutingPolicies(ctx context.Context) ([]resources.RoutingPolicy, error)
	Revision(ctx context.Context) (int64, error)
	SaveConfiguration(ctx context.Context, config resources.Configuration, previous *resources.Configuration) (resources.Configuration, error)
	// CommitConfigurationImport writes a configuration together with the
	// private policies a copy cloned with it, as one transaction.
	CommitConfigurationImport(ctx context.Context, commit ConfigurationImportCommit) (resources.Configuration, error)
	DeleteConfiguration(ctx context.Context, id string, expectedSeq int64) (string, error)
}

// FailureKind names the transport theme a refusal maps to. Codes and revisions
// travel in Failure so the transport keeps its existing RPC codes and message
// keys without the application layer hardcoding dictionary keys.
type FailureKind string

const (
	FailureConfigRead           FailureKind = "config-read"
	FailureConfigResourceRead   FailureKind = "config-resource-read"
	FailureResourceRead         FailureKind = "resource-read"
	FailureOutboundsRead        FailureKind = "outbounds-read"
	FailureImpactCompute        FailureKind = "impact-compute"
	FailureInternal             FailureKind = "internal"
	FailureTargetAllocate       FailureKind = "target-allocate"
	FailureTakeOver             FailureKind = "take-over"
	FailureWrite                FailureKind = "write"
	FailureDeleteWrite          FailureKind = "delete-write"
	FailureWorkspaceUnavailable FailureKind = "workspace-unavailable"
	FailureNotFound             FailureKind = "not-found"
	FailureInvalidTarget        FailureKind = "invalid-target"
	FailureConfirmationRequired FailureKind = "confirmation-required"
	FailureInvalidReference     FailureKind = "invalid-reference"
	FailureExpansionLimit       FailureKind = "expansion-limit"
	FailureRevisionConflict     FailureKind = "revision-conflict"
	FailureUpdating             FailureKind = "updating"
	FailureValidation           FailureKind = "validation"
)

// Failure is one refused configuration operation. Validation carries a refused
// draft; Field ties a reference failure to its input; Revision lets the
// transport render the existing stale-view conflict.
type Failure struct {
	Kind       FailureKind
	Code       string
	Field      string
	Revision   string
	Validation *resources.ValidationResult
}

func (f *Failure) Error() string { return "configurations: " + f.Code }

func failure(kind FailureKind, code string) *Failure { return &Failure{Kind: kind, Code: code} }

func conflictFailure(code, revision string) *Failure {
	return &Failure{Kind: FailureRevisionConflict, Code: code, Revision: revision}
}

func validationFailure(result resources.ValidationResult) *Failure {
	return &Failure{Kind: FailureValidation, Code: result.Code(), Validation: &result}
}

// DraftService owns create/update impact, delete preview and the definition
// write pipeline for one workspace. The caller holds the workspace lock for the
// whole call, so every read and the write see one snapshot.
type DraftService struct {
	ports      DraftPorts
	newID      func() (string, error)
	refreshing func(configID string) bool
}

// NewDraftService wires the lifecycle. refreshing reports a configuration whose
// upstream refresh is in flight; that host state is not migrated here.
func NewDraftService(ports DraftPorts, newID func() (string, error), refreshing func(string) bool) *DraftService {
	return &DraftService{ports: ports, newID: newID, refreshing: refreshing}
}

// Save resolves, validates and writes one configuration definition. A brand-new
// definition gets its identity and, without a scope, a member-edge snapshot;
// a stored definition must match expectedRevision.
func (s *DraftService) Save(ctx context.Context, definition resources.Configuration, expectedRevision string, confirmed bool) (resources.Configuration, *Failure) {
	config, old, failed := s.editable(ctx, definition, expectedRevision)
	if failed != nil {
		return resources.Configuration{}, failed
	}
	if failed := s.bindPolicies(ctx, config, old); failed != nil {
		return resources.Configuration{}, failed
	}
	if failed := s.normalizeTargets(config, old); failed != nil {
		return resources.Configuration{}, failed
	}
	if old != nil && confirmed {
		config.ConnectionPreferences = slices.DeleteFunc(config.ConnectionPreferences, func(preference resources.ConnectionPreference) bool {
			return slices.Contains(old.ConnectionPreferences, preference) && !slices.ContainsFunc(config.Targets, func(target resources.Target) bool {
				return target.ID == preference.TargetID
			})
		})
	}
	if failed := s.validate(ctx, *config, old, confirmed); failed != nil {
		return resources.Configuration{}, failed
	}
	saved, err := s.ports.SaveConfiguration(ctx, *config, old)
	if err != nil {
		return resources.Configuration{}, failure(FailureWrite, "CONFIG_SAVE_FAILED")
	}
	return saved, nil
}

// editable resolves the configuration a draft saves and the stored revision it
// replaces, minting the identity a new configuration needs.
func (s *DraftService) editable(ctx context.Context, definition resources.Configuration, expectedRevision string) (*resources.Configuration, *resources.Configuration, *Failure) {
	config := definition
	if config.ID == "" {
		id, err := s.newID()
		if err != nil {
			return nil, nil, failure(FailureInternal, "INTERNAL_ERROR")
		}
		config.ID = id
		if len(config.Scope) == 0 {
			config.Snapshot = &resources.ConfigurationSnapshot{}
			if code := s.syncMemberEdges(config.Snapshot, config.Groups); code != "" {
				return nil, nil, failure(FailureInternal, "INTERNAL_ERROR")
			}
		}
		return &config, nil, nil
	}
	loaded, err := s.ports.Configuration(ctx, config.ID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil, failure(FailureNotFound, "NOT_FOUND")
	}
	if err != nil {
		return nil, nil, failure(FailureConfigRead, "RESOURCE_READ_FAILED")
	}
	old := &loaded
	if old.Revision != expectedRevision {
		return nil, nil, conflictFailure("REVISION_CONFLICT", old.Revision)
	}
	if s.refreshing != nil && s.refreshing(old.ID) {
		return nil, nil, &Failure{Kind: FailureUpdating, Code: "CONFIGURATION_UPDATING", Revision: old.Revision}
	}
	if old.Snapshot != nil {
		switch code := applyOwnedDraft(&config, old, s); code {
		case "":
		case "INTERNAL_ERROR":
			return nil, nil, failure(FailureInternal, "INTERNAL_ERROR")
		default:
			return nil, nil, failure(FailureTakeOver, code)
		}
	}
	return &config, old, nil
}

func (s *DraftService) syncMemberEdges(snapshot *resources.ConfigurationSnapshot, groups []resources.Group) string {
	var allocErr error
	snapshot.SyncMemberEdges(groups, "", func() string {
		if allocErr != nil {
			return ""
		}
		id, err := s.newID()
		if err != nil {
			allocErr = err
			return ""
		}
		return id
	})
	if allocErr != nil {
		return "INTERNAL_ERROR"
	}
	return ""
}

func applyOwnedDraft(next, previous *resources.Configuration, service *DraftService) string {
	snapshot := *previous.Snapshot
	next.Snapshot = &snapshot
	for _, binding := range snapshot.Bindings {
		if !binding.Managed || binding.Kind != "group" {
			continue
		}
		before := slices.IndexFunc(previous.Groups, func(item resources.Group) bool { return item.ID == binding.LocalID })
		after := slices.IndexFunc(next.Groups, func(item resources.Group) bool { return item.ID == binding.LocalID })
		if before >= 0 && (after < 0 || !reflect.DeepEqual(previous.Groups[before], next.Groups[after])) {
			return "MANAGEMENT_CHANGE_REQUIRED"
		}
	}
	if code := service.syncMemberEdges(&snapshot, next.Groups); code != "" {
		return code
	}
	return ""
}

// bindPolicies verifies that a policy reference the draft introduces is stored.
func (s *DraftService) bindPolicies(ctx context.Context, config, old *resources.Configuration) *Failure {
	if config.RoutingPolicyRef != "" && (old == nil || old.RoutingPolicyRef != config.RoutingPolicyRef) {
		if _, err := s.ports.RoutingPolicy(ctx, config.RoutingPolicyRef); errors.Is(err, ErrNotFound) {
			return &Failure{Kind: FailureInvalidReference, Code: "INVALID_REFERENCE", Field: "routingPolicyRef"}
		} else if err != nil {
			return failure(FailureResourceRead, "RESOURCE_READ_FAILED")
		}
	}
	if config.DnsPolicyRef != "" && (old == nil || old.DnsPolicyRef != config.DnsPolicyRef) {
		if _, err := s.ports.DnsPolicy(ctx, config.DnsPolicyRef); errors.Is(err, ErrNotFound) {
			return &Failure{Kind: FailureInvalidReference, Code: "INVALID_REFERENCE", Field: "dnsPolicyRef"}
		} else if err != nil {
			return failure(FailureResourceRead, "RESOURCE_READ_FAILED")
		}
	}
	return nil
}

// normalizeTargets refuses a target the stored configuration never had and
// mints identities for the targets the draft adds, keeping the draft order.
func (s *DraftService) normalizeTargets(config, old *resources.Configuration) *Failure {
	if err := NormalizeTargetIDs(config.Targets, old, s.newID); err != nil {
		if errors.Is(err, ErrInvalidTargetIdentity) {
			return failure(FailureInvalidTarget, "INVALID_TARGET")
		}
		return failure(FailureTargetAllocate, "INTERNAL_ERROR")
	}
	return nil
}

// validate checks the draft against the catalog and asks for confirmation when
// the save would drop members or bindings.
func (s *DraftService) validate(ctx context.Context, config resources.Configuration, old *resources.Configuration, confirmed bool) *Failure {
	catalog, err := s.catalog(ctx, config)
	if err != nil {
		return failure(FailureResourceRead, "RESOURCE_READ_FAILED")
	}
	if old != nil && !confirmed {
		impact := s.impact(ctx, catalog, *old, config)
		if len(impact.RemovedTargets) != 0 || len(impact.MissingBindings) != 0 {
			return failure(FailureConfirmationRequired, "CONFIRMATION_REQUIRED")
		}
	}
	if result := resources.ValidateConfiguration(catalog, config, resources.ConfigurationOptions{Previous: old}); !result.OK() {
		return validationFailure(result)
	}
	return nil
}

func (s *DraftService) catalog(ctx context.Context, config resources.Configuration) (resources.WorkspaceCatalog, error) {
	if config.Snapshot != nil {
		return config.Snapshot.Catalog(), nil
	}
	return s.ports.WorkspaceCatalog(ctx)
}

// impact reuses ComputeImpact with the stored policy definitions.
func (s *DraftService) impact(ctx context.Context, catalog resources.WorkspaceCatalog, old, next resources.Configuration) Impact {
	var rp *resources.RoutingPolicy
	if old.RoutingPolicyRef != "" {
		if got, err := s.ports.RoutingPolicy(ctx, old.RoutingPolicyRef); err == nil {
			rp = &got
		}
	}
	var dp *resources.DnsPolicy
	if old.DnsPolicyRef != "" {
		if got, err := s.ports.DnsPolicy(ctx, old.DnsPolicyRef); err == nil {
			dp = &got
		}
	}
	return ComputeImpact(catalog, old, next, rp, dp)
}

// stored loads the configuration a preview describes and enforces its
// revision. Preview failures keep the plain stale-view shape the transport has
// always returned from these calls.
func (s *DraftService) stored(ctx context.Context, id, expectedRevision string) (resources.Configuration, *Failure) {
	old, err := s.ports.Configuration(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return resources.Configuration{}, failure(FailureNotFound, "NOT_FOUND")
	}
	if err != nil {
		return resources.Configuration{}, failure(FailureConfigRead, "RESOURCE_READ_FAILED")
	}
	if old.Revision != expectedRevision {
		return resources.Configuration{}, conflictFailure("REVISION_CONFLICT", old.Revision)
	}
	return old, nil
}

// PreviewImpact reports what saving the draft would remove or leave unbound.
func (s *DraftService) PreviewImpact(ctx context.Context, definition resources.Configuration, expectedRevision string) (Impact, *Failure) {
	old, failed := s.stored(ctx, definition.ID, expectedRevision)
	if failed != nil {
		return Impact{}, failed
	}
	catalog, err := s.catalog(ctx, old)
	if err != nil {
		return Impact{}, failure(FailureImpactCompute, "RESOURCE_READ_FAILED")
	}
	return s.impact(ctx, catalog, old, definition), nil
}

// DeletionImpact is what deleting one configuration affects: configurations
// that took their upstream subscription from it, and the targets that go away.
type DeletionImpact struct {
	Definition     resources.Configuration
	Dependents     []string
	RemovedTargets []string
}

// PreviewDelete lists the cross-configuration dependents and targets a delete
// would remove.
func (s *DraftService) PreviewDelete(ctx context.Context, id, expectedRevision string) (DeletionImpact, *Failure) {
	old, failed := s.stored(ctx, id, expectedRevision)
	if failed != nil {
		return DeletionImpact{}, failed
	}
	impact := DeletionImpact{Definition: old, Dependents: []string{}, RemovedTargets: []string{}}
	policies, err := s.ports.RoutingPolicies(ctx)
	if err != nil {
		return DeletionImpact{}, failure(FailureConfigRead, "RESOURCE_READ_FAILED")
	}
	for _, policy := range policies {
		if policy.ConfigID != old.ID && policy.ExplicitUpstream && policy.Origin != nil && policy.Origin.SourceConfigID == old.ID {
			impact.Dependents = append(impact.Dependents, policy.ConfigID)
		}
	}
	for _, target := range old.Targets {
		impact.RemovedTargets = append(impact.RemovedTargets, target.ID)
	}
	return impact, nil
}

// Delete removes one configuration at the current workspace revision. The
// repository also retires the configuration's target artifacts and truncates
// upstream subscription rules; that transaction is unchanged.
func (s *DraftService) Delete(ctx context.Context, id string) (string, *Failure) {
	revision, err := s.ports.Revision(ctx)
	if err != nil {
		return "", failure(FailureWorkspaceUnavailable, "WORKSPACE_UNAVAILABLE")
	}
	sequence, err := s.ports.DeleteConfiguration(ctx, id, revision)
	if err != nil {
		return "", failure(FailureDeleteWrite, "CONFIG_SAVE_FAILED")
	}
	return sequence, nil
}

// EffectiveScope expands a stored configuration's scope against its snapshot
// catalog or the workspace catalog.
func (s *DraftService) EffectiveScope(ctx context.Context, id string) (resources.Scope, *Failure) {
	config, err := s.ports.Configuration(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return resources.Scope{}, failure(FailureNotFound, "NOT_FOUND")
	}
	if err != nil {
		return resources.Scope{}, failure(FailureConfigRead, "RESOURCE_READ_FAILED")
	}
	catalog, err := s.catalog(ctx, config)
	if err != nil {
		return resources.Scope{}, failure(FailureResourceRead, "RESOURCE_READ_FAILED")
	}
	scope := resources.ExpandScope(catalog, config)
	if scope.Limited {
		return resources.Scope{}, failure(FailureExpansionLimit, resources.ExpansionLimit)
	}
	return scope, nil
}

// BindingCandidates lists every outbound a scope can bind: the built-in
// targets, its nodes and its non-empty groups.
func BindingCandidates(scope resources.Scope) []resources.Ref {
	items := []resources.Ref{{Kind: "builtin", ID: "DIRECT"}, {Kind: "builtin", ID: "REJECT"}}
	for _, id := range scope.Nodes {
		items = append(items, resources.Ref{Kind: "node", ID: id})
	}
	for _, id := range scope.Groups {
		if !slices.Contains(scope.Empty, resources.Ref{Kind: "group", ID: id}) {
			items = append(items, resources.Ref{Kind: "group", ID: id})
		}
	}
	return items
}

// PreviewBindings validates an unsaved scope and optional embedded groups and
// returns the outbounds that draft could bind.
func (s *DraftService) PreviewBindings(ctx context.Context, id string, scope []resources.Ref, groups []resources.Group) ([]resources.Ref, *Failure) {
	config, err := s.ports.Configuration(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, failure(FailureNotFound, "NOT_FOUND")
	}
	if err != nil {
		return nil, failure(FailureConfigRead, "RESOURCE_READ_FAILED")
	}
	catalog, err := s.catalog(ctx, config)
	if err != nil {
		return nil, failure(FailureOutboundsRead, "RESOURCE_READ_FAILED")
	}
	if result := resources.ValidateScope(catalog, scope, resources.ScopeOptions{Previous: config.Scope}); !result.OK() {
		return nil, validationFailure(result)
	}
	config.Scope = scope
	if groups != nil {
		if result := resources.ValidateEmbeddedGroups(catalog, groups, resources.GroupOptions{Previous: config.Groups}); !result.OK() {
			return nil, validationFailure(result)
		}
		config.Groups = groups
	}
	expanded := resources.ExpandScope(catalog, config)
	if expanded.Limited {
		return nil, failure(FailureExpansionLimit, resources.ExpansionLimit)
	}
	return BindingCandidates(expanded), nil
}

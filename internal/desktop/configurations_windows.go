package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/application/configurations"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/delivery"
	"relayloom/internal/infrastructure/sqlite"
	"relayloom/locales"
)

type ConfigDraft struct {
	Definition       resources.Configuration `json:"definition"`
	ExpectedRevision string                  `json:"expectedRevision,omitempty"`
}

type ConfigImpact struct {
	Token           string   `json:"token"`
	RemovedTargets  []string `json:"removedTargets"`
	MissingBindings []string `json:"missingBindings"`
	Dependents      []string `json:"dependents,omitempty"`
}

type pendingConfig struct {
	draft   ConfigDraft
	token   string
	seq     int64
	expires time.Time
	delete  bool
}

type ConfigService struct {
	importFiles       *FileHandles
	refreshingConfigs map[string]*configurationRefresh
	// subscriptions owns the loopback delivery endpoint; subscriptionMu guards
	// the credentials it serves independently of the workspace mutex.
	subscriptions  *delivery.Server
	subscriptionMu sync.RWMutex
	// subscriptionActive and subscriptionPort are guarded by workspace.mu: they
	// are workspace state, read by the diagnostic collector under that lock.
	subscriptionPort   int
	subscriptionIssue  string
	subscriptionActive bool
	// shuttingDown latches the service closed. It is deliberately independent of
	// workspace.mu: shutdown can run while another goroutine holds that lock, and
	// a skipped latch would let a settings change reopen the listener after the
	// process had already released the port.
	shuttingDown      atomic.Bool
	workspace         *WorkspaceService
	pending           *pendingConfig
	stopGeneration    context.CancelFunc
	generationStopped chan struct{}
}

func NewConfigService(workspace *WorkspaceService) *ConfigService {
	return workspace.config()
}

func newConfigService(workspace *WorkspaceService) *ConfigService {
	s := &ConfigService{workspace: workspace, importFiles: &workspace.files, refreshingConfigs: make(map[string]*configurationRefresh)}
	s.subscriptions = delivery.NewServer(s.subscriptionContent)
	workspace.background.delivery = s.rebindDelivery
	workspace.background.refresh = s.cancelRefreshes
	return s
}

// cancelRefreshes stops every in-flight configuration refresh.
func (s *ConfigService) cancelRefreshes() {
	for _, work := range s.refreshingConfigs {
		work.cancel()
	}
	clear(s.refreshingConfigs)
}

// rebindDelivery follows a settings change onto a new subscription port.
//
// It runs from WorkspaceService.UpdateSettings and RestoreConfirm, both of
// which call it WITHOUT workspace.mu held, so it takes the lock itself before
// touching the workspace-owned subscription state. bindSubscriptions requires
// that lock, and taking it here keeps the contract uniform: every path that
// binds or closes the listener owns workspace.mu for the duration.
func (s *ConfigService) rebindDelivery(port int, seq string) {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	if !s.subscriptionActive {
		return
	}
	s.bindSubscriptions(port, seq)
}

func (s *ConfigService) List(ctx context.Context) Result[[]resources.Configuration] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	items, err := s.workspace.workspace.Configurations(ctx)
	if err != nil {
		return problemKey[[]resources.Configuration]("CONFIG_READ_FAILED", "err.configurations.configReadFailed", nil)
	}
	if items == nil {
		items = []resources.Configuration{}
	}
	return success(items)
}

func (s *ConfigService) getConfiguration(ctx context.Context, request GroupRequest) Result[resources.Configuration] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	config, err := s.configuration(ctx, request.ID)
	if err != nil {
		return problemKey[resources.Configuration]("RESOURCE_READ_FAILED", "err.configurations.configReadFailed", nil)
	}
	if config == nil {
		return problemKey[resources.Configuration]("NOT_FOUND", "err.configurations.notFound", nil)
	}
	return success(*config)
}

func (s *ConfigService) configuration(ctx context.Context, id string) (*resources.Configuration, error) {
	config, err := s.workspace.workspace.ConfigurationByID(ctx, id)
	if notFoundError(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &config, nil
}

func (s *ConfigService) GetEffectiveScope(ctx context.Context, request GroupRequest) Result[resources.Scope] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	config, err := s.configuration(ctx, request.ID)
	if err != nil {
		return problemKey[resources.Scope]("RESOURCE_READ_FAILED", "err.configurations.configReadFailed", nil)
	}
	if config == nil {
		return problemKey[resources.Scope]("NOT_FOUND", "err.configurations.notFound", nil)
	}
	catalog, err := s.configurationCatalog(ctx, *config)
	if err != nil {
		return problemKey[resources.Scope]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed", nil)
	}
	scope := resources.ExpandScope(catalog, *config)
	if scope.Limited {
		return problemKey[resources.Scope](resources.ExpansionLimit, "err.configurations.expansionLimit", nil)
	}
	return success(scope)
}

func (s *ConfigService) ListBindingCandidates(ctx context.Context, request GroupRequest) Result[[]resources.Ref] {
	scope := s.GetEffectiveScope(ctx, request)
	if !scope.OK {
		return problemKey[[]resources.Ref](scope.Error.Code, "err.configurations.outboundsReadFailed", nil)
	}
	return success(bindingCandidates(*scope.Data))
}

type ScopePreviewRequest struct {
	ConfigID string            `json:"configId"`
	Scope    []resources.Ref   `json:"scope"`
	Groups   []resources.Group `json:"groups,omitempty"`
}

func (s *ConfigService) PreviewBindingCandidates(ctx context.Context, request ScopePreviewRequest) Result[[]resources.Ref] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	config, err := s.configuration(ctx, request.ConfigID)
	if err != nil {
		return problemKey[[]resources.Ref]("RESOURCE_READ_FAILED", "err.configurations.configReadFailed", nil)
	}
	if config == nil {
		return problemKey[[]resources.Ref]("NOT_FOUND", "err.configurations.notFound", nil)
	}
	catalog, err := s.configurationCatalog(ctx, *config)
	if err != nil {
		return problemKey[[]resources.Ref]("RESOURCE_READ_FAILED", "err.configurations.outboundsReadFailed", nil)
	}
	if result := resources.ValidateScope(catalog, request.Scope, resources.ScopeOptions{Previous: config.Scope}); !result.OK() {
		return validationProblem[[]resources.Ref](result)
	}
	config.Scope = request.Scope
	if request.Groups != nil {
		if result := resources.ValidateEmbeddedGroups(catalog, request.Groups, resources.GroupOptions{Previous: config.Groups}); !result.OK() {
			return validationProblem[[]resources.Ref](result)
		}
		config.Groups = request.Groups
	}
	scope := resources.ExpandScope(catalog, *config)
	if scope.Limited {
		return problemKey[[]resources.Ref](resources.ExpansionLimit, "err.configurations.expansionLimit", nil)
	}
	return success(bindingCandidates(scope))
}

func bindingCandidates(scope resources.Scope) []resources.Ref {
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

func (s *ConfigService) Create(ctx context.Context, draft ConfigDraft) Result[resources.Configuration] {
	if draft.Definition.ID != "" || draft.ExpectedRevision != "" {
		return problemKey[resources.Configuration]("INVALID_INPUT", "err.configurations.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.save(ctx, draft, false)
}

func (s *ConfigService) Copy(ctx context.Context, request GroupEdit) Result[resources.Configuration] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	old, err := s.configuration(ctx, request.ID)
	if err != nil {
		return problemKey[resources.Configuration]("RESOURCE_READ_FAILED", "err.configurations.configReadFailed", nil)
	}
	if old == nil {
		return problemKey[resources.Configuration]("NOT_FOUND", "err.configurations.notFound", nil)
	}
	if old.Revision != request.ExpectedRevision {
		return problemKey[resources.Configuration]("REVISION_CONFLICT", "err.configurations.revisionConflict", nil)
	}
	if old.Snapshot != nil {
		return s.copyOwnedConfiguration(ctx, *old, request.Name)
	}
	catalog, err := s.workspace.workspace.WorkspaceCatalog(ctx)
	if err != nil {
		return problemKey[resources.Configuration]("RESOURCE_READ_FAILED", "err.configurations.configResourceReadFailed", nil)
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return problemKey[resources.Configuration]("INTERNAL_ERROR", "err.configurations.internalError", nil)
	}
	copied := *old
	copied.ID, copied.Name = id.String(), request.Name
	copied.Scope = slices.Clone(old.Scope)
	copied.Groups = slices.Clone(old.Groups)
	for i := range copied.Groups {
		copied.Groups[i].Members = slices.Clone(copied.Groups[i].Members)
		if copied.Groups[i].Selected != nil {
			sel := *copied.Groups[i].Selected
			copied.Groups[i].Selected = &sel
		}
	}
	copied.Targets = slices.Clone(old.Targets)
	copied.ConnectionPreferences = slices.Clone(old.ConnectionPreferences)
	// This path shares workspace groups and nodes, so refs keep their identity;
	// the copied configuration only needs its own binding slice.
	copied.RuleSetDownloads = slices.Clone(old.RuleSetDownloads)

	var clonedRP *resources.RoutingPolicy
	if old.RoutingPolicyRef != "" {
		if rp, err := s.workspace.workspace.RoutingPolicy(ctx, old.RoutingPolicyRef); err == nil {
			cp := rp
			cp.ID = uuid.NewString()
			cp.ConfigID = copied.ID
			cp.Revision = ""
			cp.UpdatedAt = timestamp()
			cp.LocalRules = cloneRoutingRules(rp.LocalRules)
			cp.SubscriptionRules = cloneRoutingRules(rp.SubscriptionRules)
			if rp.Origin != nil {
				o := *rp.Origin
				cp.Origin = &o
			}
			copied.RoutingPolicyRef = cp.ID
			clonedRP = &cp
		}
	}
	var clonedDP *resources.DnsPolicy
	if old.DnsPolicyRef != "" {
		if dp, err := s.workspace.workspace.DnsPolicy(ctx, old.DnsPolicyRef); err == nil {
			cp := dp
			cp.ID = uuid.NewString()
			cp.ConfigID = copied.ID
			cp.Revision = ""
			cp.UpdatedAt = timestamp()
			cp.LocalDNS = cloneDNSDefinition(dp.LocalDNS)
			cp.SubscriptionDNS = cloneDNSDefinition(dp.SubscriptionDNS)
			if dp.Origin != nil {
				o := *dp.Origin
				cp.Origin = &o
			}
			copied.DnsPolicyRef = cp.ID
			clonedDP = &cp
		}
	}

	targetIDs := make(map[string]string, len(copied.Targets))
	for i := range copied.Targets {
		tid, err := uuid.NewRandom()
		if err != nil {
			return problemKey[resources.Configuration]("INTERNAL_ERROR", "err.configurations.targetIDAllocateFailed", nil)
		}
		targetIDs[copied.Targets[i].ID] = tid.String()
		copied.Targets[i].ID = tid.String()
	}
	for i := range copied.ConnectionPreferences {
		copied.ConnectionPreferences[i].TargetID = targetIDs[copied.ConnectionPreferences[i].TargetID]
	}
	if result := resources.ValidateConfiguration(catalog, copied, resources.ConfigurationOptions{Previous: &copied}); !result.OK() {
		return validationProblem[resources.Configuration](result)
	}
	if clonedRP == nil && clonedDP == nil {
		return s.persist(ctx, copied, nil)
	}
	committed, err := s.workspace.workspace.CommitConfigurationImport(ctx, sqlite.ConfigurationImportCommit{
		Configuration: copied,
		RoutingPolicy: clonedRP,
		DnsPolicy:     clonedDP,
	})
	if err != nil {
		return problemKey[resources.Configuration]("CONFIG_SAVE_FAILED", "err.configurations.configWriteFailed", nil)
	}
	emitResourceDefinition("configuration", committed.Configuration.ID, committed.Configuration.Revision)
	return success(committed.Configuration)
}

func (s *ConfigService) Update(ctx context.Context, draft ConfigDraft) Result[resources.Configuration] {
	if !validUUID(draft.Definition.ID) {
		return problemKey[resources.Configuration]("INVALID_INPUT", "err.configurations.configIDInvalid", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.save(ctx, draft, false)
}

func (s *ConfigService) PreviewImpact(ctx context.Context, draft ConfigDraft) Result[ConfigImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	old, err := s.configuration(ctx, draft.Definition.ID)
	if err != nil {
		return problemKey[ConfigImpact]("RESOURCE_READ_FAILED", "err.configurations.configReadFailed", nil)
	}
	if old == nil {
		return problemKey[ConfigImpact]("NOT_FOUND", "err.configurations.notFound", nil)
	}
	if old.Revision != draft.ExpectedRevision {
		return problemKey[ConfigImpact]("REVISION_CONFLICT", "err.configurations.revisionConflict", nil)
	}
	catalog, err := s.configurationCatalog(ctx, *old)
	if err != nil {
		return problemKey[ConfigImpact]("RESOURCE_READ_FAILED", "err.configurations.impactComputeFailed", nil)
	}
	impact := s.configImpact(ctx, catalog, *old, draft.Definition)
	return s.prepare(ctx, draft, impact, false)
}

func (s *ConfigService) PreviewDelete(ctx context.Context, request RuleImpactRequest) Result[ConfigImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	old, err := s.configuration(ctx, request.ID)
	if err != nil {
		return problemKey[ConfigImpact]("RESOURCE_READ_FAILED", "err.configurations.configReadFailed", nil)
	}
	if old == nil {
		return problemKey[ConfigImpact]("NOT_FOUND", "err.configurations.notFound", nil)
	}
	if old.Revision != request.ExpectedRevision {
		return problemKey[ConfigImpact]("REVISION_CONFLICT", "err.configurations.revisionConflict", nil)
	}
	impact := ConfigImpact{Dependents: []string{}, RemovedTargets: []string{}, MissingBindings: []string{}}
	policies, err := s.workspace.workspace.RoutingPolicies(ctx)
	if err != nil {
		return problemKey[ConfigImpact]("RESOURCE_READ_FAILED", "err.configurations.configReadFailed", nil)
	}
	for _, policy := range policies {
		if policy.ConfigID != old.ID && policy.ExplicitUpstream && policy.Origin != nil && policy.Origin.SourceConfigID == old.ID {
			impact.Dependents = append(impact.Dependents, policy.ConfigID)
		}
	}
	for _, target := range old.Targets {
		impact.RemovedTargets = append(impact.RemovedTargets, target.ID)
	}
	return s.prepare(ctx, ConfigDraft{Definition: *old, ExpectedRevision: old.Revision}, impact, true)
}

func (s *ConfigService) prepare(ctx context.Context, draft ConfigDraft, impact ConfigImpact, remove bool) Result[ConfigImpact] {
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[ConfigImpact]("WORKSPACE_UNAVAILABLE", "err.configurations.workspaceUnavailable", nil)
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return problemKey[ConfigImpact]("INTERNAL_ERROR", "err.configurations.confirmationCredentialFailed", nil)
	}
	impact.Token = id.String()
	s.pending = &pendingConfig{draft: draft, token: impact.Token, seq: settings.Revision, expires: time.Now().Add(5 * time.Minute), delete: remove}
	return success(impact)
}

func (s *ConfigService) ConfirmImpact(ctx context.Context, request GroupConfirmation) Result[resources.Configuration] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending, updating := s.confirm(ctx, request.Token, false)
	if pending == nil {
		return problemKey[resources.Configuration]("STALE_CONFIRMATION", "err.configurations.staleConfirmation", nil)
	}
	if updating {
		revision := pending.draft.ExpectedRevision
		if current, err := s.configuration(ctx, pending.draft.Definition.ID); err == nil && current != nil {
			revision = current.Revision
		}
		return configurationConflict[resources.Configuration]("CONFIGURATION_UPDATING", revision)
	}
	return s.save(ctx, pending.draft, true)
}

func (s *ConfigService) Delete(ctx context.Context, request GroupConfirmation) Result[string] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending, updating := s.confirm(ctx, request.Token, true)
	if pending == nil {
		return problemKey[string]("STALE_CONFIRMATION", "err.configurations.staleConfirmation", nil)
	}
	id := pending.draft.Definition.ID
	if updating {
		revision := pending.draft.ExpectedRevision
		if current, err := s.configuration(ctx, id); err == nil && current != nil {
			revision = current.Revision
		}
		return configurationConflict[string]("CONFIGURATION_UPDATING", revision)
	}
	return s.deleteConfiguration(ctx, id)
}

func (s *ConfigService) confirm(ctx context.Context, token string, remove bool) (*pendingConfig, bool) {
	pending := s.pending
	if pending == nil || pending.delete != remove || pending.token != token {
		return nil, false
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil || settings.Revision != pending.seq || !time.Now().Before(pending.expires) {
		s.pending = nil
		return nil, false
	}
	if id := pending.draft.Definition.ID; id != "" && s.refreshingConfigs[id] != nil {
		return pending, true
	}
	s.pending = nil
	return pending, false
}

func (s *ConfigService) save(ctx context.Context, draft ConfigDraft, confirmed bool) Result[resources.Configuration] {
	config, old, problem := s.editableDraft(ctx, draft)
	if problem != nil {
		return Result[resources.Configuration]{Error: problem}
	}
	if problem := s.bindDraftPolicies(ctx, config, old); problem != nil {
		return Result[resources.Configuration]{Error: problem}
	}
	if problem := normalizeDraftTargets(config, old); problem != nil {
		return Result[resources.Configuration]{Error: problem}
	}
	if old != nil && confirmed {
		config.ConnectionPreferences = slices.DeleteFunc(config.ConnectionPreferences, func(preference resources.ConnectionPreference) bool {
			return slices.Contains(old.ConnectionPreferences, preference) && !slices.ContainsFunc(config.Targets, func(target resources.Target) bool {
				return target.ID == preference.TargetID
			})
		})
	}
	if problem := s.validateDraft(ctx, *config, old, confirmed); problem != nil {
		return Result[resources.Configuration]{Error: problem}
	}
	return s.persist(ctx, *config, old)
}

// editableDraft resolves the configuration a draft saves and the stored
// revision it replaces, minting the identity a new configuration needs.
func (s *ConfigService) editableDraft(ctx context.Context, draft ConfigDraft) (*resources.Configuration, *resources.Configuration, *Problem) {
	config := draft.Definition
	if config.ID == "" {
		id, err := uuid.NewRandom()
		if err != nil {
			return nil, nil, problemKey[resources.Configuration]("INTERNAL_ERROR", "err.configurations.internalError", nil).Error
		}
		config.ID = id.String()
		if len(config.Scope) == 0 {
			config.Snapshot = &resources.ConfigurationSnapshot{}
			config.Snapshot.SyncMemberEdges(config.Groups, "", uuid.NewString)
		}
		return &config, nil, nil
	}
	old, err := s.configuration(ctx, config.ID)
	if err != nil {
		return nil, nil, problemKey[resources.Configuration]("RESOURCE_READ_FAILED", "err.configurations.configReadFailed", nil).Error
	}
	if old == nil {
		return nil, nil, problemKey[resources.Configuration]("NOT_FOUND", "err.configurations.notFound", nil).Error
	}
	if old.Revision != draft.ExpectedRevision {
		return nil, nil, problemKey[resources.Configuration]("REVISION_CONFLICT", "err.configurations.revisionConflict", nil).Error
	}
	if s.refreshingConfigs[old.ID] != nil {
		return nil, nil, configurationConflict[resources.Configuration]("CONFIGURATION_UPDATING", old.Revision).Error
	}
	if old.Snapshot != nil {
		if code := applyOwnedDraft(&config, old); code != "" {
			return nil, nil, invalidConfigurationChange(code).Error
		}
	}
	return &config, old, nil
}

// bindDraftPolicies verifies that a policy reference the draft introduces is
// still stored.
func (s *ConfigService) bindDraftPolicies(ctx context.Context, config, old *resources.Configuration) *Problem {
	if config.RoutingPolicyRef != "" && (old == nil || old.RoutingPolicyRef != config.RoutingPolicyRef) {
		if _, err := s.workspace.workspace.RoutingPolicy(ctx, config.RoutingPolicyRef); notFoundError(err) {
			return validationFieldProblem[resources.Configuration]("INVALID_REFERENCE", "routingPolicyRef").Error
		} else if err != nil {
			return problemKey[resources.Configuration]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed", nil).Error
		}
	}
	if config.DnsPolicyRef != "" && (old == nil || old.DnsPolicyRef != config.DnsPolicyRef) {
		if _, err := s.workspace.workspace.DnsPolicy(ctx, config.DnsPolicyRef); notFoundError(err) {
			return validationFieldProblem[resources.Configuration]("INVALID_REFERENCE", "dnsPolicyRef").Error
		} else if err != nil {
			return problemKey[resources.Configuration]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed", nil).Error
		}
	}
	return nil
}

// normalizeDraftTargets refuses a target the stored configuration never had and
// mints identities for the targets the draft adds.
func normalizeDraftTargets(config, old *resources.Configuration) *Problem {
	for index := range config.Targets {
		target := &config.Targets[index]
		if target.ID != "" {
			if old == nil || !slices.Contains(old.Targets, *target) {
				return problemKey[resources.Configuration]("INVALID_TARGET", "err.configurations.invalidTarget", nil).Error
			}
			continue
		}
		id, err := uuid.NewRandom()
		if err != nil {
			return problemKey[resources.Configuration]("INTERNAL_ERROR", "err.configurations.targetIDAllocateFailed", nil).Error
		}
		target.ID = id.String()
	}
	return nil
}

// validateDraft checks the configuration against the workspace catalog and asks
// for confirmation when the save would drop members or bindings.
func (s *ConfigService) validateDraft(ctx context.Context, config resources.Configuration, old *resources.Configuration, confirmed bool) *Problem {
	catalog, err := s.configurationCatalog(ctx, config)
	if err != nil {
		return problemKey[resources.Configuration]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed", nil).Error
	}
	if old != nil && !confirmed {
		impact := s.configImpact(ctx, catalog, *old, config)
		if len(impact.RemovedTargets) != 0 || len(impact.MissingBindings) != 0 {
			return problemKey[resources.Configuration]("CONFIRMATION_REQUIRED", "err.configurations.confirmationRequired", nil).Error
		}
	}
	if result := resources.ValidateConfiguration(catalog, config, resources.ConfigurationOptions{Previous: old}); !result.OK() {
		return validationProblem[resources.Configuration](result).Error
	}
	return nil
}

func (s *ConfigService) persist(ctx context.Context, config resources.Configuration, old *resources.Configuration) Result[resources.Configuration] {
	saved, err := s.workspace.workspace.SaveConfiguration(ctx, config, old)
	if err != nil {
		return problemKey[resources.Configuration]("CONFIG_SAVE_FAILED", "err.configurations.configWriteFailed", nil)
	}
	emitResourceDefinition("configuration", saved.ID, saved.Revision)
	return success(saved)
}

func (s *ConfigService) configurationCatalog(ctx context.Context, config resources.Configuration) (resources.WorkspaceCatalog, error) {
	if config.Snapshot != nil {
		return config.Snapshot.Catalog(), nil
	}
	return s.workspace.workspace.WorkspaceCatalog(ctx)
}

func (s *ConfigService) configImpact(ctx context.Context, catalog resources.WorkspaceCatalog, old, next resources.Configuration) ConfigImpact {
	var rp *resources.RoutingPolicy
	if old.RoutingPolicyRef != "" {
		if got, err := s.workspace.workspace.RoutingPolicy(ctx, old.RoutingPolicyRef); err == nil {
			rp = &got
		}
	}
	var dp *resources.DnsPolicy
	if old.DnsPolicyRef != "" {
		if got, err := s.workspace.workspace.DnsPolicy(ctx, old.DnsPolicyRef); err == nil {
			dp = &got
		}
	}
	impact := configurations.ComputeImpact(catalog, old, next, rp, dp)
	return ConfigImpact{RemovedTargets: impact.RemovedTargets, MissingBindings: impact.MissingBindings}
}

func (s *ConfigService) ListDiagnostics(ctx context.Context, query DiagnosticQuery) Result[[]Diagnostic] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	rows, err := s.readDiagnostics(ctx, query)
	if err != nil {
		return problemKey[[]Diagnostic]("DIAGNOSTICS_READ_FAILED", "err.diagnostics.diagnosticsReadFailed", nil)
	}
	return success(rows)
}

func (s *ConfigService) readDiagnostics(ctx context.Context, filter DiagnosticQuery) ([]Diagnostic, error) {
	w := s.workspace.workspace
	rows := []Diagnostic{}
	seen := make(map[string]bool)
	add := func(code, severity, subject, target, field, at string) {
		if code == "" || filter.SubjectID != "" && filter.SubjectID != subject ||
			filter.TargetID != "" && filter.TargetID != target || filter.Severity != "" && filter.Severity != severity || len(rows) >= 2000 {
			return
		}
		bytes := sha256.Sum256([]byte(strings.Join([]string{code, subject, target, field}, "\x00")))
		id := hex.EncodeToString(bytes[:])
		if seen[id] {
			return
		}
		seen[id] = true
		reason, impact, action := diagnosticMessage(code)
		rows = append(rows, Diagnostic{ID: id, Code: code, Severity: severity, Subject: subject, TargetID: target, FieldPath: field, Reason: reason, Impact: impact, Action: action, Time: at})
	}
	if s.subscriptionActive {
		if status := s.deliveryStatus(); status.Diagnostic != nil {
			add(status.Diagnostic.Code, "error", "workspace", "", "subscriptionPort", "")
		}
	}
	issues, err := configurations.CollectDiagnostics(ctx, configurationPort{workspace: w})
	if err != nil {
		return nil, err
	}
	for _, issue := range issues {
		add(issue.Code, issue.Severity, issue.Subject, issue.TargetID, issue.Field, issue.Time)
	}
	entries, err := w.SourceEntries(ctx, "", false)
	if err != nil {
		return nil, err
	}
	reader := s.workspace.sources()
	for _, entry := range entries {
		input, err := reader.savedEntry(ctx, entry.ID)
		if err != nil {
			return nil, err
		}
		add(input.Refresh.Code, "warning", entry.SourceID, "", "entries/"+entry.ID, input.Refresh.LastAttempt)
		for _, record := range input.Input.Records {
			if record.Code != "" && string(record.State) != "non_node" {
				add(record.Code, "warning", entry.SourceID, "", "entries/"+entry.ID, "")
			}
		}
	}
	tasks, err := w.ListDetectionTasks(ctx, "", 256)
	if err != nil {
		return nil, err
	}
	latestTask := make(map[string]bool)
	for _, task := range tasks {
		if task.State == "queued" || task.State == "running" || latestTask[task.SubjectID] {
			continue
		}
		latestTask[task.SubjectID] = true
		if task.State != "failed" && task.State != "interrupted" {
			continue
		}
		add(task.Reason, "warning", task.SubjectID, "", "tasks/"+task.ID, task.FinishedAt)
		for _, code := range task.Diagnostics {
			add(code, "warning", task.SubjectID, "", "tasks/"+task.ID, task.FinishedAt)
		}
	}
	return rows, nil
}

func diagnosticMessage(code string) (string, string, string) {
	locale := locales.Active()
	read := func(field string) string {
		text, _ := locales.Lookup(locale, "diag."+code+"."+field)
		if text == "" {
			text, _ = locales.Lookup(locale, "diag.UNKNOWN."+field)
		}
		return text
	}
	return read("reason"), read("impact"), read("action")
}

func emitResourceDefinition(kind, id, seq string) {
	if app := application.Get(); app != nil {
		app.Event.Emit("definition.changed", ChangeEvent{Type: "definition.changed", Seq: seq, SubjectKind: kind, SubjectID: id, Revision: seq})
	}
}

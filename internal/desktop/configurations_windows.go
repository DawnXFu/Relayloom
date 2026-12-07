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
	"relayloom/internal/application/delivery"
	"relayloom/internal/application/generation"
	"relayloom/internal/application/generationruntime"
	"relayloom/internal/domain/resources"
	deliveryserver "relayloom/internal/infrastructure/delivery"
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
	subscriptions  *deliveryserver.Server
	subscriptionMu sync.RWMutex
	// artifactDelivery owns artifact selection, digest verification and the
	// subscription credential lifecycle. It reads the same published state the
	// generation runtime writes.
	artifactDelivery *delivery.Service
	// subscriptionActive and subscriptionPort are guarded by workspace.mu: they
	// are workspace state, read by the diagnostic collector under that lock.
	subscriptionPort   int
	subscriptionIssue  string
	subscriptionActive bool
	// shuttingDown latches the service closed. It is deliberately independent of
	// workspace.mu: shutdown can run while another goroutine holds that lock, and
	// a skipped latch would let a settings change reopen the listener after the
	// process had already released the port.
	shuttingDown atomic.Bool
	workspace    *WorkspaceService
	drafts       *configurations.DraftService
	pending      *pendingConfig
	// generationService resolves and renders targets; generationRuntime plans,
	// executes and publishes them on top of it. Both are assembled once: the
	// compiler registry is a package value, so a service per call only allocated
	// a wrapper.
	generationService *generation.Service
	generationRuntime *generationruntime.Runtime
	stopGeneration    context.CancelFunc
	generationStopped chan struct{}
}

func NewConfigService(workspace *WorkspaceService) *ConfigService {
	return workspace.config()
}

func newConfigService(workspace *WorkspaceService) *ConfigService {
	s := &ConfigService{workspace: workspace, importFiles: &workspace.files, refreshingConfigs: make(map[string]*configurationRefresh)}
	s.drafts = configurations.NewDraftService(
		configurationDraftPort{configurationPort{workspace: workspace.workspace}},
		allocateConfigurationID,
		func(id string) bool { return s.refreshingConfigs[id] != nil },
	)
	s.subscriptions = deliveryserver.NewServer(s.subscriptionContent)
	s.artifactDelivery = delivery.New(deliveryPorts{workspace: workspace.workspace}, s.refreshInFlight)
	s.generationService = generation.NewService(generationPort{workspace: workspace.workspace}, targetCompilers)
	s.generationRuntime = generationruntime.New(
		generationRuntimePorts{host: workspace},
		s.generationService,
		generationruntime.Options{Observer: generationObserver{workspace: workspace}},
	)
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
	scope, failed := s.drafts.EffectiveScope(ctx, request.ID)
	if failed != nil {
		return configurationFailure[resources.Scope](failed)
	}
	return success(scope)
}

func (s *ConfigService) ListBindingCandidates(ctx context.Context, request GroupRequest) Result[[]resources.Ref] {
	scope := s.GetEffectiveScope(ctx, request)
	if !scope.OK {
		return problemKey[[]resources.Ref](scope.Error.Code, "err.configurations.outboundsReadFailed", nil)
	}
	return success(configurations.BindingCandidates(*scope.Data))
}

type ScopePreviewRequest struct {
	ConfigID string            `json:"configId"`
	Scope    []resources.Ref   `json:"scope"`
	Groups   []resources.Group `json:"groups,omitempty"`
}

func (s *ConfigService) PreviewBindingCandidates(ctx context.Context, request ScopePreviewRequest) Result[[]resources.Ref] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	candidates, failed := s.drafts.PreviewBindings(ctx, request.ConfigID, request.Scope, request.Groups)
	if failed != nil {
		return configurationFailure[[]resources.Ref](failed)
	}
	return success(candidates)
}

func (s *ConfigService) Create(ctx context.Context, draft ConfigDraft) Result[resources.Configuration] {
	if draft.Definition.ID != "" || draft.ExpectedRevision != "" {
		return problemKey[resources.Configuration]("INVALID_INPUT", "err.configurations.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	saved, failed := s.drafts.Save(ctx, draft.Definition, draft.ExpectedRevision, false)
	if failed != nil {
		return configurationFailure[resources.Configuration](failed)
	}
	emitResourceDefinition("configuration", saved.ID, saved.Revision)
	return success(saved)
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
	saved, failed := s.drafts.Save(ctx, draft.Definition, draft.ExpectedRevision, false)
	if failed != nil {
		return configurationFailure[resources.Configuration](failed)
	}
	emitResourceDefinition("configuration", saved.ID, saved.Revision)
	return success(saved)
}

func (s *ConfigService) PreviewImpact(ctx context.Context, draft ConfigDraft) Result[ConfigImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	impact, failed := s.drafts.PreviewImpact(ctx, draft.Definition, draft.ExpectedRevision)
	if failed != nil {
		return configurationFailure[ConfigImpact](failed)
	}
	return s.prepare(ctx, draft, ConfigImpact{RemovedTargets: impact.RemovedTargets, MissingBindings: impact.MissingBindings}, false)
}

func (s *ConfigService) PreviewDelete(ctx context.Context, request RuleImpactRequest) Result[ConfigImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	impact, failed := s.drafts.PreviewDelete(ctx, request.ID, request.ExpectedRevision)
	if failed != nil {
		return configurationFailure[ConfigImpact](failed)
	}
	return s.prepare(ctx, ConfigDraft{Definition: impact.Definition, ExpectedRevision: impact.Definition.Revision},
		ConfigImpact{Dependents: impact.Dependents, RemovedTargets: impact.RemovedTargets, MissingBindings: []string{}}, true)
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
	saved, failed := s.drafts.Save(ctx, pending.draft.Definition, pending.draft.ExpectedRevision, true)
	if failed != nil {
		return configurationFailure[resources.Configuration](failed)
	}
	emitResourceDefinition("configuration", saved.ID, saved.Revision)
	return success(saved)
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

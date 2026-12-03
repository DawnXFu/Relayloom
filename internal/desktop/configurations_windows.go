package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/domain/resources"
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
	importFiles        FileHandles
	refreshingConfigs  map[string]*configurationRefresh
	subscriptionServer *http.Server
	subscriptionPort   int
	subscriptionIssue  string
	subscriptionActive bool
	workspace          *WorkspaceService
	pending            *pendingConfig
	stopGeneration     context.CancelFunc
	generationStopped  chan struct{}
}

func NewConfigService(workspace *WorkspaceService) *ConfigService {
	s := &ConfigService{workspace: workspace, refreshingConfigs: make(map[string]*configurationRefresh)}
	workspace.rebindDelivery = func(port int, seq string) {
		if s.subscriptionActive {
			s.bindSubscriptions(port, seq)
		}
	}
	workspace.cancelConfigRefresh = func() {
		for _, work := range s.refreshingConfigs {
			work.cancel()
		}
		clear(s.refreshingConfigs)
	}
	return s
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
	if err != nil || config == nil {
		return problemKey[resources.Configuration]("NOT_FOUND", "err.configurations.notFound", nil)
	}
	return success(*config)
}

func (s *ConfigService) configuration(ctx context.Context, id string) (*resources.Configuration, error) {
	items, err := s.workspace.workspace.Configurations(ctx)
	for _, config := range items {
		if config.ID == id {
			return &config, nil
		}
	}
	return nil, err
}

func (s *ConfigService) GetEffectiveScope(ctx context.Context, request GroupRequest) Result[resources.Scope] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	config, err := s.configuration(ctx, request.ID)
	if err != nil || config == nil {
		return problemKey[resources.Scope]("NOT_FOUND", "err.configurations.notFound2", nil)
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
		return problemKey[[]resources.Ref](scope.Error.Code, "err.configurations.resourceReadFailed2", nil)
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
	if err != nil || config == nil {
		return problemKey[[]resources.Ref]("NOT_FOUND", "err.configurations.notFound3", nil)
	}
	catalog, err := s.configurationCatalog(ctx, *config)
	if err != nil {
		return problemKey[[]resources.Ref]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed2", nil)
	}
	if code := resources.ValidateScope(catalog, request.Scope, config.Scope); code != "" {
		return problemKey[[]resources.Ref](code, "err.configurations.code", nil)
	}
	config.Scope = request.Scope
	if request.Groups != nil {
		if issue := resources.ValidateEmbeddedGroups(catalog, request.Groups, config.Groups); issue != nil {
			return problemKey[[]resources.Ref](issue.Code, "err.configurations.code", nil)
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
	if err != nil || old == nil {
		return problemKey[resources.Configuration]("NOT_FOUND", "err.configurations.notFound4", nil)
	}
	if old.Revision != request.ExpectedRevision {
		return problemKey[resources.Configuration]("REVISION_CONFLICT", "err.configurations.revisionConflict", nil)
	}
	if old.Snapshot != nil {
		return s.copyOwnedConfiguration(ctx, *old, request.Name)
	}
	catalog, err := s.workspace.workspace.WorkspaceCatalog(ctx)
	if err != nil {
		return problemKey[resources.Configuration]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed3", nil)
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
	copied.RuleSets = slices.Clone(old.RuleSets)
	copied.Routing.Rules = slices.Clone(old.Routing.Rules)
	for i := range copied.Routing.Rules {
		copied.Routing.Rules[i].RuleSetIDs = slices.Clone(copied.Routing.Rules[i].RuleSetIDs)
	}
	copied.DNS.Resolvers = slices.Clone(old.DNS.Resolvers)
	copied.DNS.Matches = slices.Clone(old.DNS.Matches)
	copied.Targets = slices.Clone(old.Targets)
	copied.ConnectionPreferences = slices.Clone(old.ConnectionPreferences)

	targetIDs := make(map[string]string, len(copied.Targets))
	for i := range copied.Targets {
		tid, err := uuid.NewRandom()
		if err != nil {
			return problemKey[resources.Configuration]("INTERNAL_ERROR", "err.configurations.internalError3", nil)
		}
		targetIDs[copied.Targets[i].ID] = tid.String()
		copied.Targets[i].ID = tid.String()
	}
	for i := range copied.ConnectionPreferences {
		copied.ConnectionPreferences[i].TargetID = targetIDs[copied.ConnectionPreferences[i].TargetID]
	}
	if code := resources.ValidateConfiguration(catalog, copied, &copied); code != "" {
		return problemKey[resources.Configuration](code, "err.configurations.code2", nil)
	}
	return s.persist(ctx, copied, nil)
}

func (s *ConfigService) Update(ctx context.Context, draft ConfigDraft) Result[resources.Configuration] {
	if !validUUID(draft.Definition.ID) {
		return problemKey[resources.Configuration]("INVALID_INPUT", "err.configurations.invalidInput2", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.save(ctx, draft, false)
}

func (s *ConfigService) PreviewImpact(ctx context.Context, draft ConfigDraft) Result[ConfigImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	old, err := s.configuration(ctx, draft.Definition.ID)
	if err != nil || old == nil {
		return problemKey[ConfigImpact]("NOT_FOUND", "err.configurations.notFound5", nil)
	}
	if old.Revision != draft.ExpectedRevision {
		return problemKey[ConfigImpact]("REVISION_CONFLICT", "err.configurations.revisionConflict2", nil)
	}
	catalog, err := s.configurationCatalog(ctx, *old)
	if err != nil {
		return problemKey[ConfigImpact]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed4", nil)
	}
	impact := configImpact(catalog, *old, draft.Definition)
	return s.prepare(ctx, draft, impact, false)
}

func (s *ConfigService) PreviewDelete(ctx context.Context, request RuleImpactRequest) Result[ConfigImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	old, err := s.configuration(ctx, request.ID)
	if err != nil || old == nil {
		return problemKey[ConfigImpact]("NOT_FOUND", "err.configurations.notFound6", nil)
	}
	if old.Revision != request.ExpectedRevision {
		return problemKey[ConfigImpact]("REVISION_CONFLICT", "err.configurations.revisionConflict3", nil)
	}
	impact := ConfigImpact{Dependents: []string{}, RemovedTargets: []string{}, MissingBindings: []string{}}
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
		return problemKey[ConfigImpact]("INTERNAL_ERROR", "err.configurations.internalError4", nil)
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
		return problemKey[string]("STALE_CONFIRMATION", "err.configurations.staleConfirmation2", nil)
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
	config := draft.Definition
	var old *resources.Configuration
	if config.ID == "" {
		id, err := uuid.NewRandom()
		if err != nil {
			return problemKey[resources.Configuration]("INTERNAL_ERROR", "err.configurations.internalError5", nil)
		}
		config.ID = id.String()
		if len(config.Scope) == 0 {
			config.Snapshot = &resources.ConfigurationSnapshot{}
			config.Snapshot.Policy.SubscriptionRouting = config.Routing
			config.Snapshot.Policy.SubscriptionDNS = config.DNS
			config.Snapshot.SyncMemberEdges(config.Groups, "", uuid.NewString)
		}
	} else {
		var err error
		old, err = s.configuration(ctx, config.ID)
		if err != nil || old == nil {
			return problemKey[resources.Configuration]("NOT_FOUND", "err.configurations.notFound7", nil)
		}
		if old.Revision != draft.ExpectedRevision {
			return problemKey[resources.Configuration]("REVISION_CONFLICT", "err.configurations.revisionConflict4", nil)
		}
		if s.refreshingConfigs[old.ID] != nil {
			return configurationConflict[resources.Configuration]("CONFIGURATION_UPDATING", old.Revision)
		}
		if old.Snapshot != nil {
			if code := applyOwnedDraft(&config, old); code != "" {
				return invalidConfigurationChange(code)
			}
		}
	}
	for index := range config.Targets {
		target := &config.Targets[index]
		if target.ID != "" {
			if old == nil || !slices.Contains(old.Targets, *target) {
				return problemKey[resources.Configuration]("INVALID_TARGET", "err.configurations.invalidTarget", nil)
			}
			continue
		}
		id, err := uuid.NewRandom()
		if err != nil {
			return problemKey[resources.Configuration]("INTERNAL_ERROR", "err.configurations.internalError6", nil)
		}
		target.ID = id.String()
	}
	if old != nil && confirmed {
		config.ConnectionPreferences = slices.DeleteFunc(config.ConnectionPreferences, func(preference resources.ConnectionPreference) bool {
			return slices.Contains(old.ConnectionPreferences, preference) && !slices.ContainsFunc(config.Targets, func(target resources.Target) bool {
				return target.ID == preference.TargetID
			})
		})
	}
	catalog, err := s.configurationCatalog(ctx, config)
	if err != nil {
		return problemKey[resources.Configuration]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed6", nil)
	}
	if old != nil && !confirmed {
		impact := configImpact(catalog, *old, config)
		if len(impact.RemovedTargets) != 0 || len(impact.MissingBindings) != 0 {
			return problemKey[resources.Configuration]("CONFIRMATION_REQUIRED", "err.configurations.confirmationRequired", nil)
		}
	}
	if code := resources.ValidateConfiguration(catalog, config, old); code != "" {
		return problemKey[resources.Configuration](code, "err.configurations.code3", nil)
	}
	return s.persist(ctx, config, old)
}

func (s *ConfigService) persist(ctx context.Context, config resources.Configuration, old *resources.Configuration) Result[resources.Configuration] {
	saved, err := s.workspace.workspace.SaveConfiguration(ctx, config, old)
	if err != nil {
		return problemKey[resources.Configuration]("CONFIG_SAVE_FAILED", "err.configurations.configSaveFailed2", nil)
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

func configImpact(catalog resources.WorkspaceCatalog, old, next resources.Configuration) ConfigImpact {
	result := ConfigImpact{RemovedTargets: []string{}, MissingBindings: []string{}}
	for _, target := range old.Targets {
		if !slices.Contains(next.Targets, target) {
			result.RemovedTargets = append(result.RemovedTargets, target.ID)
		}
	}
	before, after := resources.ExpandScope(catalog, old), resources.ExpandScope(catalog, next)
	checkRef := func(id string, ref resources.Ref) {
		if ref.Kind == "node" && slices.Contains(before.Nodes, ref.ID) && !slices.Contains(after.Nodes, ref.ID) ||
			ref.Kind == "group" && slices.Contains(before.Groups, ref.ID) && !slices.Contains(after.Groups, ref.ID) {
			result.MissingBindings = append(result.MissingBindings, id)
		}
	}
	for _, rule := range old.Routing.Rules {
		checkRef(rule.ID, rule.Outbound)
	}
	if old.DNS.Enabled {
		for _, resolver := range old.DNS.Resolvers {
			checkRef(resolver.ID, resolver.Outbound)
		}
	}
	return result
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
	configs, err := w.Configurations(ctx)
	if err != nil {
		return nil, err
	}
	for _, cfg := range configs {
		catalog, err := s.configurationCatalog(ctx, cfg)
		if err != nil {
			return nil, err
		}
		scope := resources.ExpandScope(catalog, cfg)
		if scope.Limited {
			add(resources.ExpansionLimit, "error", cfg.ID, "", "scope", "")
		}
		for _, missing := range scope.Missing {
			add("MISSING_REFERENCE", "error", cfg.ID, "", "scope/"+missing.ID, "")
		}
		for _, group := range cfg.Groups {
			if len(group.Members) == 0 {
				add("EMPTY_GROUP", "warning", cfg.ID, "", "groups/"+group.ID, "")
			}
		}
		if cfg.DNS.Enabled {
			sets := make(map[string]resources.RuleSet, len(cfg.RuleSets))
			for _, rs := range cfg.RuleSets {
				sets[rs.ID] = rs
			}
			for _, match := range cfg.DNS.Matches {
				rs, ok := sets[match.RuleSetID]
				if !ok {
					add("MISSING_REFERENCE", "error", cfg.ID, "", "dnsMatches", "")
				} else if !rs.DNSApplicable() {
					add("INVALID_RULE_SCOPE", "error", cfg.ID, "", "dnsMatches", "")
				}
			}
		}
		for _, target := range cfg.Targets {
			state, err := w.GenerationState(ctx, target.ID)
			if err != nil {
				return nil, err
			}
			clear(state.Artifact)
			for _, issue := range state.Diagnostics {
				add(issue.Code, "error", issue.SubjectID, target.ID, issue.Field, state.LastAttempt)
			}
			if len(state.Diagnostics) > 0 && state.Digest != "" {
				add("GENERATION_STALE", "warning", cfg.ID, target.ID, "artifact", state.LastAttempt)
			}
		}
	}
	entries, err := w.SourceEntries(ctx, "", false)
	if err != nil {
		return nil, err
	}
	reader := &SourceService{workspace: s.workspace}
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
	if err := w.EnsureDetection(ctx); err != nil {
		return nil, err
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

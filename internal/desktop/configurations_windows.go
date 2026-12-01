package desktop

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"relayloom/internal/domain/resources"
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
	s := &ConfigService{workspace: workspace}
	workspace.rebindDelivery = func(port int, seq string) {
		if s.subscriptionActive {
			s.bindSubscriptions(port, seq)
		}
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
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problemKey[resources.Scope]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed", nil)
	}
	scope := graph.ConfigurationScope(*config)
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
	ConfigID string          `json:"configId"`
	Scope    []resources.Ref `json:"scope"`
}

func (s *ConfigService) PreviewBindingCandidates(ctx context.Context, request ScopePreviewRequest) Result[[]resources.Ref] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	config, err := s.configuration(ctx, request.ConfigID)
	if err != nil || config == nil {
		return problemKey[[]resources.Ref]("NOT_FOUND", "err.configurations.notFound3", nil)
	}
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problemKey[[]resources.Ref]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed2", nil)
	}
	if code := graph.ValidateScope(config.ID, request.Scope, config.Scope); code != "" {
		return problemKey[[]resources.Ref](code, "err.configurations.code", nil)
	}
	config.Scope = request.Scope
	scope := graph.ConfigurationScope(*config)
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
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problemKey[resources.Configuration]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed3", nil)
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return problemKey[resources.Configuration]("INTERNAL_ERROR", "err.configurations.internalError", nil)
	}
	copy := *old
	copy.ID, copy.Name = id.String(), request.Name
	groups := make([]resources.Group, 0)
	ids := make(map[string]string)
	for key, group := range graph.Groups {
		if group.Owner != old.ID {
			continue
		}
		id, err := uuid.NewRandom()
		if err != nil {
			return problemKey[resources.Configuration]("INTERNAL_ERROR", "err.configurations.internalError2", nil)
		}
		group.ID, group.Owner = id.String(), copy.ID
		ids[key] = group.ID
		groups = append(groups, group)
	}
	for i := range copy.Targets {
		id, err := uuid.NewRandom()
		if err != nil {
			return problemKey[resources.Configuration]("INTERNAL_ERROR", "err.configurations.internalError3", nil)
		}
		ids[copy.Targets[i].ID] = id.String()
		copy.Targets[i].ID = id.String()
	}
	remap := func(ref resources.Ref) resources.Ref {
		if id, found := ids[ref.ID]; found && ref.Kind == "group" {
			ref.ID = id
		}
		return ref
	}
	for i, group := range groups {
		for j := range group.Members {
			group.Members[j] = remap(group.Members[j])
		}
		if group.Selected != nil {
			selected := remap(*group.Selected)
			group.Selected = &selected
		}
		groups[i] = group
		graph.Groups[group.ID] = group
		graph.Identities[group.ID] = resources.Identity{Kind: "proxy_group", Owner: copy.ID}
	}
	for i := range copy.Scope {
		copy.Scope[i] = remap(copy.Scope[i])
	}
	for _, bindings := range [][]resources.Binding{copy.RoutingBindings, copy.DNSBindings} {
		for i := range bindings {
			bindings[i].Outbound = remap(bindings[i].Outbound)
		}
	}
	for i := range copy.ConnectionPreferences {
		preference := &copy.ConnectionPreferences[i]
		preference.TargetID = ids[preference.TargetID]
	}
	// Copy the existing draft, including references that already need repair.
	if code := graph.ValidateConfiguration(copy, &copy); code != "" {
		return problemKey[resources.Configuration](code, "err.configurations.code2", nil)
	}
	return s.persist(ctx, copy, nil, groups)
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
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problemKey[ConfigImpact]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed4", nil)
	}
	impact := configImpact(graph, *old, draft.Definition)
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
	deletion, err := s.workspace.deletionImpact(ctx, old.ID)
	if err != nil {
		return problemKey[ConfigImpact]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed5", nil)
	}
	impact := ConfigImpact{Dependents: dependencyIDs(deletion.Dependents), RemovedTargets: []string{}, MissingBindings: []string{}}
	for _, item := range deletion.Owned {
		if item.Kind == "target" {
			impact.RemovedTargets = append(impact.RemovedTargets, item.ID)
		}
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
	pending := s.confirm(ctx, request.Token, false)
	if pending == nil {
		return problemKey[resources.Configuration]("STALE_CONFIRMATION", "err.configurations.staleConfirmation", nil)
	}
	return s.save(ctx, pending.draft, true)
}

func (s *ConfigService) Delete(ctx context.Context, request GroupConfirmation) Result[string] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.confirm(ctx, request.Token, true)
	if pending == nil {
		return problemKey[string]("STALE_CONFIRMATION", "err.configurations.staleConfirmation2", nil)
	}
	id := pending.draft.Definition.ID
	seq, err := s.workspace.workspace.DeleteConfiguration(ctx, id, pending.seq)
	if err != nil {
		return problemKey[string]("CONFIG_SAVE_FAILED", "err.configurations.configSaveFailed", nil)
	}
	emitResourceDefinition("configuration", id, seq)
	return success(seq)
}

func (s *ConfigService) confirm(ctx context.Context, token string, remove bool) *pendingConfig {
	pending := s.pending
	if pending == nil || pending.delete != remove || pending.token != token {
		return nil
	}
	s.pending = nil
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil || settings.Revision != pending.seq || !time.Now().Before(pending.expires) {
		return nil
	}
	return pending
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
	} else {
		var err error
		old, err = s.configuration(ctx, config.ID)
		if err != nil || old == nil {
			return problemKey[resources.Configuration]("NOT_FOUND", "err.configurations.notFound7", nil)
		}
		if old.Revision != draft.ExpectedRevision {
			return problemKey[resources.Configuration]("REVISION_CONFLICT", "err.configurations.revisionConflict4", nil)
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
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problemKey[resources.Configuration]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed6", nil)
	}
	if old != nil && !confirmed {
		impact := configImpact(graph, *old, config)
		if len(impact.RemovedTargets) != 0 || len(impact.MissingBindings) != 0 {
			return problemKey[resources.Configuration]("CONFIRMATION_REQUIRED", "err.configurations.confirmationRequired", nil)
		}
	}
	if code := graph.ValidateConfiguration(config, old); code != "" {
		return problemKey[resources.Configuration](code, "err.configurations.code3", nil)
	}
	return s.persist(ctx, config, old, nil)
}

func (s *ConfigService) persist(ctx context.Context, config resources.Configuration, old *resources.Configuration, groups []resources.Group) Result[resources.Configuration] {
	saved, err := s.workspace.workspace.SaveConfiguration(ctx, config, old, groups)
	if err != nil {
		return problemKey[resources.Configuration]("CONFIG_SAVE_FAILED", "err.configurations.configSaveFailed2", nil)
	}
	emitResourceDefinition("configuration", saved.ID, saved.Revision)
	return success(saved)
}

func configImpact(graph resources.GroupGraph, old, next resources.Configuration) ConfigImpact {
	result := ConfigImpact{RemovedTargets: []string{}, MissingBindings: []string{}}
	for _, target := range old.Targets {
		if !slices.Contains(next.Targets, target) {
			result.RemovedTargets = append(result.RemovedTargets, target.ID)
		}
	}
	before, after := graph.ConfigurationScope(old), graph.ConfigurationScope(next)
	for _, bindings := range [][]resources.Binding{old.RoutingBindings, old.DNSBindings} {
		for _, binding := range bindings {
			ref := binding.Outbound
			if ref.Kind == "node" && slices.Contains(before.Nodes, ref.ID) && !slices.Contains(after.Nodes, ref.ID) ||
				ref.Kind == "group" && slices.Contains(before.Groups, ref.ID) && !slices.Contains(after.Groups, ref.ID) {
				result.MissingBindings = append(result.MissingBindings, binding.RequirementID)
			}
		}
	}
	return result
}

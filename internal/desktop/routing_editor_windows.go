package desktop

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

type RoutingUpstreamCandidate struct {
	ConfigID      string                  `json:"configId"`
	Name          string                  `json:"name"`
	OriginID      string                  `json:"originId"`
	Revision      string                  `json:"revision"`
	Rules         []resources.RoutingRule `json:"rules"`
	RefreshFailed bool                    `json:"refreshFailed,omitempty"`
}

type RoutingChangeDraft struct {
	ConfigRevision    string                             `json:"configRevision"`
	PolicyRevision    string                             `json:"policyRevision"`
	SourceRevision    string                             `json:"sourceRevision"`
	SourceConfigID    string                             `json:"sourceConfigId"`
	SourceOriginID    string                             `json:"sourceOriginId"`
	Mode              string                             `json:"mode"`
	LocalRules        []resources.RoutingRule            `json:"localRules"`
	UpstreamOutbounds []resources.RoutingOutboundMapping `json:"upstreamOutbounds"`
}

type RoutingEditorState struct {
	ConfigRevision string                   `json:"configRevision"`
	Policy         *resources.RoutingPolicy `json:"policy,omitempty"`
	EffectiveRules []resources.RoutingRule  `json:"effectiveRules"`
	Diagnostic     string                   `json:"diagnostic,omitempty"`
}

func routingEditorState(cfg resources.Configuration, policy *resources.RoutingPolicy) RoutingEditorState {
	state := RoutingEditorState{ConfigRevision: cfg.Revision, Policy: policy}
	if policy != nil {
		rules, err := policy.EffectiveRules()
		state.EffectiveRules, state.Diagnostic = rules, resources.PolicyErrorCode(err)
	}
	return state
}

func (s *PolicyService) GetRoutingEditor(ctx context.Context, configID string) Result[RoutingEditorState] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	cfg, prior, problem := s.readRoutingEditor(ctx, configID)
	if problem != nil {
		return Result[RoutingEditorState]{Error: problem}
	}
	state := routingEditorState(cfg, prior)
	if prior != nil && state.Diagnostic == "" {
		if problem := s.validateRoutingChange(ctx, cfg, *prior, prior); problem != nil {
			state.Diagnostic = problem.Code
		}
	}
	return success(state)
}

func (s *PolicyService) ListRoutingUpstreams(ctx context.Context, configID, query, cursor string) Result[[]RoutingUpstreamCandidate] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	if _, problem := policyReads.check(s.workspace.workspace.ConfigurationByID(ctx, configID)); problem != nil {
		return Result[[]RoutingUpstreamCandidate]{Error: problem}
	}
	configs, problem := policyReads.check(s.workspace.workspace.Configurations(ctx))
	if problem != nil {
		return Result[[]RoutingUpstreamCandidate]{Error: problem}
	}
	slices.SortFunc(configs, func(a, b resources.Configuration) int { return strings.Compare(a.ID, b.ID) })
	items := make([]RoutingUpstreamCandidate, 0)
	query = strings.ToLower(strings.TrimSpace(query))
	for _, cfg := range configs {
		if cfg.ID <= cursor || !strings.Contains(strings.ToLower(cfg.Name), query) {
			continue
		}
		snapshot, problem := s.routingSnapshot(ctx, cfg)
		if problem != nil {
			return Result[[]RoutingUpstreamCandidate]{Error: problem}
		}
		if snapshot == nil || snapshot.OriginID == "" || len(snapshot.Rules) == 0 {
			continue
		}
		failedEpoch, failed := s.workspace.routingRefreshFailures[cfg.ID]
		items = append(items, RoutingUpstreamCandidate{
			ConfigID: cfg.ID, Name: cfg.Name, OriginID: string(snapshot.OriginID),
			Revision: snapshot.Revision, Rules: snapshot.Rules, RefreshFailed: failed && failedEpoch == s.workspace.generation,
		})
		if len(items) == 50 {
			break
		}
	}
	return success(items)
}

func (s *PolicyService) PreviewRoutingChange(ctx context.Context, configID string, draft RoutingChangeDraft) Result[RoutingEditorState] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	cfg, prior, policy, problem := s.prepareRoutingChange(ctx, configID, draft)
	if problem != nil {
		return Result[RoutingEditorState]{Error: problem}
	}
	state := routingEditorState(cfg, &policy)
	if state.Diagnostic == "" {
		if problem := s.validateRoutingChange(ctx, cfg, policy, prior); problem != nil {
			state.Diagnostic = problem.Code
		}
	}
	return success(state)
}

func (s *PolicyService) SaveRoutingChange(ctx context.Context, configID string, draft RoutingChangeDraft) Result[RoutingEditorState] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	cfg, prior, policy, problem := s.prepareRoutingChange(ctx, configID, draft)
	if problem != nil {
		return Result[RoutingEditorState]{Error: problem}
	}
	if problem := s.validateRoutingChange(ctx, cfg, policy, prior); problem != nil {
		return Result[RoutingEditorState]{Error: problem}
	}
	next := cfg
	if cfg.Snapshot != nil && cfg.Snapshot.Routing == nil {
		legacy, problem := s.routingSnapshot(ctx, cfg)
		if problem != nil {
			return Result[RoutingEditorState]{Error: problem}
		}
		if legacy != nil {
			private := *cfg.Snapshot
			private.Routing = legacy
			next.Snapshot = &private
		}
	}
	if prior == nil {
		policy.ID = uuid.NewString()
		next.RoutingPolicyRef = policy.ID
	}
	saved, problem := policyWrites.check(s.workspace.workspace.CommitConfigurationRefresh(ctx, sqlite.ConfigurationRefreshCommit{
		Configuration: next, PrevConfiguration: &cfg, RoutingPolicy: &policy, PrevRoutingPolicy: prior,
	}))
	if problem != nil {
		return Result[RoutingEditorState]{Error: problem}
	}
	policy.Revision = saved.Revision
	emitResourceDefinition("routing_policy", policy.ID, saved.Revision)
	emitResourceDefinition("configuration", saved.ID, saved.Revision)
	return success(routingEditorState(saved, &policy))
}

func (s *PolicyService) validateRoutingChange(ctx context.Context, cfg resources.Configuration, policy resources.RoutingPolicy, prior *resources.RoutingPolicy) *Problem {
	scope, err := s.expandConfigurationScope(ctx, cfg)
	if err != nil {
		return problemKey[RoutingEditorState]("POLICY_READ_FAILED", "err.policy.readFailed", nil).Error
	}
	ruleSets, err := s.ruleSetsMap(ctx)
	if err != nil {
		return problemKey[RoutingEditorState]("POLICY_READ_FAILED", "err.policy.readFailed", nil).Error
	}
	effective, err := policy.EffectiveRules()
	if err != nil {
		return problemKey[RoutingEditorState](resources.PolicyErrorCode(err), "err.policy.invalidInput", nil).Error
	}
	mappings := make(map[resources.Ref]bool, len(policy.UpstreamOutbounds))
	for _, mapping := range policy.UpstreamOutbounds {
		if mappings[mapping.Source] {
			return problemKey[RoutingEditorState]("INVALID_BINDING", "err.policy.invalidInput", nil).Error
		}
		mappings[mapping.Source] = true
	}
	for _, rule := range effective {
		if !resources.ValidBindingOutbound(rule.Outbound, scope) {
			return problemKey[RoutingEditorState]("INVALID_BINDING", "err.policy.invalidInput", nil).Error
		}
		for _, id := range rule.RuleSetIDs {
			if _, found := ruleSets[id]; !found {
				return problemKey[RoutingEditorState]("MISSING_RULE_SET", "err.policy.invalidInput", nil).Error
			}
		}
	}
	result := resources.ValidateRoutingPolicy(policy, ruleSets, resources.RoutingPolicyOptions{Previous: prior, Scope: &scope})
	if !result.OK() {
		return validationProblem[RoutingEditorState](result).Error
	}
	return nil
}

// Older imports stored their unprojected rules on the owning routing policy.
// Use that representation until the source's next successful import refresh.
func (s *PolicyService) routingSnapshot(ctx context.Context, cfg resources.Configuration) (*resources.ImportedRoutingSnapshot, *Problem) {
	if cfg.Snapshot == nil || cfg.Snapshot.Origin == nil {
		return nil, nil
	}
	if cfg.Snapshot.Routing != nil {
		return cfg.Snapshot.Routing, nil
	}
	if cfg.RoutingPolicyRef == "" {
		return nil, nil
	}
	policy, err := s.workspace.workspace.RoutingPolicy(ctx, cfg.RoutingPolicyRef)
	if notFoundError(err) {
		return nil, nil
	}
	if err != nil {
		return nil, problemKey[RoutingEditorState]("POLICY_READ_FAILED", "err.policy.readFailed", nil).Error
	}
	if policy.ExplicitUpstream || policy.Origin == nil || policy.Origin.SourceConfigID != cfg.ID ||
		policy.Origin.OriginID != string(cfg.Snapshot.Origin.ID) {
		return nil, nil
	}
	return &resources.ImportedRoutingSnapshot{
		OriginID: cfg.Snapshot.Origin.ID, Revision: policy.Revision, Rules: policy.SubscriptionRules,
	}, nil
}

func (s *PolicyService) readRoutingEditor(ctx context.Context, id string) (resources.Configuration, *resources.RoutingPolicy, *Problem) {
	cfg, problem := policyReads.check(s.workspace.workspace.ConfigurationByID(ctx, id))
	if problem != nil || cfg.RoutingPolicyRef == "" {
		return cfg, nil, problem
	}
	policy, problem := policyReads.check(s.workspace.workspace.RoutingPolicy(ctx, cfg.RoutingPolicyRef))
	if problem == nil && policy.ConfigID != id {
		problem = problemKey[RoutingEditorState]("OBJECT_OUT_OF_SCOPE", "err.policy.invalidInput", nil).Error
	}
	return cfg, &policy, problem
}

func (s *PolicyService) prepareRoutingChange(ctx context.Context, id string, draft RoutingChangeDraft) (resources.Configuration, *resources.RoutingPolicy, resources.RoutingPolicy, *Problem) {
	cfg, prior, problem := s.readRoutingEditor(ctx, id)
	policy := resources.RoutingPolicy{ConfigID: id, Name: resources.PolicyName(cfg.Name, " Routing")}
	if problem != nil {
		return cfg, prior, policy, problem
	}
	if prior != nil {
		policy = *prior
	}
	conflict := func(revision string) *Problem {
		res := problemKey[RoutingEditorState]("REVISION_CONFLICT", "err.policy.revisionConflict", nil)
		res.Error.CurrentRevision, res.Error.Retryable = revision, true
		return res.Error
	}
	if cfg.Revision != draft.ConfigRevision {
		return cfg, prior, policy, conflict(cfg.Revision)
	}
	if policy.Revision != draft.PolicyRevision {
		return cfg, prior, policy, conflict(policy.Revision)
	}
	previousMode := policy.Mode
	policy.Mode, policy.LocalRules = draft.Mode, draft.LocalRules
	policy.NormalizeModeTransition(previousMode)
	policy.UpdatedAt = timestamp()
	if draft.Mode == resources.RoutingReplace && (draft.SourceConfigID == "" ||
		(policy.Origin != nil && policy.Origin.SourceConfigID == draft.SourceConfigID &&
			policy.Origin.OriginID == draft.SourceOriginID && policy.UpstreamRevision == "")) {
		return cfg, prior, policy, nil
	}
	source, problem := policyReads.check(s.workspace.workspace.ConfigurationByID(ctx, draft.SourceConfigID))
	if problem != nil {
		return cfg, prior, policy, problem
	}
	snapshot, problem := s.routingSnapshot(ctx, source)
	if problem != nil {
		return cfg, prior, policy, problem
	}
	if snapshot == nil {
		return cfg, prior, policy, problemKey[RoutingEditorState]("POLICY_UPSTREAM_EMPTY", "err.policy.invalidInput", nil).Error
	}
	if snapshot.Revision != draft.SourceRevision || string(snapshot.OriginID) != draft.SourceOriginID {
		return cfg, prior, policy, conflict(snapshot.Revision)
	}
	policy.Origin = &resources.PolicyOrigin{SourceConfigID: source.ID, OriginID: string(snapshot.OriginID), UpdatedAt: policy.UpdatedAt}
	policy.ExplicitUpstream = true
	policy.UpstreamRevision = snapshot.Revision
	policy.UpstreamOutbounds = slices.Clone(draft.UpstreamOutbounds)
	policy.SubscriptionRules = resources.ProjectImportedRouting(*snapshot, policy.UpstreamOutbounds)
	return cfg, prior, policy, nil
}

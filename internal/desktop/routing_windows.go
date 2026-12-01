package desktop

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"relayloom/internal/domain/resources"
)

type RoutingDraft struct {
	ID               string                     `json:"id,omitempty"`
	Name             string                     `json:"name"`
	ExpectedRevision string                     `json:"expectedRevision,omitempty"`
	Classifications  []resources.Classification `json:"classifications"`
}

type routingDelete struct {
	id, token string
	seq       int64
	expires   time.Time
}

type PoliciesService struct {
	workspace  *WorkspaceService
	pending    *routingDelete
	pendingDNS *dnsDeletion
}

func NewPoliciesService(workspace *WorkspaceService) *PoliciesService {
	return &PoliciesService{workspace: workspace}
}

func (s *PoliciesService) ListRouting(ctx context.Context) Result[[]resources.RoutingPolicy] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	items, err := s.workspace.workspace.RoutingPolicies(ctx)
	if err != nil {
		return problemKey[[]resources.RoutingPolicy]("POLICY_READ_FAILED", "err.routing.policyReadFailed", nil)
	}
	if items == nil {
		items = []resources.RoutingPolicy{}
	}
	return success(items)
}

func (s *PoliciesService) routing(ctx context.Context, id string) (*resources.RoutingPolicy, error) {
	items, err := s.workspace.workspace.RoutingPolicies(ctx)
	if err != nil {
		return nil, err
	}
	for _, policy := range items {
		if policy.ID == id {
			return &policy, nil
		}
	}
	return nil, nil
}

func (s *PoliciesService) CreateRouting(ctx context.Context, draft RoutingDraft) Result[resources.RoutingPolicy] {
	if draft.ID != "" || draft.ExpectedRevision != "" {
		return problemKey[resources.RoutingPolicy]("INVALID_INPUT", "err.routing.invalidInput", nil)
	}
	return s.saveRouting(ctx, draft)
}

func (s *PoliciesService) UpdateRouting(ctx context.Context, draft RoutingDraft) Result[resources.RoutingPolicy] {
	if !validUUID(draft.ID) {
		return problemKey[resources.RoutingPolicy]("INVALID_INPUT", "err.routing.invalidInput2", nil)
	}
	return s.saveRouting(ctx, draft)
}

func (s *PoliciesService) saveRouting(ctx context.Context, draft RoutingDraft) Result[resources.RoutingPolicy] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	var prior *resources.RoutingPolicy
	policy := resources.RoutingPolicy{ID: draft.ID, Name: draft.Name, Classifications: draft.Classifications}
	if draft.ID == "" {
		id, err := uuid.NewRandom()
		if err != nil {
			return problemKey[resources.RoutingPolicy]("INTERNAL_ERROR", "err.routing.internalError", nil)
		}
		policy.ID = id.String()
	} else {
		var err error
		prior, err = s.routing(ctx, draft.ID)
		if err != nil || prior == nil {
			return problemKey[resources.RoutingPolicy]("NOT_FOUND", "err.routing.notFound", nil)
		}
		if prior.Revision != draft.ExpectedRevision {
			return routingConflict(prior.Revision)
		}
	}
	known := make(map[string]bool)
	if prior != nil {
		for _, row := range prior.Classifications {
			known[row.ID] = true
		}
	}
	for index := range policy.Classifications {
		row := &policy.Classifications[index]
		if row.ID != "" {
			if !known[row.ID] {
				return problemKey[resources.RoutingPolicy]("INVALID_CLASSIFICATION", "err.routing.invalidClassification", nil)
			}
			continue
		}
		id, err := uuid.NewRandom()
		if err != nil {
			return problemKey[resources.RoutingPolicy]("INTERNAL_ERROR", "err.routing.internalError2", nil)
		}
		row.ID = id.String()
	}
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problemKey[resources.RoutingPolicy]("RESOURCE_READ_FAILED", "err.routing.resourceReadFailed", nil)
	}
	return s.persistRouting(ctx, graph, policy, prior)
}

func (s *PoliciesService) CopyRouting(ctx context.Context, request RuleCopyRequest) Result[resources.RoutingPolicy] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	prior, err := s.routing(ctx, request.ID)
	if err != nil || prior == nil {
		return problemKey[resources.RoutingPolicy]("NOT_FOUND", "err.routing.notFound2", nil)
	}
	if prior.Revision != request.ExpectedRevision {
		return routingConflict(prior.Revision)
	}
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problemKey[resources.RoutingPolicy]("RESOURCE_READ_FAILED", "err.routing.resourceReadFailed2", nil)
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return problemKey[resources.RoutingPolicy]("INTERNAL_ERROR", "err.routing.internalError3", nil)
	}
	policy := resources.RoutingPolicy{ID: id.String(), Name: request.Name, Classifications: slices.Clone(prior.Classifications)}
	for index := range policy.Classifications {
		row := &policy.Classifications[index]
		newID, err := uuid.NewRandom()
		if err != nil {
			return problemKey[resources.RoutingPolicy]("INTERNAL_ERROR", "err.routing.internalError4", nil)
		}
		row.ID = newID.String()
		row.RuleSetIDs = slices.Clone(row.RuleSetIDs)
	}
	return s.persistRouting(ctx, graph, policy, nil)
}

func (s *PoliciesService) persistRouting(ctx context.Context, graph resources.RuleGraph, policy resources.RoutingPolicy, prior *resources.RoutingPolicy) Result[resources.RoutingPolicy] {
	if code := graph.ValidateRouting(policy, prior); code != "" {
		return problemKey[resources.RoutingPolicy](code, "err.routing.code", nil)
	}
	saved, err := s.workspace.workspace.SaveRoutingPolicy(ctx, policy, prior)
	if err != nil {
		return problemKey[resources.RoutingPolicy]("POLICY_SAVE_FAILED", "err.routing.policySaveFailed", nil)
	}
	emitResourceDefinition("routing_policy", saved.ID, saved.Revision)
	return success(saved)
}

func (s *PoliciesService) PreviewDeleteRouting(ctx context.Context, request RuleImpactRequest) Result[GroupImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	policy, err := s.routing(ctx, request.ID)
	if err != nil || policy == nil {
		return problemKey[GroupImpact]("NOT_FOUND", "err.routing.notFound3", nil)
	}
	if policy.Revision != request.ExpectedRevision {
		return problemKey[GroupImpact]("REVISION_CONFLICT", "err.routing.revisionConflict", nil)
	}
	dependents, err := s.workspace.deletionImpact(ctx, policy.ID)
	if err != nil {
		return problemKey[GroupImpact]("RESOURCE_READ_FAILED", "err.routing.resourceReadFailed3", nil)
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[GroupImpact]("WORKSPACE_UNAVAILABLE", "err.routing.workspaceUnavailable", nil)
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return problemKey[GroupImpact]("INTERNAL_ERROR", "err.routing.internalError5", nil)
	}
	s.pending = &routingDelete{id: policy.ID, token: id.String(), seq: settings.Revision, expires: time.Now().Add(5 * time.Minute)}
	return success(GroupImpact{Token: id.String(), Dependents: dependencyIDs(dependents.Dependents)})
}

func (s *PoliciesService) DeleteRouting(ctx context.Context, confirm GroupConfirmation) Result[string] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	request := s.pending
	if request == nil || request.token != confirm.Token || !time.Now().Before(request.expires) {
		return problemKey[string]("STALE_CONFIRMATION", "err.routing.staleConfirmation", nil)
	}
	s.pending = nil
	seq, err := s.workspace.workspace.DeleteRoutingPolicy(ctx, request.id, request.seq)
	if err != nil {
		return problemKey[string]("STALE_CONFIRMATION", "err.routing.staleConfirmation2", nil)
	}
	emitResourceDefinition("routing_policy", request.id, seq)
	return success(seq)
}

func routingConflict(revision string) Result[resources.RoutingPolicy] {
	result := problemKey[resources.RoutingPolicy]("REVISION_CONFLICT", "err.routing.revisionConflict2", nil)
	result.Error.CurrentRevision = revision
	return result
}

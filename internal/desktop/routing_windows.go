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
		return problem[[]resources.RoutingPolicy]("POLICY_READ_FAILED", "无法读取分流策略。")
	}
	if items == nil {
		items = []resources.RoutingPolicy{}
	}
	return success(items)
}

func (s *PoliciesService) GetRouting(ctx context.Context, request GroupRequest) Result[resources.RoutingPolicy] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	policy, err := s.routing(ctx, request.ID)
	if err != nil {
		return problem[resources.RoutingPolicy]("POLICY_READ_FAILED", "无法读取分流策略。")
	}
	if policy == nil {
		return problem[resources.RoutingPolicy]("NOT_FOUND", "找不到分流策略。")
	}
	return success(*policy)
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
		return problem[resources.RoutingPolicy]("INVALID_INPUT", "新策略无需提供标识或版本。")
	}
	return s.saveRouting(ctx, draft)
}

func (s *PoliciesService) UpdateRouting(ctx context.Context, draft RoutingDraft) Result[resources.RoutingPolicy] {
	if !validUUID(draft.ID) {
		return problem[resources.RoutingPolicy]("INVALID_INPUT", "分流策略标识无效。")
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
			return problem[resources.RoutingPolicy]("INTERNAL_ERROR", "无法分配策略标识。")
		}
		policy.ID = id.String()
	} else {
		var err error
		prior, err = s.routing(ctx, draft.ID)
		if err != nil || prior == nil {
			return problem[resources.RoutingPolicy]("NOT_FOUND", "找不到分流策略。")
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
				return problem[resources.RoutingPolicy]("INVALID_CLASSIFICATION", "分类标识不属于当前策略。")
			}
			continue
		}
		id, err := uuid.NewRandom()
		if err != nil {
			return problem[resources.RoutingPolicy]("INTERNAL_ERROR", "无法分配分类标识。")
		}
		row.ID = id.String()
	}
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problem[resources.RoutingPolicy]("RESOURCE_READ_FAILED", "无法读取规则集。")
	}
	return s.persistRouting(ctx, graph, policy, prior, nil)
}

func (s *PoliciesService) CopyRouting(ctx context.Context, request RuleCopyRequest) Result[resources.RoutingPolicy] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	prior, err := s.routing(ctx, request.ID)
	if err != nil || prior == nil {
		return problem[resources.RoutingPolicy]("NOT_FOUND", "找不到分流策略。")
	}
	if prior.Revision != request.ExpectedRevision {
		return routingConflict(prior.Revision)
	}
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problem[resources.RoutingPolicy]("RESOURCE_READ_FAILED", "无法读取规则集。")
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return problem[resources.RoutingPolicy]("INTERNAL_ERROR", "无法分配策略标识。")
	}
	policy := resources.RoutingPolicy{ID: id.String(), Name: request.Name, Classifications: slices.Clone(prior.Classifications)}
	mapping := make(map[string]string)
	for key, set := range graph.Sets {
		if set.Owner == prior.ID {
			newID, err := uuid.NewRandom()
			if err != nil {
				return problem[resources.RoutingPolicy]("INTERNAL_ERROR", "无法分配规则集标识。")
			}
			mapping[key] = newID.String()
		}
	}
	var copies []resources.RuleSet
	for previousID, newID := range mapping {
		set := graph.Sets[previousID]
		set.ID, set.Owner = newID, policy.ID
		set.Members = slices.Clone(set.Members)
		for index, member := range set.Members {
			if next := mapping[member.ID]; next != "" {
				set.Members[index].ID = next
			}
		}
		graph.Identities[newID] = resources.Identity{Kind: "rule_set", Owner: policy.ID}
		graph.Sets[newID] = set
		copies = append(copies, set)
	}
	for index := range policy.Classifications {
		row := &policy.Classifications[index]
		newID, err := uuid.NewRandom()
		if err != nil {
			return problem[resources.RoutingPolicy]("INTERNAL_ERROR", "无法分配分类标识。")
		}
		row.ID = newID.String()
		row.RuleSetIDs = slices.Clone(row.RuleSetIDs)
		for index, ref := range row.RuleSetIDs {
			if next := mapping[ref]; next != "" {
				row.RuleSetIDs[index] = next
			}
		}
	}
	return s.persistRouting(ctx, graph, policy, nil, copies)
}

func (s *PoliciesService) persistRouting(ctx context.Context, graph resources.RuleGraph, policy resources.RoutingPolicy, prior *resources.RoutingPolicy, copies []resources.RuleSet) Result[resources.RoutingPolicy] {
	if code := graph.ValidateRouting(policy, prior); code != "" {
		return problem[resources.RoutingPolicy](code, "请检查分类顺序、末尾兜底及规则集引用。")
	}
	for _, copy := range copies {
		graph.Identities[policy.ID] = resources.Identity{Kind: "routing_policy"}
		if code := graph.ValidateSet(copy, nil); code != "" {
			return problem[resources.RoutingPolicy](code, "无法复制私有规则集。")
		}
	}
	saved, err := s.workspace.workspace.SaveRoutingPolicy(ctx, policy, prior, copies)
	if err != nil {
		return problem[resources.RoutingPolicy]("POLICY_SAVE_FAILED", "无法保存分流策略。")
	}
	emitResourceDefinition("routing_policy", saved.ID, saved.Revision)
	return success(saved)
}

func (s *PoliciesService) PreviewDeleteRouting(ctx context.Context, request RuleImpactRequest) Result[GroupImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	policy, err := s.routing(ctx, request.ID)
	if err != nil || policy == nil {
		return problem[GroupImpact]("NOT_FOUND", "找不到分流策略。")
	}
	if policy.Revision != request.ExpectedRevision {
		return problem[GroupImpact]("REVISION_CONFLICT", "策略已更改。")
	}
	dependents, err := s.workspace.workspace.ConfigurationDependents(ctx, policy.ID)
	if err != nil {
		return problem[GroupImpact]("RESOURCE_READ_FAILED", "无法读取配置引用。")
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problem[GroupImpact]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return problem[GroupImpact]("INTERNAL_ERROR", "无法生成确认凭据。")
	}
	s.pending = &routingDelete{id: policy.ID, token: id.String(), seq: settings.Revision, expires: time.Now().Add(5 * time.Minute)}
	return success(GroupImpact{Token: id.String(), Dependents: dependents})
}

func (s *PoliciesService) DeleteRouting(ctx context.Context, confirm GroupConfirmation) Result[string] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	request := s.pending
	if request == nil || request.token != confirm.Token || !time.Now().Before(request.expires) {
		return problem[string]("STALE_CONFIRMATION", "请重新预览删除影响。")
	}
	s.pending = nil
	seq, err := s.workspace.workspace.DeleteRoutingPolicy(ctx, request.id, request.seq)
	if err != nil {
		return problem[string]("STALE_CONFIRMATION", "工作区已更改，请重新预览。")
	}
	emitResourceDefinition("routing_policy", request.id, seq)
	return success(seq)
}

func routingConflict(revision string) Result[resources.RoutingPolicy] {
	result := problem[resources.RoutingPolicy]("REVISION_CONFLICT", "策略已更改，请重新读取。")
	result.Error.CurrentRevision = revision
	return result
}

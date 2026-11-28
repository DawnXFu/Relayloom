package desktop

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"relayloom/internal/domain/resources"
)

type DNSDraft struct {
	Policy           resources.DNSPolicy `json:"policy"`
	ExpectedRevision string              `json:"expectedRevision,omitempty"`
}

func (s *PoliciesService) ListDNS(ctx context.Context) Result[[]resources.DNSPolicy] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	items, err := s.workspace.workspace.DNSPolicies(ctx)
	if err != nil {
		return problem[[]resources.DNSPolicy]("POLICY_READ_FAILED", "无法读取 DNS 策略。")
	}
	if items == nil {
		items = []resources.DNSPolicy{}
	}
	return success(items)
}

func (s *PoliciesService) GetDNS(ctx context.Context, request GroupRequest) Result[resources.DNSPolicy] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	policy, err := s.dns(ctx, request.ID)
	if err != nil || policy == nil {
		return problem[resources.DNSPolicy]("NOT_FOUND", "找不到 DNS 策略。")
	}
	return success(*policy)
}

func (s *PoliciesService) dns(ctx context.Context, id string) (*resources.DNSPolicy, error) {
	items, err := s.workspace.workspace.DNSPolicies(ctx)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.ID == id {
			return &item, nil
		}
	}
	return nil, nil
}

func (s *PoliciesService) CreateDNS(ctx context.Context, draft DNSDraft) Result[resources.DNSPolicy] {
	if draft.Policy.ID != "" || draft.ExpectedRevision != "" {
		return problem[resources.DNSPolicy]("INVALID_INPUT", "新 DNS 策略无需提供标识或版本。")
	}
	return s.saveDNS(ctx, draft)
}

func (s *PoliciesService) UpdateDNS(ctx context.Context, draft DNSDraft) Result[resources.DNSPolicy] {
	if !validUUID(draft.Policy.ID) {
		return problem[resources.DNSPolicy]("INVALID_INPUT", "DNS 策略标识无效。")
	}
	return s.saveDNS(ctx, draft)
}

func (s *PoliciesService) CopyDNS(ctx context.Context, request RuleCopyRequest) Result[resources.DNSPolicy] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	prior, err := s.dns(ctx, request.ID)
	if err != nil || prior == nil {
		return problem[resources.DNSPolicy]("NOT_FOUND", "找不到 DNS 策略。")
	}
	if prior.Revision != request.ExpectedRevision {
		return problem[resources.DNSPolicy]("REVISION_CONFLICT", "DNS 策略已更改，请重新读取。")
	}
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problem[resources.DNSPolicy]("RESOURCE_READ_FAILED", "无法读取规则集。")
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return problem[resources.DNSPolicy]("INTERNAL_ERROR", "无法分配 DNS 策略标识。")
	}
	policy := *prior
	policy.ID, policy.Name = id.String(), request.Name
	owned := make(map[string]string)
	graph.Identities[policy.ID] = resources.Identity{Kind: "dns_policy"}
	for key, set := range graph.Sets {
		if set.Owner == prior.ID {
			next, err := uuid.NewRandom()
			if err != nil {
				return problem[resources.DNSPolicy]("INTERNAL_ERROR", "无法分配私有规则集标识。")
			}
			owned[key] = next.String()
		}
	}
	var copies []resources.RuleSet
	for key, next := range owned {
		set := graph.Sets[key]
		set.ID, set.Owner, set.Members = next, policy.ID, slices.Clone(set.Members)
		for i, member := range set.Members {
			if mapped := owned[member.ID]; mapped != "" {
				set.Members[i].ID = mapped
			}
		}
		graph.Identities[next] = resources.Identity{Kind: "rule_set", Owner: policy.ID}
		graph.Sets[next] = set
		copies = append(copies, set)
	}
	for _, set := range copies {
		if code := graph.ValidateSet(set, nil); code != "" {
			return problem[resources.DNSPolicy](code, "无法复制私有规则集。")
		}
	}
	for i := range policy.Matches {
		if mapped := owned[policy.Matches[i].RuleSetID]; mapped != "" {
			policy.Matches[i].RuleSetID = mapped
		}
	}
	for i := range policy.Requirements {
		policy.Requirements[i].ID = "copy-" + policy.Requirements[i].ID
	}
	for i := range policy.Resolvers {
		resolver := &policy.Resolvers[i]
		resolver.ID, resolver.RequirementID = "copy-"+resolver.ID, "copy-"+resolver.RequirementID
		if resolver.BootstrapID != "" {
			resolver.BootstrapID = "copy-" + resolver.BootstrapID
		}
	}
	policy.DefaultResolverID = "copy-" + policy.DefaultResolverID
	for i := range policy.Matches {
		policy.Matches[i].ResolverID = "copy-" + policy.Matches[i].ResolverID
	}
	if err := assignDNSIDs(&policy, nil); err != nil {
		return problem[resources.DNSPolicy]("INTERNAL_ERROR", "无法分配 DNS 副本标识。")
	}
	if code := graph.ValidateDNS(policy, nil); code != "" {
		return problem[resources.DNSPolicy](code, "DNS 策略引用当前无法复制。")
	}
	saved, err := s.workspace.workspace.SaveDNSPolicy(ctx, policy, nil, copies)
	if err != nil {
		return problem[resources.DNSPolicy]("POLICY_SAVE_FAILED", "无法保存 DNS 副本。")
	}
	emitResourceDefinition("dns_policy", saved.ID, saved.Revision)
	return success(saved)
}

func (s *PoliciesService) saveDNS(ctx context.Context, draft DNSDraft) Result[resources.DNSPolicy] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	policy := draft.Policy
	var prior *resources.DNSPolicy
	if policy.ID != "" {
		var err error
		prior, err = s.dns(ctx, policy.ID)
		if err != nil || prior == nil {
			return problem[resources.DNSPolicy]("NOT_FOUND", "找不到 DNS 策略。")
		}
		if prior.Revision != draft.ExpectedRevision {
			return problem[resources.DNSPolicy]("REVISION_CONFLICT", "DNS 策略已更改，请重新读取。")
		}
	} else {
		id, err := uuid.NewRandom()
		if err != nil {
			return problem[resources.DNSPolicy]("INTERNAL_ERROR", "无法分配 DNS 策略标识。")
		}
		policy.ID = id.String()
	}
	if err := assignDNSIDs(&policy, prior); err != nil {
		return problem[resources.DNSPolicy]("INVALID_INPUT", "DNS 解析器或逻辑出口标识无效。")
	}
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problem[resources.DNSPolicy]("RESOURCE_READ_FAILED", "无法读取规则集。")
	}
	if code := graph.ValidateDNS(policy, prior); code != "" {
		return problem[resources.DNSPolicy](code, "请检查解析器、逻辑出口、引导链和域名匹配。")
	}
	saved, err := s.workspace.workspace.SaveDNSPolicy(ctx, policy, prior, nil)
	if err != nil {
		return problem[resources.DNSPolicy]("POLICY_SAVE_FAILED", "无法保存 DNS 策略。")
	}
	emitResourceDefinition("dns_policy", saved.ID, saved.Revision)
	return success(saved)
}

func assignDNSIDs(policy *resources.DNSPolicy, prior *resources.DNSPolicy) error {
	known := make(map[string]string)
	if prior != nil {
		for _, row := range prior.Resolvers {
			known[row.ID] = "resolver"
		}
		for _, row := range prior.Requirements {
			known[row.ID] = "requirement"
		}
	}
	mapping := make(map[string]string)
	allocate := func(value, kind string) (string, error) {
		if known[value] == kind {
			return value, nil
		}
		if value == "" || validUUID(value) || mapping[value] != "" {
			return "", strconv.ErrSyntax
		}
		id, err := uuid.NewRandom()
		if err == nil {
			mapping[value] = id.String()
		}
		return id.String(), err
	}
	for i := range policy.Requirements {
		id, err := allocate(policy.Requirements[i].ID, "requirement")
		if err != nil {
			return err
		}
		policy.Requirements[i].ID = id
	}
	for i := range policy.Resolvers {
		id, err := allocate(policy.Resolvers[i].ID, "resolver")
		if err != nil {
			return err
		}
		policy.Resolvers[i].ID = id
	}
	resolve := func(value string) string {
		if next := mapping[value]; next != "" {
			return next
		}
		return value
	}
	policy.DefaultResolverID = resolve(policy.DefaultResolverID)
	for i := range policy.Resolvers {
		policy.Resolvers[i].BootstrapID = resolve(policy.Resolvers[i].BootstrapID)
		policy.Resolvers[i].RequirementID = resolve(policy.Resolvers[i].RequirementID)
	}
	for i := range policy.Matches {
		policy.Matches[i].ResolverID = resolve(policy.Matches[i].ResolverID)
	}
	return nil
}

type dnsDeletion struct {
	id, token string
	seq       int64
	expires   time.Time
}

func (s *PoliciesService) PreviewDeleteDNS(ctx context.Context, request RuleImpactRequest) Result[GroupImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	policy, err := s.dns(ctx, request.ID)
	if err != nil || policy == nil {
		return problem[GroupImpact]("NOT_FOUND", "找不到 DNS 策略。")
	}
	if policy.Revision != request.ExpectedRevision {
		return problem[GroupImpact]("REVISION_CONFLICT", "DNS 策略已更改。")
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
	token := id.String()
	s.pendingDNS = &dnsDeletion{id: policy.ID, token: token, seq: settings.Revision, expires: time.Now().Add(5 * time.Minute)}
	return success(GroupImpact{Token: token, Dependents: dependents})
}

func (s *PoliciesService) DeleteDNS(ctx context.Context, confirmation GroupConfirmation) Result[string] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.pendingDNS
	if pending == nil || pending.token != confirmation.Token || !time.Now().Before(pending.expires) {
		return problem[string]("STALE_CONFIRMATION", "请重新预览删除影响。")
	}
	s.pendingDNS = nil
	seq, err := s.workspace.workspace.DeleteDNSPolicy(ctx, pending.id, pending.seq)
	if err != nil {
		return problem[string]("STALE_CONFIRMATION", "工作区已更改，请重新预览。")
	}
	emitResourceDefinition("dns_policy", pending.id, seq)
	return success(seq)
}

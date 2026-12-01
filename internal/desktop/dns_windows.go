package desktop

import (
	"context"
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
		return problemKey[[]resources.DNSPolicy]("POLICY_READ_FAILED", "err.dns.policyReadFailed", nil)
	}
	if items == nil {
		items = []resources.DNSPolicy{}
	}
	return success(items)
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
		return problemKey[resources.DNSPolicy]("INVALID_INPUT", "err.dns.invalidInput", nil)
	}
	return s.saveDNS(ctx, draft)
}

func (s *PoliciesService) UpdateDNS(ctx context.Context, draft DNSDraft) Result[resources.DNSPolicy] {
	if !validUUID(draft.Policy.ID) {
		return problemKey[resources.DNSPolicy]("INVALID_INPUT", "err.dns.invalidInput2", nil)
	}
	return s.saveDNS(ctx, draft)
}

func (s *PoliciesService) CopyDNS(ctx context.Context, request RuleCopyRequest) Result[resources.DNSPolicy] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	prior, err := s.dns(ctx, request.ID)
	if err != nil || prior == nil {
		return problemKey[resources.DNSPolicy]("NOT_FOUND", "err.dns.notFound", nil)
	}
	if prior.Revision != request.ExpectedRevision {
		return problemKey[resources.DNSPolicy]("REVISION_CONFLICT", "err.dns.revisionConflict", nil)
	}
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problemKey[resources.DNSPolicy]("RESOURCE_READ_FAILED", "err.dns.resourceReadFailed", nil)
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return problemKey[resources.DNSPolicy]("INTERNAL_ERROR", "err.dns.internalError", nil)
	}
	policy := *prior
	policy.ID, policy.Name = id.String(), request.Name
	// Rule sets are shared library resources: a copied policy keeps pointing at
	// the same sets instead of cloning them.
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
		return problemKey[resources.DNSPolicy]("INTERNAL_ERROR", "err.dns.internalError2", nil)
	}
	if code := graph.ValidateDNS(policy, nil); code != "" {
		return problemKey[resources.DNSPolicy](code, "err.dns.code", nil)
	}
	saved, err := s.workspace.workspace.SaveDNSPolicy(ctx, policy, nil)
	if err != nil {
		return problemKey[resources.DNSPolicy]("POLICY_SAVE_FAILED", "err.dns.policySaveFailed", nil)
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
			return problemKey[resources.DNSPolicy]("NOT_FOUND", "err.dns.notFound2", nil)
		}
		if prior.Revision != draft.ExpectedRevision {
			return problemKey[resources.DNSPolicy]("REVISION_CONFLICT", "err.dns.revisionConflict2", nil)
		}
	} else {
		id, err := uuid.NewRandom()
		if err != nil {
			return problemKey[resources.DNSPolicy]("INTERNAL_ERROR", "err.dns.internalError3", nil)
		}
		policy.ID = id.String()
	}
	if err := assignDNSIDs(&policy, prior); err != nil {
		return problemKey[resources.DNSPolicy]("INVALID_INPUT", "err.dns.invalidInput3", nil)
	}
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problemKey[resources.DNSPolicy]("RESOURCE_READ_FAILED", "err.dns.resourceReadFailed2", nil)
	}
	if code := graph.ValidateDNS(policy, prior); code != "" {
		return problemKey[resources.DNSPolicy](code, "err.dns.code2", nil)
	}
	saved, err := s.workspace.workspace.SaveDNSPolicy(ctx, policy, prior)
	if err != nil {
		return problemKey[resources.DNSPolicy]("POLICY_SAVE_FAILED", "err.dns.policySaveFailed2", nil)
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
		return problemKey[GroupImpact]("NOT_FOUND", "err.dns.notFound3", nil)
	}
	if policy.Revision != request.ExpectedRevision {
		return problemKey[GroupImpact]("REVISION_CONFLICT", "err.dns.revisionConflict3", nil)
	}
	dependents, err := s.workspace.deletionImpact(ctx, policy.ID)
	if err != nil {
		return problemKey[GroupImpact]("RESOURCE_READ_FAILED", "err.dns.resourceReadFailed3", nil)
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[GroupImpact]("WORKSPACE_UNAVAILABLE", "err.dns.workspaceUnavailable", nil)
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return problemKey[GroupImpact]("INTERNAL_ERROR", "err.dns.internalError4", nil)
	}
	token := id.String()
	s.pendingDNS = &dnsDeletion{id: policy.ID, token: token, seq: settings.Revision, expires: time.Now().Add(5 * time.Minute)}
	return success(GroupImpact{Token: token, Dependents: dependencyIDs(dependents.Dependents)})
}

func (s *PoliciesService) DeleteDNS(ctx context.Context, confirmation GroupConfirmation) Result[string] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.pendingDNS
	if pending == nil || pending.token != confirmation.Token || !time.Now().Before(pending.expires) {
		return problemKey[string]("STALE_CONFIRMATION", "err.dns.staleConfirmation", nil)
	}
	s.pendingDNS = nil
	seq, err := s.workspace.workspace.DeleteDNSPolicy(ctx, pending.id, pending.seq)
	if err != nil {
		return problemKey[string]("STALE_CONFIRMATION", "err.dns.staleConfirmation2", nil)
	}
	emitResourceDefinition("dns_policy", pending.id, seq)
	return success(seq)
}

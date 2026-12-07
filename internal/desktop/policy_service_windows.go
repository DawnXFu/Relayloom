package desktop

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/application/packs"
	"relayloom/internal/application/policies"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/platform"
	"relayloom/locales"
)

// policyReads and policyWrites name how the policy transports report a
// repository failure, so every routing-policy, DNS-policy and rule-set call
// answers a missing object, a stale expectation and a broken write alike.
var (
	policyReads  = readFailures{missing: spec("NOT_FOUND", "err.policy.notFound"), failed: spec("POLICY_READ_FAILED", "err.policy.readFailed")}
	policyWrites = writeFailures{stale: spec("REVISION_CONFLICT", "err.policy.revisionConflict"), failed: spec("POLICY_SAVE_FAILED", "err.policy.saveFailed")}
)

type RoutingPolicyDraft struct {
	Definition       resources.RoutingPolicy `json:"definition"`
	ExpectedRevision string                  `json:"expectedRevision"`
}

type DnsPolicyDraft struct {
	Definition       resources.DnsPolicy `json:"definition"`
	ExpectedRevision string              `json:"expectedRevision"`
}

type RuleSetDraft struct {
	Definition       resources.RuleSet `json:"definition"`
	ExpectedRevision string            `json:"expectedRevision"`
}

// RuleSetCategoryRequest moves rule sets into one category; an empty Category
// clears it. It is the only way to change a category, so editing a rule set
// never loses or rewrites its grouping.
type RuleSetCategoryRequest struct {
	RuleSetIDs []string `json:"ruleSetIds"`
	Category   string   `json:"category"`
}

type CopyPolicyRequest struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type PolicyUsageRequest struct {
	Kind string `json:"kind"` // "routing_policy" | "dns_policy"
	ID   string `json:"id"`
}

type PolicyDeleteImpactRequest struct {
	ID               string `json:"id"`
	ExpectedRevision string `json:"expectedRevision"`
}

type PolicyDeleteRequest struct {
	ID               string `json:"id"`
	ExpectedRevision string `json:"expectedRevision"`
	Token            string `json:"token"`
	Confirmed        bool   `json:"confirmed"`
}

type PolicyDeleteImpact struct {
	Revision       string                  `json:"revision"`
	Token          string                  `json:"token"`
	ExpiresAt      string                  `json:"expiresAt"`
	ReferencingIDs []string                `json:"referencingIds"`
	TargetIDs      []string                `json:"targetIds"`
	Usage          []resources.PolicyUsage `json:"usage"`
}

type RuleSetDeleteImpact struct {
	Revision         string   `json:"revision"`
	Token            string   `json:"token"`
	ExpiresAt        string   `json:"expiresAt"`
	RoutingPolicyIDs []string `json:"routingPolicyIds"`
	DnsPolicyIDs     []string `json:"dnsPolicyIds"`
	ConfigurationIDs []string `json:"configurationIds"`
	TargetIDs        []string `json:"targetIds"`
}

type pendingPolicyDelete struct {
	kind     string // "routing_policy" | "dns_policy" | "rule_set"
	id       string
	revision string
	seq      int64
	expires  time.Time
}

type PolicyService struct {
	workspace   *WorkspaceService
	importFiles *FileHandles
	pending     map[string]*pendingPolicyDelete
}

func NewPolicyService(workspace *WorkspaceService) *PolicyService {
	return workspace.policies()
}

func newPolicyService(workspace *WorkspaceService) *PolicyService {
	return &PolicyService{
		workspace:   workspace,
		importFiles: &workspace.files,
		pending:     make(map[string]*pendingPolicyDelete),
	}
}

// maxPendingDeletes bounds how many unconsumed delete-confirmation tokens a
// service may hold. Callers must hold workspace.mu.
const maxPendingDeletes = 16

// storePending records a delete-confirmation token after sweeping expired
// entries and, if the map is still full, evicting the entry that expires
// soonest. This keeps abandoned previews from leaking tokens indefinitely.
func (s *PolicyService) storePending(token string, entry *pendingPolicyDelete) {
	now := time.Now()
	for key, item := range s.pending {
		if !now.Before(item.expires) {
			delete(s.pending, key)
		}
	}
	if len(s.pending) >= maxPendingDeletes {
		var oldestKey string
		var oldest time.Time
		for key, item := range s.pending {
			if oldestKey == "" || item.expires.Before(oldest) {
				oldestKey, oldest = key, item.expires
			}
		}
		if oldestKey != "" {
			delete(s.pending, oldestKey)
		}
	}
	s.pending[token] = entry
}

func (s *PolicyService) ListRoutingPolicies(ctx context.Context) Result[[]resources.RoutingPolicy] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	items, err := s.workspace.workspace.RoutingPolicies(ctx)
	if err != nil {
		return problemKey[[]resources.RoutingPolicy]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	if items == nil {
		items = []resources.RoutingPolicy{}
	}
	return success(items)
}

func (s *PolicyService) GetRoutingPolicy(ctx context.Context, id string) Result[resources.RoutingPolicy] {
	if strings.TrimSpace(id) == "" {
		return problemKey[resources.RoutingPolicy]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	item, problem := policyReads.check(s.workspace.workspace.RoutingPolicy(ctx, id))
	if problem != nil {
		return Result[resources.RoutingPolicy]{Error: problem}
	}
	return success(item)
}

func (s *PolicyService) CreateRoutingPolicy(ctx context.Context, draft RoutingPolicyDraft) Result[resources.RoutingPolicy] {
	if draft.Definition.ID != "" || draft.ExpectedRevision != "" {
		return problemKey[resources.RoutingPolicy]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.saveRoutingPolicy(ctx, draft, true)
}

func (s *PolicyService) UpdateRoutingPolicy(ctx context.Context, draft RoutingPolicyDraft) Result[resources.RoutingPolicy] {
	if !validUUID(draft.Definition.ID) || draft.ExpectedRevision == "" {
		return problemKey[resources.RoutingPolicy]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.saveRoutingPolicy(ctx, draft, false)
}

func (s *PolicyService) saveRoutingPolicy(ctx context.Context, draft RoutingPolicyDraft, create bool) Result[resources.RoutingPolicy] {
	policy := draft.Definition
	policy.Name = strings.TrimSpace(policy.Name)
	var prior *resources.RoutingPolicy
	if create {
		policy.ID = uuid.NewString()
		if policy.Mode == "" {
			policy.Mode = resources.RoutingReplace
		}
		policy.Origin = nil
		policy.SubscriptionRules = nil
		policy.UpstreamOutbounds = nil
		policy.ExplicitUpstream = false
		policy.UpstreamRevision = ""
	} else {
		existing, problem := policyReads.check(s.workspace.workspace.RoutingPolicy(ctx, policy.ID))
		if problem != nil {
			return Result[resources.RoutingPolicy]{Error: problem}
		}
		if existing.Revision != draft.ExpectedRevision {
			res := problemKey[resources.RoutingPolicy]("REVISION_CONFLICT", "err.policy.revisionConflict", nil)
			res.Error.CurrentRevision = existing.Revision
			res.Error.Retryable = true
			return res
		}
		prior = &existing
		policy.UpstreamOutbounds = slices.Clone(existing.UpstreamOutbounds)
		policy.ExplicitUpstream = existing.ExplicitUpstream
		policy.UpstreamRevision = existing.UpstreamRevision
		// Subscription-owned origin and upstream rules are preserved across user edits.
		if existing.Origin != nil {
			originCopy := *existing.Origin
			policy.Origin = &originCopy
			policy.SubscriptionRules = slices.Clone(existing.SubscriptionRules)
		} else {
			policy.Origin = nil
			policy.SubscriptionRules = nil
		}
		policy.NormalizeModeTransition(existing.Mode)
	}
	policy.LocalRules = slices.Clone(policy.LocalRules)
	for i := range policy.LocalRules {
		if policy.LocalRules[i].ID == "" {
			policy.LocalRules[i].ID = uuid.NewString()
		}
	}
	policy.UpdatedAt = timestamp()
	if !create && prior != nil && policy.ConfigID == "" {
		policy.ConfigID = prior.ConfigID
	}
	var ownerCfg *resources.Configuration
	var ownerScope *resources.Scope
	if policy.ConfigID != "" {
		cfg, err := s.workspace.workspace.ConfigurationByID(ctx, policy.ConfigID)
		if err != nil {
			if notFoundError(err) {
				return problemKey[resources.RoutingPolicy]("NOT_FOUND", "err.configurations.notFound", nil)
			}
			return problemKey[resources.RoutingPolicy]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
		}
		ownerCfg = &cfg
		scope, err := s.expandConfigurationScope(ctx, cfg)
		if err != nil {
			return problemKey[resources.RoutingPolicy]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
		}
		ownerScope = &scope
	}
	ruleSets, err := s.ruleSetsMap(ctx)
	if err != nil {
		return problemKey[resources.RoutingPolicy]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	if result := resources.ValidateRoutingPolicy(policy, ruleSets, resources.RoutingPolicyOptions{Previous: prior, Scope: ownerScope}); !result.OK() {
		return validationProblem[resources.RoutingPolicy](result)
	}
	saved, problem := policyWrites.check(s.workspace.workspace.SaveRoutingPolicy(ctx, policy, prior))
	if problem != nil {
		return Result[resources.RoutingPolicy]{Error: problem}
	}
	if create && ownerCfg != nil && ownerCfg.RoutingPolicyRef != saved.ID {
		updatedCfg := *ownerCfg
		updatedCfg.RoutingPolicyRef = saved.ID
		if savedCfg, err := s.workspace.workspace.SaveConfiguration(ctx, updatedCfg, ownerCfg); err == nil {
			emitResourceDefinition("configuration", savedCfg.ID, savedCfg.Revision)
		}
	}
	emitResourceDefinition("routing_policy", saved.ID, saved.Revision)
	s.workspace.recordActivityKey("info", "policy", "activity.policy.routingSavedTitle", "activity.policy.savedDetail", map[string]string{"name": saved.Name})
	return success(saved)
}

func (s *PolicyService) CopyRoutingPolicy(ctx context.Context, request CopyPolicyRequest) Result[resources.RoutingPolicy] {
	name := strings.TrimSpace(request.Name)
	if strings.TrimSpace(request.ID) == "" || !validSourceName(name) {
		return problemKey[resources.RoutingPolicy]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	src, problem := policyReads.check(s.workspace.workspace.RoutingPolicy(ctx, request.ID))
	if problem != nil {
		return Result[resources.RoutingPolicy]{Error: problem}
	}
	var localRules []resources.RoutingRule
	if src.Mode == resources.RoutingReplace {
		localRules = cloneRoutingRules(src.LocalRules)
	} else {
		effective, err := src.EffectiveRules()
		if err != nil {
			var pe *resources.PolicyError
			if errors.As(err, &pe) && pe.Code != "" {
				return validationCodeProblem[resources.RoutingPolicy](pe.Code)
			}
			return validationCodeProblem[resources.RoutingPolicy]("INVALID_CLASSIFICATION")
		}
		localRules = cloneRoutingRules(effective)
	}
	copied := resources.RoutingPolicy{
		ID:         uuid.NewString(),
		Name:       name,
		Mode:       resources.RoutingReplace,
		LocalRules: localRules,
		UpdatedAt:  timestamp(),
	}
	ruleSets, err := s.ruleSetsMap(ctx)
	if err != nil {
		return problemKey[resources.RoutingPolicy]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	if result := resources.ValidateRoutingPolicy(copied, ruleSets, resources.RoutingPolicyOptions{Previous: &src}); !result.OK() {
		return validationProblem[resources.RoutingPolicy](result)
	}
	saved, err := s.workspace.workspace.SaveRoutingPolicy(ctx, copied, nil)
	if err != nil {
		return problemKey[resources.RoutingPolicy]("POLICY_SAVE_FAILED", "err.policy.saveFailed", nil)
	}
	emitResourceDefinition("routing_policy", saved.ID, saved.Revision)
	s.workspace.recordActivityKey("info", "policy", "activity.policy.routingCopiedTitle", "activity.policy.savedDetail", map[string]string{"name": saved.Name})
	return success(saved)
}

func cloneRoutingRules(rules []resources.RoutingRule) []resources.RoutingRule {
	if len(rules) == 0 {
		return nil
	}
	out := make([]resources.RoutingRule, len(rules))
	for i, r := range rules {
		r.RuleSetIDs = slices.Clone(r.RuleSetIDs)
		out[i] = r
	}
	return out
}

func (s *PolicyService) GetRoutingPolicyDeleteImpact(ctx context.Context, request PolicyDeleteImpactRequest) Result[PolicyDeleteImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	item, problem := policyReads.check(s.workspace.workspace.RoutingPolicy(ctx, request.ID))
	if problem != nil {
		return Result[PolicyDeleteImpact]{Error: problem}
	}
	if request.ExpectedRevision != "" && item.Revision != request.ExpectedRevision {
		res := problemKey[PolicyDeleteImpact]("REVISION_CONFLICT", "err.policy.revisionConflict", nil)
		res.Error.CurrentRevision = item.Revision
		res.Error.Retryable = true
		return res
	}
	return s.preparePolicyDeleteImpact(ctx, "routing_policy", item.ID, item.Revision)
}

func (s *PolicyService) DeleteRoutingPolicy(ctx context.Context, request PolicyDeleteRequest) Result[string] {
	return s.executePolicyDelete(ctx, "routing_policy", request)
}

func (s *PolicyService) ListDnsPolicies(ctx context.Context) Result[[]resources.DnsPolicy] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	items, err := s.workspace.workspace.DnsPolicies(ctx)
	if err != nil {
		return problemKey[[]resources.DnsPolicy]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	if items == nil {
		items = []resources.DnsPolicy{}
	}
	return success(items)
}

func (s *PolicyService) GetDnsPolicy(ctx context.Context, id string) Result[resources.DnsPolicy] {
	if strings.TrimSpace(id) == "" {
		return problemKey[resources.DnsPolicy]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	item, problem := policyReads.check(s.workspace.workspace.DnsPolicy(ctx, id))
	if problem != nil {
		return Result[resources.DnsPolicy]{Error: problem}
	}
	return success(item)
}

func (s *PolicyService) CreateDnsPolicy(ctx context.Context, draft DnsPolicyDraft) Result[resources.DnsPolicy] {
	if draft.Definition.ID != "" || draft.ExpectedRevision != "" {
		return problemKey[resources.DnsPolicy]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.saveDnsPolicy(ctx, draft, true)
}

func (s *PolicyService) UpdateDnsPolicy(ctx context.Context, draft DnsPolicyDraft) Result[resources.DnsPolicy] {
	if !validUUID(draft.Definition.ID) || draft.ExpectedRevision == "" {
		return problemKey[resources.DnsPolicy]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.saveDnsPolicy(ctx, draft, false)
}

func (s *PolicyService) saveDnsPolicy(ctx context.Context, draft DnsPolicyDraft, create bool) Result[resources.DnsPolicy] {
	policy := draft.Definition
	policy.Name = strings.TrimSpace(policy.Name)
	var prior *resources.DnsPolicy
	if create {
		policy.ID = uuid.NewString()
		if policy.Mode == "" {
			policy.Mode = resources.DNSLocal
		}
		policy.Origin = nil
		policy.SubscriptionDNS = resources.DNSDefinition{}
	} else {
		existing, problem := policyReads.check(s.workspace.workspace.DnsPolicy(ctx, policy.ID))
		if problem != nil {
			return Result[resources.DnsPolicy]{Error: problem}
		}
		if existing.Revision != draft.ExpectedRevision {
			res := problemKey[resources.DnsPolicy]("REVISION_CONFLICT", "err.policy.revisionConflict", nil)
			res.Error.CurrentRevision = existing.Revision
			res.Error.Retryable = true
			return res
		}
		prior = &existing
		if existing.Origin != nil {
			originCopy := *existing.Origin
			policy.Origin = &originCopy
			policy.SubscriptionDNS = existing.SubscriptionDNS
		} else {
			policy.Origin = nil
			policy.SubscriptionDNS = resources.DNSDefinition{}
		}
	}
	policy.LocalDNS.Resolvers = slices.Clone(policy.LocalDNS.Resolvers)
	idMap := make(map[string]string)
	for i := range policy.LocalDNS.Resolvers {
		if policy.LocalDNS.Resolvers[i].ID == "" {
			idMap[policy.LocalDNS.Resolvers[i].Name] = uuid.NewString()
			policy.LocalDNS.Resolvers[i].ID = idMap[policy.LocalDNS.Resolvers[i].Name]
		}
	}
	policy.UpdatedAt = timestamp()
	if !create && prior != nil && policy.ConfigID == "" {
		policy.ConfigID = prior.ConfigID
	}
	var ownerCfg *resources.Configuration
	var ownerScope *resources.Scope
	if policy.ConfigID != "" {
		cfg, err := s.workspace.workspace.ConfigurationByID(ctx, policy.ConfigID)
		if err != nil {
			if notFoundError(err) {
				return problemKey[resources.DnsPolicy]("NOT_FOUND", "err.configurations.notFound", nil)
			}
			return problemKey[resources.DnsPolicy]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
		}
		ownerCfg = &cfg
		scope, err := s.expandConfigurationScope(ctx, cfg)
		if err != nil {
			return problemKey[resources.DnsPolicy]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
		}
		ownerScope = &scope
	}
	ruleSets, err := s.ruleSetsMap(ctx)
	if err != nil {
		return problemKey[resources.DnsPolicy]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	if result := resources.ValidateDnsPolicy(policy, ruleSets, resources.DnsPolicyOptions{Previous: prior, Scope: ownerScope}); !result.OK() {
		return validationProblem[resources.DnsPolicy](result)
	}
	saved, problem := policyWrites.check(s.workspace.workspace.SaveDnsPolicy(ctx, policy, prior))
	if problem != nil {
		return Result[resources.DnsPolicy]{Error: problem}
	}
	if create && ownerCfg != nil && ownerCfg.DnsPolicyRef != saved.ID {
		updatedCfg := *ownerCfg
		updatedCfg.DnsPolicyRef = saved.ID
		if savedCfg, err := s.workspace.workspace.SaveConfiguration(ctx, updatedCfg, ownerCfg); err == nil {
			emitResourceDefinition("configuration", savedCfg.ID, savedCfg.Revision)
		}
	}
	emitResourceDefinition("dns_policy", saved.ID, saved.Revision)
	s.workspace.recordActivityKey("info", "policy", "activity.policy.dnsSavedTitle", "activity.policy.savedDetail", map[string]string{"name": saved.Name})
	return success(saved)
}

func (s *PolicyService) CopyDnsPolicy(ctx context.Context, request CopyPolicyRequest) Result[resources.DnsPolicy] {
	name := strings.TrimSpace(request.Name)
	if strings.TrimSpace(request.ID) == "" || !validSourceName(name) {
		return problemKey[resources.DnsPolicy]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	src, problem := policyReads.check(s.workspace.workspace.DnsPolicy(ctx, request.ID))
	if problem != nil {
		return Result[resources.DnsPolicy]{Error: problem}
	}
	var localDNS resources.DNSDefinition
	if src.Mode == resources.DNSLocal {
		localDNS = src.LocalDNS
		localDNS.Resolvers = slices.Clone(localDNS.Resolvers)
		localDNS.Matches = slices.Clone(localDNS.Matches)
	} else {
		effective, err := src.EffectiveDNS()
		if err != nil {
			var pe *resources.PolicyError
			if errors.As(err, &pe) && pe.Code != "" {
				return validationCodeProblem[resources.DnsPolicy](pe.Code)
			}
			return validationCodeProblem[resources.DnsPolicy]("INVALID_DNS_RESOLVER")
		}
		localDNS = effective
		localDNS.Resolvers = slices.Clone(localDNS.Resolvers)
		localDNS.Matches = slices.Clone(localDNS.Matches)
	}
	copied := resources.DnsPolicy{
		ID:        uuid.NewString(),
		Name:      name,
		Mode:      resources.DNSLocal,
		LocalDNS:  localDNS,
		UpdatedAt: timestamp(),
	}
	ruleSets, err := s.ruleSetsMap(ctx)
	if err != nil {
		return problemKey[resources.DnsPolicy]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	if result := resources.ValidateDnsPolicy(copied, ruleSets, resources.DnsPolicyOptions{Previous: &src}); !result.OK() {
		return validationProblem[resources.DnsPolicy](result)
	}
	saved, err := s.workspace.workspace.SaveDnsPolicy(ctx, copied, nil)
	if err != nil {
		return problemKey[resources.DnsPolicy]("POLICY_SAVE_FAILED", "err.policy.saveFailed", nil)
	}
	emitResourceDefinition("dns_policy", saved.ID, saved.Revision)
	s.workspace.recordActivityKey("info", "policy", "activity.policy.dnsCopiedTitle", "activity.policy.savedDetail", map[string]string{"name": saved.Name})
	return success(saved)
}

func (s *PolicyService) GetDnsPolicyDeleteImpact(ctx context.Context, request PolicyDeleteImpactRequest) Result[PolicyDeleteImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	item, problem := policyReads.check(s.workspace.workspace.DnsPolicy(ctx, request.ID))
	if problem != nil {
		return Result[PolicyDeleteImpact]{Error: problem}
	}
	if request.ExpectedRevision != "" && item.Revision != request.ExpectedRevision {
		res := problemKey[PolicyDeleteImpact]("REVISION_CONFLICT", "err.policy.revisionConflict", nil)
		res.Error.CurrentRevision = item.Revision
		res.Error.Retryable = true
		return res
	}
	return s.preparePolicyDeleteImpact(ctx, "dns_policy", item.ID, item.Revision)
}

func (s *PolicyService) DeleteDnsPolicy(ctx context.Context, request PolicyDeleteRequest) Result[string] {
	return s.executePolicyDelete(ctx, "dns_policy", request)
}

func (s *PolicyService) GetPolicyUsage(ctx context.Context, request PolicyUsageRequest) Result[[]resources.PolicyUsage] {
	if (request.Kind != "routing_policy" && request.Kind != "dns_policy") || strings.TrimSpace(request.ID) == "" {
		return problemKey[[]resources.PolicyUsage]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	usage, err := s.computePolicyUsage(ctx, request.Kind, request.ID)
	if err != nil {
		return problemKey[[]resources.PolicyUsage]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	return success(usage)
}

func (s *PolicyService) ListRuleSets(ctx context.Context) Result[[]resources.RuleSet] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	items, err := s.workspace.workspace.RuleSets(ctx)
	if err != nil {
		return problemKey[[]resources.RuleSet]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	if items == nil {
		items = []resources.RuleSet{}
	}
	return success(items)
}

func (s *PolicyService) ReorderRuleSets(ctx context.Context, request ReorderRequest) Result[[]resources.RuleSet] {
	if len(request.IDs) == 0 {
		return problemKey[[]resources.RuleSet]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	items, err := s.workspace.workspace.RuleSets(ctx)
	if err != nil {
		return problemKey[[]resources.RuleSet]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	byID := make(map[string]resources.RuleSet, len(items))
	allIDs := make([]string, 0, len(items))
	for _, item := range items {
		byID[item.ID] = item
		allIDs = append(allIDs, item.ID)
	}
	var expectedCategory string
	for i, id := range request.IDs {
		item, ok := byID[id]
		if !ok {
			return problemKey[[]resources.RuleSet]("NOT_FOUND", "err.policy.notFound", nil)
		}
		cat := strings.TrimSpace(item.Category)
		if i == 0 {
			expectedCategory = cat
		} else if cat != expectedCategory {
			return problemKey[[]resources.RuleSet]("INVALID_INPUT", "err.policy.invalidInput", nil)
		}
	}
	if err := s.workspace.workspace.ReorderDisplaySubset(ctx, "rule_set", allIDs, request.IDs); err != nil {
		return problemKey[[]resources.RuleSet]("POLICY_SAVE_FAILED", "err.policy.saveFailed", nil)
	}
	updated, err := s.workspace.workspace.RuleSets(ctx)
	if err != nil {
		return problemKey[[]resources.RuleSet]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	if updated == nil {
		updated = []resources.RuleSet{}
	}
	return success(updated)
}

func (s *PolicyService) GetRuleSet(ctx context.Context, id string) Result[resources.RuleSet] {
	if strings.TrimSpace(id) == "" {
		return problemKey[resources.RuleSet]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	item, problem := policyReads.check(s.workspace.workspace.RuleSetByID(ctx, id))
	if problem != nil {
		return Result[resources.RuleSet]{Error: problem}
	}
	return success(item)
}

func (s *PolicyService) CreateRuleSet(ctx context.Context, draft RuleSetDraft) Result[resources.RuleSet] {
	if draft.Definition.ID != "" || draft.ExpectedRevision != "" {
		return problemKey[resources.RuleSet]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	set := draft.Definition
	set.ID = uuid.NewString()
	set.Name = strings.TrimSpace(set.Name)
	set.Category = strings.TrimSpace(set.Category)
	if result := resources.ValidateRuleSet(set); !result.OK() {
		return validationProblem[resources.RuleSet](result)
	}
	saved, err := s.workspace.workspace.SaveRuleSet(ctx, set, nil)
	if err != nil {
		return problemKey[resources.RuleSet]("POLICY_SAVE_FAILED", "err.policy.saveFailed", nil)
	}
	emitResourceDefinition("rule_set", saved.ID, saved.Revision)
	s.workspace.recordActivityKey("info", "policy", "activity.policy.ruleSetSavedTitle", "activity.policy.savedDetail", map[string]string{"name": saved.Name})
	return success(saved)
}

func (s *PolicyService) UpdateRuleSet(ctx context.Context, draft RuleSetDraft) Result[resources.RuleSet] {
	if !validUUID(draft.Definition.ID) || draft.ExpectedRevision == "" {
		return problemKey[resources.RuleSet]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	prior, problem := policyReads.check(s.workspace.workspace.RuleSetByID(ctx, draft.Definition.ID))
	if problem != nil {
		return Result[resources.RuleSet]{Error: problem}
	}
	if prior.Revision != draft.ExpectedRevision {
		res := problemKey[resources.RuleSet]("REVISION_CONFLICT", "err.policy.revisionConflict", nil)
		res.Error.CurrentRevision = prior.Revision
		res.Error.Retryable = true
		return res
	}
	set := draft.Definition
	set.Name = strings.TrimSpace(set.Name)
	// The editor does not round-trip BuiltinKey; keep the original catalog
	// identity so preset matching survives renames and locale changes.
	if set.BuiltinKey == "" {
		set.BuiltinKey = prior.BuiltinKey
	}
	set.Category = prior.Category
	if result := resources.ValidateRuleSet(set); !result.OK() {
		return validationProblem[resources.RuleSet](result)
	}
	saved, problem := policyWrites.check(s.workspace.workspace.SaveRuleSet(ctx, set, &prior))
	if problem != nil {
		return Result[resources.RuleSet]{Error: problem}
	}
	emitResourceDefinition("rule_set", saved.ID, saved.Revision)
	s.workspace.recordActivityKey("info", "policy", "activity.policy.ruleSetSavedTitle", "activity.policy.savedDetail", map[string]string{"name": saved.Name})
	return success(saved)
}

func (s *PolicyService) CopyRuleSet(ctx context.Context, request CopyPolicyRequest) Result[resources.RuleSet] {
	name := strings.TrimSpace(request.Name)
	if strings.TrimSpace(request.ID) == "" || !validSourceName(name) {
		return problemKey[resources.RuleSet]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	src, problem := policyReads.check(s.workspace.workspace.RuleSetByID(ctx, request.ID))
	if problem != nil {
		return Result[resources.RuleSet]{Error: problem}
	}
	copied := src
	copied.ID = uuid.NewString()
	copied.Name = name
	copied.Revision = ""
	copied.BuiltinKey = ""
	copied.Atoms = slices.Clone(src.Atoms)
	if result := resources.ValidateRuleSet(copied); !result.OK() {
		return validationProblem[resources.RuleSet](result)
	}
	saved, err := s.workspace.workspace.SaveRuleSet(ctx, copied, nil)
	if err != nil {
		return problemKey[resources.RuleSet]("POLICY_SAVE_FAILED", "err.policy.saveFailed", nil)
	}
	emitResourceDefinition("rule_set", saved.ID, saved.Revision)
	s.workspace.recordActivityKey("info", "policy", "activity.policy.ruleSetCopiedTitle", "activity.policy.savedDetail", map[string]string{"name": saved.Name})
	return success(saved)
}

// SetRuleSetCategory assigns a category to every listed rule set and returns
// the number of sets that changed.
func (s *PolicyService) SetRuleSetCategory(ctx context.Context, request RuleSetCategoryRequest) Result[int] {
	category := strings.TrimSpace(request.Category)
	if len(request.RuleSetIDs) == 0 || len(request.RuleSetIDs) > 10000 || len(category) > resources.MaxRuleSetCategoryBytes ||
		(category != "" && strings.ContainsAny(category, "\r\n\x00")) {
		return problemKey[int]("INVALID_INPUT", "err.policy.invalidInput", nil)
	}
	for _, id := range request.RuleSetIDs {
		if !validUUID(id) {
			return problemKey[int]("INVALID_INPUT", "err.policy.invalidInput", nil)
		}
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	changed := 0
	for _, id := range request.RuleSetIDs {
		prior, problem := policyReads.check(s.workspace.workspace.RuleSetByID(ctx, id))
		if problem != nil {
			return Result[int]{Error: problem}
		}
		if prior.Category == category {
			continue
		}
		next := prior
		next.Category = category
		if result := resources.ValidateRuleSet(next); !result.OK() {
			return validationProblem[int](result)
		}
		saved, problem := policyWrites.check(s.workspace.workspace.SaveRuleSet(ctx, next, &prior))
		if problem != nil {
			return Result[int]{Error: problem}
		}
		emitResourceDefinition("rule_set", saved.ID, saved.Revision)
		changed++
	}
	return success(changed)
}

func (s *PolicyService) GetRuleSetDeleteImpact(ctx context.Context, request PolicyDeleteImpactRequest) Result[RuleSetDeleteImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	set, problem := policyReads.check(s.workspace.workspace.RuleSetByID(ctx, request.ID))
	if problem != nil {
		return Result[RuleSetDeleteImpact]{Error: problem}
	}
	if request.ExpectedRevision != "" && set.Revision != request.ExpectedRevision {
		res := problemKey[RuleSetDeleteImpact]("REVISION_CONFLICT", "err.policy.revisionConflict", nil)
		res.Error.CurrentRevision = set.Revision
		res.Error.Retryable = true
		return res
	}
	routingIDs, dnsIDs, referenceErr := s.policyUseCase().RuleSetReferences(ctx, set.ID)
	if referenceErr != nil {
		return problemKey[RuleSetDeleteImpact]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	configs, err := s.workspace.workspace.Configurations(ctx)
	if err != nil {
		return problemKey[RuleSetDeleteImpact]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	impact := RuleSetDeleteImpact{
		Revision:         set.Revision,
		RoutingPolicyIDs: []string{},
		DnsPolicyIDs:     []string{},
		ConfigurationIDs: []string{},
		TargetIDs:        []string{},
	}
	if routingIDs != nil {
		impact.RoutingPolicyIDs = routingIDs
	}
	if dnsIDs != nil {
		impact.DnsPolicyIDs = dnsIDs
	}
	rpMap := make(map[string]bool)
	for _, id := range impact.RoutingPolicyIDs {
		rpMap[id] = true
	}
	dpMap := make(map[string]bool)
	for _, id := range impact.DnsPolicyIDs {
		dpMap[id] = true
	}
	for _, cfg := range configs {
		if rpMap[cfg.RoutingPolicyRef] || dpMap[cfg.DnsPolicyRef] {
			impact.ConfigurationIDs = append(impact.ConfigurationIDs, cfg.ID)
			for _, tgt := range cfg.Targets {
				if tgt.Format != "uri_base64" {
					impact.TargetIDs = append(impact.TargetIDs, tgt.ID)
				}
			}
		}
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[RuleSetDeleteImpact]("WORKSPACE_UNAVAILABLE", "err.configurations.workspaceUnavailable", nil)
	}
	token := uuid.NewString()
	expires := time.Now().Add(5 * time.Minute)
	impact.Token = token
	impact.ExpiresAt = expires.UTC().Format(time.RFC3339)
	s.storePending(token, &pendingPolicyDelete{
		kind:     "rule_set",
		id:       set.ID,
		revision: set.Revision,
		seq:      settings.Revision,
		expires:  expires,
	})
	return success(impact)
}

func (s *PolicyService) DeleteRuleSet(ctx context.Context, request PolicyDeleteRequest) Result[string] {
	return s.executePolicyDelete(ctx, "rule_set", request)
}

func (s *PolicyService) ListBuiltinPacks() Result[[]resources.RulePack] {
	return success(localizedBuiltinPacks())
}

func (s *PolicyService) ListBuiltinDnsPacks() Result[[]resources.DnsPack] {
	return success(localizedBuiltinDnsPacks())
}

func (s *PolicyService) PickImportPackFile() Result[PickedImportFile] {
	path, err := application.Get().Dialog.OpenFile().CanChooseFiles(true).CanChooseDirectories(false).
		AddFilter(locales.T("dialog.importPack", nil), "*.rlp;*.rlpack.json;*.json").PromptForSingleSelection()
	if err != nil {
		return problemKey[PickedImportFile]("FILE_DIALOG_FAILED", "err.packs.fileDialogFailed", nil)
	}
	if path == "" {
		return success(PickedImportFile{Cancelled: true})
	}
	handle, err := s.importFiles.AddSelection(path, "rule-pack-import")
	if err != nil {
		return problemKey[PickedImportFile]("FILE_INPUT_INVALID", "err.packs.fileInputInvalid", nil)
	}
	return success(PickedImportFile{Handle: handle})
}

func (s *PolicyService) PreviewImportPackFile(handle string) Result[RulePackPreview] {
	data, err := s.importFiles.Consume(handle, "rule-pack-import")
	if err != nil {
		return problemKey[RulePackPreview]("FILE_INPUT_INVALID", "err.packs.fileInputInvalid", nil)
	}
	return s.PreviewImportPackJSON(string(data))
}

func (s *PolicyService) PreviewImportPackJSON(raw string) Result[RulePackPreview] {
	return previewPackJSON(s.workspace, raw)
}

func (s *PolicyService) ImportRulePack(ctx context.Context, request RulePackCommitRequest) Result[RulePackCommitResult] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	result, failure := packUseCase(s.workspace).Import(ctx, packs.CommitRequest{
		BuiltinPackID: request.BuiltinPackID, Pack: request.Pack,
		SelectedSetKeys: request.SelectedSetKeys, DuplicateMode: request.DuplicateMode,
	})
	if failure != nil {
		return packProblem[RulePackCommitResult](failure)
	}
	for _, id := range result.SetIDs {
		emitResourceDefinition("rule_set", id, "")
	}
	if len(result.SetIDs) > 0 {
		s.workspace.recordActivityKey("info", "policy", "activity.policy.packImportedTitle", "activity.policy.packImportedDetail", map[string]string{"count": strconv.Itoa(len(result.SetIDs))})
	}
	return success(RulePackCommitResult{SetIDs: result.SetIDs, DuplicateNames: result.DuplicateNames})
}

func (s *PolicyService) ExportRulePack(ctx context.Context, request RulePackExportRequest) Result[RulePackExport] {
	s.workspace.mu.Lock()
	data, packID, failure := packUseCase(s.workspace).Export(ctx, packs.ExportRequest{
		RuleSetIDs: request.RuleSetIDs, Meta: request.PackMeta,
	}, locales.T("pack.exportName", nil), locales.T("pack.exportDescription", nil))
	s.workspace.mu.Unlock()
	if failure != nil {
		return packProblem[RulePackExport](failure)
	}
	if application.Get() == nil {
		return success(RulePackExport{JSON: string(data)})
	}
	name := strings.TrimSpace(packID) + resources.RulePackFileExtension
	path, err := application.Get().Dialog.SaveFile().SetFilename(name).
		AddFilter(locales.T("dialog.exportPack", nil), "*.rlp").PromptForSingleSelection()
	if err != nil {
		return problemKey[RulePackExport]("FILE_DIALOG_FAILED", "err.packs.exportDialogFailed", nil)
	}
	if path == "" {
		return success(RulePackExport{Cancelled: true})
	}
	lowerPath := strings.ToLower(path)
	if !strings.HasSuffix(lowerPath, resources.RulePackFileExtension) && !strings.HasSuffix(lowerPath, ".json") {
		path += resources.RulePackFileExtension
	}
	if err := platform.WriteFileRestricted(path, data); err != nil {
		return problemKey[RulePackExport]("EXPORT_FAILED", "err.packs.exportWriteFailed", nil)
	}
	return success(RulePackExport{})
}

func (s *PolicyService) ruleSetsMap(ctx context.Context) (map[string]resources.RuleSet, error) {
	items, err := s.workspace.workspace.RuleSets(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]resources.RuleSet, len(items))
	for _, item := range items {
		out[item.ID] = item
	}
	return out, nil
}

func (s *PolicyService) preparePolicyDeleteImpact(ctx context.Context, kind, id, revision string) Result[PolicyDeleteImpact] {
	usage, err := s.computePolicyUsage(ctx, kind, id)
	if err != nil {
		return problemKey[PolicyDeleteImpact]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	configs, err := s.workspace.workspace.Configurations(ctx)
	if err != nil {
		return problemKey[PolicyDeleteImpact]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	refIDs, targetIDs := policies.DeleteTargets(usage, configs)
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[PolicyDeleteImpact]("WORKSPACE_UNAVAILABLE", "err.configurations.workspaceUnavailable", nil)
	}
	token := uuid.NewString()
	expires := time.Now().Add(5 * time.Minute)
	s.storePending(token, &pendingPolicyDelete{
		kind:     kind,
		id:       id,
		revision: revision,
		seq:      settings.Revision,
		expires:  expires,
	})
	return success(PolicyDeleteImpact{
		Revision:       revision,
		Token:          token,
		ExpiresAt:      expires.UTC().Format(time.RFC3339),
		ReferencingIDs: refIDs,
		TargetIDs:      targetIDs,
		Usage:          usage,
	})
}

func (s *PolicyService) executePolicyDelete(ctx context.Context, kind string, request PolicyDeleteRequest) Result[string] {
	if !request.Confirmed || request.ExpectedRevision == "" || request.Token == "" {
		return problemKey[string]("CONFIRMATION_REQUIRED", "err.configurations.confirmationRequired", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.pending[request.Token]
	delete(s.pending, request.Token)
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[string]("WORKSPACE_UNAVAILABLE", "err.configurations.workspaceUnavailable", nil)
	}
	if pending == nil || pending.kind != kind || pending.id != request.ID ||
		pending.seq != settings.Revision || !time.Now().Before(pending.expires) {
		return problemKey[string]("CONFIRMATION_EXPIRED", "err.policy.confirmationExpired", nil)
	}
	expectedSeq := settings.Revision
	var currentRev string
	var ownerConfigID string
	switch kind {
	case "routing_policy":
		item, problem := policyReads.check(s.workspace.workspace.RoutingPolicy(ctx, request.ID))
		if problem != nil {
			return Result[string]{Error: problem}
		}
		currentRev = item.Revision
		ownerConfigID = item.ConfigID
	case "dns_policy":
		item, problem := policyReads.check(s.workspace.workspace.DnsPolicy(ctx, request.ID))
		if problem != nil {
			return Result[string]{Error: problem}
		}
		currentRev = item.Revision
		ownerConfigID = item.ConfigID
	case "rule_set":
		item, problem := policyReads.check(s.workspace.workspace.RuleSetByID(ctx, request.ID))
		if problem != nil {
			return Result[string]{Error: problem}
		}
		currentRev = item.Revision
	}
	if currentRev != request.ExpectedRevision || currentRev != pending.revision {
		res := problemKey[string]("REVISION_CONFLICT", "err.policy.revisionConflict", nil)
		res.Error.CurrentRevision = currentRev
		res.Error.Retryable = true
		return res
	}
	var seq string
	switch kind {
	case "routing_policy":
		seq, err = s.workspace.workspace.DeleteRoutingPolicy(ctx, request.ID, expectedSeq)
	case "dns_policy":
		seq, err = s.workspace.workspace.DeleteDnsPolicy(ctx, request.ID, expectedSeq)
	case "rule_set":
		seq, err = s.workspace.workspace.DeleteRuleSet(ctx, request.ID, expectedSeq)
	}
	if err != nil {
		return problemKey[string]("POLICY_DELETE_FAILED", "err.policy.deleteFailed", nil)
	}
	if ownerConfigID != "" {
		if cfg, readErr := s.workspace.workspace.ConfigurationByID(ctx, ownerConfigID); readErr == nil {
			updated := cfg
			changed := false
			if kind == "routing_policy" && updated.RoutingPolicyRef == request.ID {
				updated.RoutingPolicyRef = ""
				changed = true
			} else if kind == "dns_policy" && updated.DnsPolicyRef == request.ID {
				updated.DnsPolicyRef = ""
				changed = true
			}
			if changed {
				if savedCfg, saveErr := s.workspace.workspace.SaveConfiguration(ctx, updated, &cfg); saveErr == nil {
					emitResourceDefinition("configuration", savedCfg.ID, savedCfg.Revision)
				}
			}
		}
	}
	emitResourceDefinition(kind, request.ID, seq)
	s.workspace.recordActivityKey("info", "policy", "activity.policy.deletedTitle", "activity.policy.deletedDetail", map[string]string{"kind": kind, "id": request.ID})
	return success(seq)
}

func (s *PolicyService) expandConfigurationScope(ctx context.Context, cfg resources.Configuration) (resources.Scope, error) {
	if cfg.Snapshot != nil {
		return resources.ExpandScope(cfg.Snapshot.Catalog(), cfg), nil
	}
	catalog, err := s.workspace.workspace.WorkspaceCatalog(ctx)
	if err != nil {
		return resources.Scope{}, err
	}
	return resources.ExpandScope(catalog, cfg), nil
}

func (s *PolicyService) policyUseCase() *policies.Service {
	return policies.NewService(policyRepoPort{workspace: s.workspace.workspace}, uuid.NewString)
}

func (s *PolicyService) computePolicyUsage(ctx context.Context, kind, id string) ([]resources.PolicyUsage, error) {
	rows, failureErr := s.policyUseCase().Usage(ctx, kind, id)
	if failureErr != nil {
		return nil, errors.New(failureErr.Code)
	}
	return rows, nil
}

func routingPolicyUsesRuleSet(rp resources.RoutingPolicy, setID string) bool {
	return policies.RoutingUsesRuleSet(rp, setID)
}

func dnsPolicyUsesRuleSet(dp resources.DnsPolicy, setID string) bool {
	return policies.DnsUsesRuleSet(dp, setID)
}

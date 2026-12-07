package policies

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"relayloom/internal/domain/resources"
)

// RoutingSave is a stored routing policy plus the owning configuration the
// create path re-pointed, when that write succeeded.
type RoutingSave struct {
	Policy             resources.RoutingPolicy
	OwnerConfiguration *resources.Configuration
}

// DnsSave is a stored DNS policy plus the owning configuration the create path
// re-pointed, when that write succeeded.
type DnsSave struct {
	Policy             resources.DnsPolicy
	OwnerConfiguration *resources.Configuration
}

// PolicyDeletePlan is the revision and blast radius of one policy delete,
// before the transport mints its confirmation token.
type PolicyDeletePlan struct {
	Revision       string
	ReferencingIDs []string
	TargetIDs      []string
	Usage          []resources.PolicyUsage
}

// RuleSetDeletePlan is the revision and blast radius of one rule-set delete.
type RuleSetDeletePlan struct {
	Revision         string
	RoutingPolicyIDs []string
	DnsPolicyIDs     []string
	ConfigurationIDs []string
	TargetIDs        []string
}

// PolicyDeleteResult is one executed delete plus the owner configuration whose
// reference was cleared, when that write succeeded.
type PolicyDeleteResult struct {
	Sequence           string
	OwnerConfiguration *resources.Configuration
}

func updatedAt() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (s *Service) ruleSetMap(ctx context.Context) (map[string]resources.RuleSet, error) {
	items, err := s.repos.RuleSets(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]resources.RuleSet, len(items))
	for _, item := range items {
		out[item.ID] = item
	}
	return out, nil
}

func (s *Service) ownerScope(ctx context.Context, cfg resources.Configuration) (resources.Scope, error) {
	if cfg.Snapshot != nil {
		return resources.ExpandScope(cfg.Snapshot.Catalog(), cfg), nil
	}
	catalog, err := s.repos.WorkspaceCatalog(ctx)
	if err != nil {
		return resources.Scope{}, err
	}
	return resources.ExpandScope(catalog, cfg), nil
}

// SaveRoutingPolicy creates or updates one routing policy. A create resets
// subscription ownership; an update preserves origin, upstream rules and
// upstream outbounds while normalizing the mode transition.
func (s *Service) SaveRoutingPolicy(ctx context.Context, definition resources.RoutingPolicy, expectedRevision string, create bool) (RoutingSave, *Error) {
	policy := definition
	policy.Name = strings.TrimSpace(policy.Name)
	var prior *resources.RoutingPolicy
	if create {
		policy.ID = s.newID()
		if policy.Mode == "" {
			policy.Mode = resources.RoutingReplace
		}
		policy.Origin = nil
		policy.SubscriptionRules = nil
		policy.UpstreamOutbounds = nil
		policy.ExplicitUpstream = false
		policy.UpstreamRevision = ""
	} else {
		existing, err := s.repos.RoutingPolicy(ctx, policy.ID)
		switch {
		case errors.Is(err, ErrNotFound):
			return RoutingSave{}, failure(CodeNotFound)
		case err != nil:
			return RoutingSave{}, failure(CodeReadFailed)
		}
		if existing.Revision != expectedRevision {
			return RoutingSave{}, Conflict(existing.Revision)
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
			policy.LocalRules[i].ID = s.newID()
		}
	}
	policy.UpdatedAt = updatedAt()
	if !create && prior != nil && policy.ConfigID == "" {
		policy.ConfigID = prior.ConfigID
	}
	var ownerCfg *resources.Configuration
	var ownerScope *resources.Scope
	if policy.ConfigID != "" {
		cfg, err := s.repos.ConfigurationByID(ctx, policy.ConfigID)
		switch {
		case errors.Is(err, ErrNotFound):
			return RoutingSave{}, failure(CodeOwnerNotFound)
		case err != nil:
			return RoutingSave{}, failure(CodeReadFailed)
		}
		ownerCfg = &cfg
		scope, err := s.ownerScope(ctx, cfg)
		if err != nil {
			return RoutingSave{}, failure(CodeReadFailed)
		}
		ownerScope = &scope
	}
	ruleSets, err := s.ruleSetMap(ctx)
	if err != nil {
		return RoutingSave{}, failure(CodeReadFailed)
	}
	if result := resources.ValidateRoutingPolicy(policy, ruleSets, resources.RoutingPolicyOptions{Previous: prior, Scope: ownerScope}); !result.OK() {
		return RoutingSave{}, Validation(result)
	}
	saved, err := s.repos.SaveRoutingPolicy(ctx, policy, prior)
	if err != nil {
		if errors.Is(err, ErrRevisionConflict) {
			return RoutingSave{}, failure(CodeRevisionConflict)
		}
		return RoutingSave{}, failure(CodeSaveFailed)
	}
	var ownerSaved *resources.Configuration
	if create && ownerCfg != nil && ownerCfg.RoutingPolicyRef != saved.ID {
		updated := *ownerCfg
		updated.RoutingPolicyRef = saved.ID
		if stored, err := s.repos.SaveConfiguration(ctx, updated, ownerCfg); err == nil {
			ownerSaved = &stored
		}
	}
	return RoutingSave{Policy: saved, OwnerConfiguration: ownerSaved}, nil
}

// SaveDnsPolicy creates or updates one DNS policy. A create resets subscription
// ownership; an update preserves it while keeping the stored resolver identity.
func (s *Service) SaveDnsPolicy(ctx context.Context, definition resources.DnsPolicy, expectedRevision string, create bool) (DnsSave, *Error) {
	policy := definition
	policy.Name = strings.TrimSpace(policy.Name)
	var prior *resources.DnsPolicy
	if create {
		policy.ID = s.newID()
		if policy.Mode == "" {
			policy.Mode = resources.DNSLocal
		}
		policy.Origin = nil
		policy.SubscriptionDNS = resources.DNSDefinition{}
	} else {
		existing, err := s.repos.DnsPolicy(ctx, policy.ID)
		switch {
		case errors.Is(err, ErrNotFound):
			return DnsSave{}, failure(CodeNotFound)
		case err != nil:
			return DnsSave{}, failure(CodeReadFailed)
		}
		if existing.Revision != expectedRevision {
			return DnsSave{}, Conflict(existing.Revision)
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
			idMap[policy.LocalDNS.Resolvers[i].Name] = s.newID()
			policy.LocalDNS.Resolvers[i].ID = idMap[policy.LocalDNS.Resolvers[i].Name]
		}
	}
	policy.UpdatedAt = updatedAt()
	if !create && prior != nil && policy.ConfigID == "" {
		policy.ConfigID = prior.ConfigID
	}
	var ownerCfg *resources.Configuration
	var ownerScope *resources.Scope
	if policy.ConfigID != "" {
		cfg, err := s.repos.ConfigurationByID(ctx, policy.ConfigID)
		switch {
		case errors.Is(err, ErrNotFound):
			return DnsSave{}, failure(CodeOwnerNotFound)
		case err != nil:
			return DnsSave{}, failure(CodeReadFailed)
		}
		ownerCfg = &cfg
		scope, err := s.ownerScope(ctx, cfg)
		if err != nil {
			return DnsSave{}, failure(CodeReadFailed)
		}
		ownerScope = &scope
	}
	ruleSets, err := s.ruleSetMap(ctx)
	if err != nil {
		return DnsSave{}, failure(CodeReadFailed)
	}
	if result := resources.ValidateDnsPolicy(policy, ruleSets, resources.DnsPolicyOptions{Previous: prior, Scope: ownerScope}); !result.OK() {
		return DnsSave{}, Validation(result)
	}
	saved, err := s.repos.SaveDnsPolicy(ctx, policy, prior)
	if err != nil {
		if errors.Is(err, ErrRevisionConflict) {
			return DnsSave{}, failure(CodeRevisionConflict)
		}
		return DnsSave{}, failure(CodeSaveFailed)
	}
	var ownerSaved *resources.Configuration
	if create && ownerCfg != nil && ownerCfg.DnsPolicyRef != saved.ID {
		updated := *ownerCfg
		updated.DnsPolicyRef = saved.ID
		if stored, err := s.repos.SaveConfiguration(ctx, updated, ownerCfg); err == nil {
			ownerSaved = &stored
		}
	}
	return DnsSave{Policy: saved, OwnerConfiguration: ownerSaved}, nil
}

// SaveRuleSet creates or updates one rule set. An update keeps the stored
// builtin catalog identity and category; creation trims both name and category.
func (s *Service) SaveRuleSet(ctx context.Context, definition resources.RuleSet, expectedRevision string, create bool) (resources.RuleSet, *Error) {
	set := definition
	if create {
		set.ID = s.newID()
		set.Name = strings.TrimSpace(set.Name)
		set.Category = strings.TrimSpace(set.Category)
		if result := resources.ValidateRuleSet(set); !result.OK() {
			return resources.RuleSet{}, Validation(result)
		}
		saved, err := s.repos.SaveRuleSet(ctx, set, nil)
		if err != nil {
			return resources.RuleSet{}, failure(CodeSaveFailed)
		}
		return saved, nil
	}
	prior, err := s.repos.RuleSetByID(ctx, set.ID)
	switch {
	case errors.Is(err, ErrNotFound):
		return resources.RuleSet{}, failure(CodeNotFound)
	case err != nil:
		return resources.RuleSet{}, failure(CodeReadFailed)
	}
	if prior.Revision != expectedRevision {
		return resources.RuleSet{}, Conflict(prior.Revision)
	}
	set.Name = strings.TrimSpace(set.Name)
	// The editor does not round-trip BuiltinKey; keep the original catalog
	// identity so preset matching survives renames and locale changes.
	if set.BuiltinKey == "" {
		set.BuiltinKey = prior.BuiltinKey
	}
	set.Category = prior.Category
	if result := resources.ValidateRuleSet(set); !result.OK() {
		return resources.RuleSet{}, Validation(result)
	}
	saved, err := s.repos.SaveRuleSet(ctx, set, &prior)
	if err != nil {
		if errors.Is(err, ErrRevisionConflict) {
			return resources.RuleSet{}, failure(CodeRevisionConflict)
		}
		return resources.RuleSet{}, failure(CodeSaveFailed)
	}
	return saved, nil
}

// SetRuleSetCategory assigns a category to every listed rule set and returns the
// sets that actually changed, in request order. Each set is committed on its own,
// so a refusal part way through the batch keeps the sets written before it and
// still reports them together with the failure: the caller must announce those
// sets even though the call fails, or the stored change stays invisible until
// the next read.
func (s *Service) SetRuleSetCategory(ctx context.Context, ids []string, category string) ([]resources.RuleSet, *Error) {
	saved := make([]resources.RuleSet, 0, len(ids))
	for _, id := range ids {
		prior, err := s.repos.RuleSetByID(ctx, id)
		switch {
		case errors.Is(err, ErrNotFound):
			return saved, failure(CodeNotFound)
		case err != nil:
			return saved, failure(CodeReadFailed)
		}
		if prior.Category == category {
			continue
		}
		next := prior
		next.Category = category
		if result := resources.ValidateRuleSet(next); !result.OK() {
			return saved, Validation(result)
		}
		stored, err := s.repos.SaveRuleSet(ctx, next, &prior)
		if err != nil {
			if errors.Is(err, ErrRevisionConflict) {
				return saved, failure(CodeRevisionConflict)
			}
			return saved, failure(CodeSaveFailed)
		}
		saved = append(saved, stored)
	}
	return saved, nil
}

// CopyRoutingPolicy flattens the source policy into a replace-mode copy, so the
// copy keeps the current effective rules without inheriting upstream ownership.
func (s *Service) CopyRoutingPolicy(ctx context.Context, id, name string) (resources.RoutingPolicy, *Error) {
	src, err := s.repos.RoutingPolicy(ctx, id)
	switch {
	case errors.Is(err, ErrNotFound):
		return resources.RoutingPolicy{}, failure(CodeNotFound)
	case err != nil:
		return resources.RoutingPolicy{}, failure(CodeReadFailed)
	}
	var localRules []resources.RoutingRule
	if src.Mode == resources.RoutingReplace {
		localRules = CloneRoutingRules(src.LocalRules)
	} else {
		effective, err := src.EffectiveRules()
		if err != nil {
			var policyErr *resources.PolicyError
			if errors.As(err, &policyErr) && policyErr.Code != "" {
				return resources.RoutingPolicy{}, failure(policyErr.Code)
			}
			return resources.RoutingPolicy{}, failure("INVALID_CLASSIFICATION")
		}
		localRules = CloneRoutingRules(effective)
	}
	copied := resources.RoutingPolicy{
		ID:         s.newID(),
		Name:       name,
		Mode:       resources.RoutingReplace,
		LocalRules: localRules,
		UpdatedAt:  updatedAt(),
	}
	ruleSets, err := s.ruleSetMap(ctx)
	if err != nil {
		return resources.RoutingPolicy{}, failure(CodeReadFailed)
	}
	if result := resources.ValidateRoutingPolicy(copied, ruleSets, resources.RoutingPolicyOptions{Previous: &src}); !result.OK() {
		return resources.RoutingPolicy{}, Validation(result)
	}
	saved, err := s.repos.SaveRoutingPolicy(ctx, copied, nil)
	if err != nil {
		return resources.RoutingPolicy{}, failure(CodeSaveFailed)
	}
	return saved, nil
}

// CopyDnsPolicy flattens the source DNS policy into a local-mode copy.
func (s *Service) CopyDnsPolicy(ctx context.Context, id, name string) (resources.DnsPolicy, *Error) {
	src, err := s.repos.DnsPolicy(ctx, id)
	switch {
	case errors.Is(err, ErrNotFound):
		return resources.DnsPolicy{}, failure(CodeNotFound)
	case err != nil:
		return resources.DnsPolicy{}, failure(CodeReadFailed)
	}
	var localDNS resources.DNSDefinition
	if src.Mode == resources.DNSLocal {
		localDNS = src.LocalDNS
		localDNS.Resolvers = slices.Clone(localDNS.Resolvers)
		localDNS.Matches = slices.Clone(localDNS.Matches)
	} else {
		effective, err := src.EffectiveDNS()
		if err != nil {
			var policyErr *resources.PolicyError
			if errors.As(err, &policyErr) && policyErr.Code != "" {
				return resources.DnsPolicy{}, failure(policyErr.Code)
			}
			return resources.DnsPolicy{}, failure("INVALID_DNS_RESOLVER")
		}
		localDNS = effective
		localDNS.Resolvers = slices.Clone(localDNS.Resolvers)
		localDNS.Matches = slices.Clone(localDNS.Matches)
	}
	copied := resources.DnsPolicy{
		ID:        s.newID(),
		Name:      name,
		Mode:      resources.DNSLocal,
		LocalDNS:  localDNS,
		UpdatedAt: updatedAt(),
	}
	ruleSets, err := s.ruleSetMap(ctx)
	if err != nil {
		return resources.DnsPolicy{}, failure(CodeReadFailed)
	}
	if result := resources.ValidateDnsPolicy(copied, ruleSets, resources.DnsPolicyOptions{Previous: &src}); !result.OK() {
		return resources.DnsPolicy{}, Validation(result)
	}
	saved, err := s.repos.SaveDnsPolicy(ctx, copied, nil)
	if err != nil {
		return resources.DnsPolicy{}, failure(CodeSaveFailed)
	}
	return saved, nil
}

// CopyRuleSet copies the atoms under a new identity without the builtin catalog
// key, so the copy is an independent user rule set.
func (s *Service) CopyRuleSet(ctx context.Context, id, name string) (resources.RuleSet, *Error) {
	src, err := s.repos.RuleSetByID(ctx, id)
	switch {
	case errors.Is(err, ErrNotFound):
		return resources.RuleSet{}, failure(CodeNotFound)
	case err != nil:
		return resources.RuleSet{}, failure(CodeReadFailed)
	}
	copied := src
	copied.ID = s.newID()
	copied.Name = name
	copied.Revision = ""
	copied.BuiltinKey = ""
	copied.Atoms = slices.Clone(src.Atoms)
	if result := resources.ValidateRuleSet(copied); !result.OK() {
		return resources.RuleSet{}, Validation(result)
	}
	saved, err := s.repos.SaveRuleSet(ctx, copied, nil)
	if err != nil {
		return resources.RuleSet{}, failure(CodeSaveFailed)
	}
	return saved, nil
}

// PreviewPolicyDelete computes the usage and blast radius of deleting one
// routing or DNS policy. The caller mints and stores the confirmation token.
func (s *Service) PreviewPolicyDelete(ctx context.Context, kind, id, expectedRevision string) (PolicyDeletePlan, *Error) {
	var revision string
	switch kind {
	case KindRoutingPolicy:
		item, err := s.repos.RoutingPolicy(ctx, id)
		if failureErr := readFailure(err); failureErr != nil {
			return PolicyDeletePlan{}, failureErr
		}
		revision = item.Revision
	case KindDnsPolicy:
		item, err := s.repos.DnsPolicy(ctx, id)
		if failureErr := readFailure(err); failureErr != nil {
			return PolicyDeletePlan{}, failureErr
		}
		revision = item.Revision
	default:
		return PolicyDeletePlan{}, failure(CodeInvalidInput)
	}
	if expectedRevision != "" && revision != expectedRevision {
		return PolicyDeletePlan{}, Conflict(revision)
	}
	usage, failureErr := s.Usage(ctx, kind, id)
	if failureErr != nil {
		return PolicyDeletePlan{}, failureErr
	}
	configs, err := s.repos.Configurations(ctx)
	if err != nil {
		return PolicyDeletePlan{}, failure(CodeReadFailed)
	}
	refIDs, targetIDs := DeleteTargets(usage, configs)
	return PolicyDeletePlan{Revision: revision, ReferencingIDs: refIDs, TargetIDs: targetIDs, Usage: usage}, nil
}

// PreviewRuleSetDelete lists the routing policies, DNS policies and target
// configurations a rule-set delete would leave referencing it.
func (s *Service) PreviewRuleSetDelete(ctx context.Context, id, expectedRevision string) (RuleSetDeletePlan, *Error) {
	set, err := s.repos.RuleSetByID(ctx, id)
	if failureErr := readFailure(err); failureErr != nil {
		return RuleSetDeletePlan{}, failureErr
	}
	if expectedRevision != "" && set.Revision != expectedRevision {
		return RuleSetDeletePlan{}, Conflict(set.Revision)
	}
	routingIDs, dnsIDs, referenceErr := s.RuleSetReferences(ctx, set.ID)
	if referenceErr != nil {
		return RuleSetDeletePlan{}, referenceErr
	}
	configs, err := s.repos.Configurations(ctx)
	if err != nil {
		return RuleSetDeletePlan{}, failure(CodeReadFailed)
	}
	plan := RuleSetDeletePlan{
		Revision:         set.Revision,
		RoutingPolicyIDs: []string{},
		DnsPolicyIDs:     []string{},
		ConfigurationIDs: []string{},
		TargetIDs:        []string{},
	}
	if routingIDs != nil {
		plan.RoutingPolicyIDs = routingIDs
	}
	if dnsIDs != nil {
		plan.DnsPolicyIDs = dnsIDs
	}
	rpMap := make(map[string]bool)
	for _, policyID := range plan.RoutingPolicyIDs {
		rpMap[policyID] = true
	}
	dpMap := make(map[string]bool)
	for _, policyID := range plan.DnsPolicyIDs {
		dpMap[policyID] = true
	}
	for _, cfg := range configs {
		if rpMap[cfg.RoutingPolicyRef] || dpMap[cfg.DnsPolicyRef] {
			plan.ConfigurationIDs = append(plan.ConfigurationIDs, cfg.ID)
			for _, target := range cfg.Targets {
				if target.Format != "uri_base64" {
					plan.TargetIDs = append(plan.TargetIDs, target.ID)
				}
			}
		}
	}
	return plan, nil
}

func readFailure(err error) *Error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrNotFound):
		return failure(CodeNotFound)
	default:
		return failure(CodeReadFailed)
	}
}

// DeletePolicy rechecks the entity revision against both the request and the
// confirmed token, deletes it, and clears the owning configuration reference.
func (s *Service) DeletePolicy(ctx context.Context, kind, id, expectedRevision, tokenRevision string, expectedSeq int64) (PolicyDeleteResult, *Error) {
	var currentRev, ownerConfigID string
	switch kind {
	case KindRoutingPolicy:
		item, err := s.repos.RoutingPolicy(ctx, id)
		if failureErr := readFailure(err); failureErr != nil {
			return PolicyDeleteResult{}, failureErr
		}
		currentRev, ownerConfigID = item.Revision, item.ConfigID
	case KindDnsPolicy:
		item, err := s.repos.DnsPolicy(ctx, id)
		if failureErr := readFailure(err); failureErr != nil {
			return PolicyDeleteResult{}, failureErr
		}
		currentRev, ownerConfigID = item.Revision, item.ConfigID
	case KindRuleSet:
		item, err := s.repos.RuleSetByID(ctx, id)
		if failureErr := readFailure(err); failureErr != nil {
			return PolicyDeleteResult{}, failureErr
		}
		currentRev = item.Revision
	default:
		return PolicyDeleteResult{}, failure(CodeInvalidInput)
	}
	if currentRev != expectedRevision || currentRev != tokenRevision {
		return PolicyDeleteResult{}, Conflict(currentRev)
	}
	var sequence string
	var err error
	switch kind {
	case KindRoutingPolicy:
		sequence, err = s.repos.DeleteRoutingPolicy(ctx, id, expectedSeq)
	case KindDnsPolicy:
		sequence, err = s.repos.DeleteDnsPolicy(ctx, id, expectedSeq)
	case KindRuleSet:
		sequence, err = s.repos.DeleteRuleSet(ctx, id, expectedSeq)
	}
	if err != nil {
		return PolicyDeleteResult{}, failure(CodeDeleteFailed)
	}
	var ownerSaved *resources.Configuration
	if ownerConfigID != "" {
		if cfg, readErr := s.repos.ConfigurationByID(ctx, ownerConfigID); readErr == nil {
			updated := cfg
			changed := false
			if kind == KindRoutingPolicy && updated.RoutingPolicyRef == id {
				updated.RoutingPolicyRef = ""
				changed = true
			} else if kind == KindDnsPolicy && updated.DnsPolicyRef == id {
				updated.DnsPolicyRef = ""
				changed = true
			}
			if changed {
				if stored, saveErr := s.repos.SaveConfiguration(ctx, updated, &cfg); saveErr == nil {
					ownerSaved = &stored
				}
			}
		}
	}
	return PolicyDeleteResult{Sequence: sequence, OwnerConfiguration: ownerSaved}, nil
}

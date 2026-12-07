// Package policies owns the use cases around routing policies, DNS policies and
// rule sets: usage analysis, delete planning and the shared save/copy/delete
// flow. It talks to narrow ports only, so the desktop transport layer holds no
// business logic for these entities.
package policies

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"relayloom/internal/domain/resources"
)

// Entity kinds carried on the wire.
const (
	KindRoutingPolicy = "routing_policy"
	KindDnsPolicy     = "dns_policy"
	KindRuleSet       = "rule_set"
)

// ErrNotFound reports a missing entity; stores translate their own sentinel.
var ErrNotFound = errors.New("policies: not found")

// ErrRevisionConflict reports a stale expected revision.
var ErrRevisionConflict = errors.New("policies: revision conflict")

// Semantic failure codes. Transports map them onto dictionary keys.
const (
	CodeInvalidInput       = "POLICY_INVALID_INPUT"
	CodeNotFound           = "POLICY_NOT_FOUND"
	CodeReadFailed         = "POLICY_READ_FAILED"
	CodeSaveFailed         = "POLICY_SAVE_FAILED"
	CodeDeleteFailed       = "POLICY_DELETE_FAILED"
	CodeRevisionConflict   = "POLICY_REVISION_CONFLICT"
	CodeConfirmationNeeded = "POLICY_CONFIRMATION_REQUIRED"
	CodeInvalidReference   = "POLICY_INVALID_REFERENCE"
	// CodeOwnerNotFound keeps the transport's "configuration missing" message
	// distinct from a missing policy.
	CodeOwnerNotFound = "POLICY_OWNER_CONFIG_NOT_FOUND"
)

// Error is a use-case failure with its semantic code.
type Error struct {
	Code            string
	CurrentRevision string
	Validation      *resources.ValidationResult
}

func (e *Error) Error() string { return e.Code }

func failure(code string) *Error { return &Error{Code: code} }

// Repos is the narrow read/write port set the policy use cases need.
type Repos interface {
	Configurations(ctx context.Context) ([]resources.Configuration, error)
	ConfigurationByID(ctx context.Context, id string) (resources.Configuration, error)
	SaveConfiguration(ctx context.Context, config resources.Configuration, previous *resources.Configuration) (resources.Configuration, error)
	WorkspaceCatalog(ctx context.Context) (resources.WorkspaceCatalog, error)
	RoutingPolicies(ctx context.Context) ([]resources.RoutingPolicy, error)
	RoutingPolicy(ctx context.Context, id string) (resources.RoutingPolicy, error)
	SaveRoutingPolicy(ctx context.Context, policy resources.RoutingPolicy, previous *resources.RoutingPolicy) (resources.RoutingPolicy, error)
	DeleteRoutingPolicy(ctx context.Context, id string, expectedSeq int64) (string, error)
	DnsPolicies(ctx context.Context) ([]resources.DnsPolicy, error)
	DnsPolicy(ctx context.Context, id string) (resources.DnsPolicy, error)
	SaveDnsPolicy(ctx context.Context, policy resources.DnsPolicy, previous *resources.DnsPolicy) (resources.DnsPolicy, error)
	DeleteDnsPolicy(ctx context.Context, id string, expectedSeq int64) (string, error)
	RuleSets(ctx context.Context) ([]resources.RuleSet, error)
	RuleSetByID(ctx context.Context, id string) (resources.RuleSet, error)
	SaveRuleSet(ctx context.Context, set resources.RuleSet, previous *resources.RuleSet) (resources.RuleSet, error)
	DeleteRuleSet(ctx context.Context, id string, expectedSeq int64) (string, error)
}

// NewID allocates identifiers; the desktop passes a UUID generator.
type NewID func() string

// Service is the policy use-case service.
type Service struct {
	repos Repos
	newID NewID
}

func NewService(repos Repos, newID NewID) *Service {
	return &Service{repos: repos, newID: newID}
}

// Usage reports every configuration that references the given policy, with the
// binding state of each reference. An empty id yields no rows.
func (s *Service) Usage(ctx context.Context, kind, id string) ([]resources.PolicyUsage, *Error) {
	configs, err := s.repos.Configurations(ctx)
	if err != nil {
		return nil, failure(CodeReadFailed)
	}
	wsCatalog, err := s.repos.WorkspaceCatalog(ctx)
	if err != nil {
		return nil, failure(CodeReadFailed)
	}
	var rp *resources.RoutingPolicy
	var dp *resources.DnsPolicy
	switch kind {
	case KindRoutingPolicy:
		got, err := s.repos.RoutingPolicy(ctx, id)
		switch {
		case errors.Is(err, ErrNotFound):
		case err != nil:
			return nil, failure(CodeReadFailed)
		default:
			rp = &got
		}
	case KindDnsPolicy:
		got, err := s.repos.DnsPolicy(ctx, id)
		switch {
		case errors.Is(err, ErrNotFound):
		case err != nil:
			return nil, failure(CodeReadFailed)
		default:
			dp = &got
		}
	default:
		return nil, failure(CodeInvalidInput)
	}
	usage := []resources.PolicyUsage{}
	for _, cfg := range configs {
		if kind == KindRoutingPolicy && cfg.RoutingPolicyRef != id ||
			kind == KindDnsPolicy && cfg.DnsPolicyRef != id {
			continue
		}
		usage = append(usage, usageRow(kind, cfg, wsCatalog, rp, dp))
	}
	return usage, nil
}

func usageRow(kind string, cfg resources.Configuration, wsCatalog resources.WorkspaceCatalog, rp *resources.RoutingPolicy, dp *resources.DnsPolicy) resources.PolicyUsage {
	catalog := wsCatalog
	if cfg.Snapshot != nil {
		catalog = cfg.Snapshot.Catalog()
	}
	scope := resources.ExpandScope(catalog, cfg)
	targets := make([]string, 0, len(cfg.Targets))
	for _, target := range cfg.Targets {
		targets = append(targets, target.Format)
	}
	state := "ok"
	if kind == KindRoutingPolicy {
		state = routingBindingState(cfg, scope, rp)
	} else {
		state = dnsBindingState(cfg, scope, dp)
	}
	return resources.PolicyUsage{ConfigID: cfg.ID, ConfigName: cfg.Name, BindingState: state, TargetSummary: targets}
}

func routingBindingState(cfg resources.Configuration, scope resources.Scope, rp *resources.RoutingPolicy) string {
	if rp == nil {
		return "missing_policy"
	}
	rules, err := rp.EffectiveRules()
	if err != nil {
		return "incompatible"
	}
	for _, rule := range rules {
		if rule.Outbound.Kind == "" || rule.Outbound.ID == "" {
			return "missing_binding"
		}
		if !resources.ValidBindingOutbound(rule.Outbound, scope) {
			return "incompatible"
		}
	}
	return "ok"
}

func dnsBindingState(cfg resources.Configuration, scope resources.Scope, dp *resources.DnsPolicy) string {
	if dp == nil {
		return "missing_policy"
	}
	dnsDef, err := dp.EffectiveDNS()
	if err != nil {
		return "incompatible"
	}
	if !dnsDef.Enabled {
		return "ok"
	}
	for _, resolver := range dnsDef.Resolvers {
		if resolver.Outbound == nil || resolver.Outbound.Kind == "" || resolver.Outbound.ID == "" {
			return "missing_binding"
		}
		if !resources.ValidDNSOutbound(*resolver.Outbound, scope) {
			return "incompatible"
		}
	}
	return "ok"
}

// RuleSetReferences reports the routing policies and DNS policies that use the
// given rule set, so a delete impact can list them.
func (s *Service) RuleSetReferences(ctx context.Context, setID string) (routing, dns []string, failureErr *Error) {
	rps, err := s.repos.RoutingPolicies(ctx)
	if err != nil {
		return nil, nil, failure(CodeReadFailed)
	}
	dps, err := s.repos.DnsPolicies(ctx)
	if err != nil {
		return nil, nil, failure(CodeReadFailed)
	}
	for _, rp := range rps {
		if RoutingUsesRuleSet(rp, setID) {
			routing = append(routing, rp.ID)
		}
	}
	for _, dp := range dps {
		if DnsUsesRuleSet(dp, setID) {
			dns = append(dns, dp.ID)
		}
	}
	return routing, dns, nil
}

// RoutingUsesRuleSet reports whether a routing policy references the set.
func RoutingUsesRuleSet(rp resources.RoutingPolicy, setID string) bool {
	for _, rule := range rp.LocalRules {
		if slices.Contains(rule.RuleSetIDs, setID) {
			return true
		}
	}
	for _, rule := range rp.SubscriptionRules {
		if slices.Contains(rule.RuleSetIDs, setID) {
			return true
		}
	}
	return false
}

// DnsUsesRuleSet reports whether a DNS policy references the set.
func DnsUsesRuleSet(dp resources.DnsPolicy, setID string) bool {
	for _, match := range dp.LocalDNS.Matches {
		if slices.Contains(match.RuleSetIDs, setID) {
			return true
		}
	}
	for _, match := range dp.SubscriptionDNS.Matches {
		if slices.Contains(match.RuleSetIDs, setID) {
			return true
		}
	}
	return false
}

// DeleteTargets derives the referencing configuration and target identifiers a
// policy delete would invalidate.
func DeleteTargets(usage []resources.PolicyUsage, configs []resources.Configuration) (refIDs, targetIDs []string) {
	byID := make(map[string]resources.Configuration, len(configs))
	for _, cfg := range configs {
		byID[cfg.ID] = cfg
	}
	refIDs = make([]string, 0, len(usage))
	targetIDs = []string{}
	for _, row := range usage {
		refIDs = append(refIDs, row.ConfigID)
		for _, target := range byID[row.ConfigID].Targets {
			if target.Format != "uri_base64" {
				targetIDs = append(targetIDs, target.ID)
			}
		}
	}
	return refIDs, targetIDs
}

// CloneRoutingRules deep-copies rules including their rule-set references.
func CloneRoutingRules(rules []resources.RoutingRule) []resources.RoutingRule {
	if len(rules) == 0 {
		return nil
	}
	out := make([]resources.RoutingRule, len(rules))
	for i, rule := range rules {
		rule.RuleSetIDs = slices.Clone(rule.RuleSetIDs)
		out[i] = rule
	}
	return out
}

// CopyName validates and trims the requested name for a copied entity.
func CopyName(name string) (string, *Error) {
	trimmed := strings.TrimSpace(name)
	if !validName(trimmed) {
		return "", failure(CodeInvalidInput)
	}
	return trimmed, nil
}

func validName(name string) bool {
	if name == "" || len(name) > 120 {
		return false
	}
	return strings.TrimSpace(name) == name
}

// Conflict builds a revision-conflict error carrying the current revision.
func Conflict(current string) *Error {
	return &Error{Code: CodeRevisionConflict, CurrentRevision: current}
}

// Validation builds an error from a domain validation result.
func Validation(result resources.ValidationResult) *Error {
	return &Error{Code: result.Code(), Validation: &result}
}

func (e *Error) String() string {
	return fmt.Sprintf("policies: %s", e.Code)
}

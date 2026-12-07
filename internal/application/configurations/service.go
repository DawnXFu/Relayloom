// Package configurations owns the use cases that reason about assembled
// configurations: impact previews, delete graphs and diagnostic collection.
// It depends on narrow ports so the desktop transport only maps results onto
// dictionary keys and RPC shapes.
package configurations

import (
	"context"
	"errors"
	"slices"

	"relayloom/internal/domain/generation"
	"relayloom/internal/domain/resources"
)

// ErrNotFound reports a missing entity; stores translate their own sentinel.
var ErrNotFound = errors.New("configurations: not found")

// Ports is the read port set the configuration use cases need.
type Ports interface {
	Configurations(ctx context.Context) ([]resources.Configuration, error)
	WorkspaceCatalog(ctx context.Context) (resources.WorkspaceCatalog, error)
	RuleSets(ctx context.Context) ([]resources.RuleSet, error)
	RuleSetExists(ctx context.Context, id string) (bool, error)
	RoutingPolicy(ctx context.Context, id string) (resources.RoutingPolicy, error)
	DnsPolicy(ctx context.Context, id string) (resources.DnsPolicy, error)
	GenerationState(ctx context.Context, targetID string) (generation.State, error)
}

// LiveRef reports whether a resource is still present in the configuration's
// live view: groups are listed directly, everything else through the snapshot
// catalog's identities.
func LiveRef(config resources.Configuration, ref resources.Ref) bool {
	if ref.Kind == "group" {
		return slices.ContainsFunc(config.Groups, func(item resources.Group) bool { return item.ID == ref.ID })
	}
	if config.Snapshot == nil {
		return false
	}
	item, ok := config.Snapshot.Catalog().Identities[ref.ID]
	return ok && !item.Missing
}

// Impact reports what a configuration edit would break.
type Impact struct {
	RemovedTargets  []string
	MissingBindings []string
}

// ComputeImpact compares the previous and next configuration within one scope
// catalog and lists removed targets plus bindings that lose their outbound.
func ComputeImpact(catalog resources.WorkspaceCatalog, old, next resources.Configuration, rp *resources.RoutingPolicy, dp *resources.DnsPolicy) Impact {
	result := Impact{RemovedTargets: []string{}, MissingBindings: []string{}}
	for _, target := range old.Targets {
		if !slices.Contains(next.Targets, target) {
			result.RemovedTargets = append(result.RemovedTargets, target.ID)
		}
	}
	before, after := resources.ExpandScope(catalog, old), resources.ExpandScope(catalog, next)
	seen := make(map[string]bool)
	checkRef := func(id string, ref resources.Ref) {
		if seen[id] {
			return
		}
		if ref.Kind == "node" && slices.Contains(before.Nodes, ref.ID) && !slices.Contains(after.Nodes, ref.ID) ||
			ref.Kind == "group" && slices.Contains(before.Groups, ref.ID) && !slices.Contains(after.Groups, ref.ID) {
			seen[id] = true
			result.MissingBindings = append(result.MissingBindings, id)
		}
	}
	if rp != nil {
		for _, rule := range append(slices.Clone(rp.LocalRules), rp.SubscriptionRules...) {
			checkRef(rule.ID, rule.Outbound)
		}
	}
	if dp != nil {
		for _, resolver := range append(slices.Clone(dp.LocalDNS.Resolvers), dp.SubscriptionDNS.Resolvers...) {
			if resolver.Outbound != nil {
				checkRef(resolver.ID, *resolver.Outbound)
			}
		}
	}
	return result
}

// DeleteGraph is the dependency walk a configuration delete preview performs.
type DeleteGraph struct {
	Dependents []resources.Ref
	TargetIDs  []string
	InScope    bool
}

// WalkDeleteGraph expands every dependent of the resource that lives in the
// configuration snapshot. Policies are optional: a nil policy contributes no
// rule-set dependents.
func WalkDeleteGraph(ctx context.Context, ports Ports, config resources.Configuration, target resources.Ref, rp *resources.RoutingPolicy, dp *resources.DnsPolicy) (DeleteGraph, error) {
	graph := DeleteGraph{Dependents: []resources.Ref{}, TargetIDs: []string{}}
	if config.Snapshot == nil {
		return graph, nil
	}
	live, err := resourceLive(ctx, ports, config, target, rp, dp)
	if err != nil {
		return graph, err
	}
	if !live {
		return graph, nil
	}
	graph.InScope = true
	lost := map[resources.Ref]bool{target: true}
	if target.Kind == "source" {
		for _, id := range config.Snapshot.Catalog().SourceNodes[target.ID] {
			lost[resources.Ref{Kind: "node", ID: id}] = true
		}
	}
	report := func(ref resources.Ref) {
		if !slices.Contains(graph.Dependents, ref) {
			graph.Dependents = append(graph.Dependents, ref)
		}
	}
	for expanded := true; expanded; {
		expanded = false
		for _, edge := range config.Snapshot.Edges {
			group := resources.Ref{Kind: "group", ID: edge.GroupID}
			if lost[edge.Target] && !lost[group] {
				report(group)
				lost[group], expanded = true, true
			}
		}
	}
	if rp != nil {
		for _, rule := range append(slices.Clone(rp.LocalRules), rp.SubscriptionRules...) {
			if lost[rule.Outbound] {
				report(resources.Ref{Kind: "routing_rule", ID: rule.ID})
			}
		}
	}
	if dp != nil {
		for _, resolver := range append(slices.Clone(dp.LocalDNS.Resolvers), dp.SubscriptionDNS.Resolvers...) {
			if resolver.Outbound != nil && lost[*resolver.Outbound] {
				report(resources.Ref{Kind: "dns_resolver", ID: resolver.ID})
			}
		}
	}
	if target.Kind == "rule_set" {
		if rp != nil {
			for _, rule := range append(slices.Clone(rp.LocalRules), rp.SubscriptionRules...) {
				if slices.Contains(rule.RuleSetIDs, target.ID) {
					report(resources.Ref{Kind: "routing_rule", ID: rule.ID})
				}
			}
		}
		if dp != nil {
			for _, match := range append(slices.Clone(dp.LocalDNS.Matches), dp.SubscriptionDNS.Matches...) {
				if slices.Contains(match.RuleSetIDs, target.ID) {
					report(resources.Ref{Kind: "dns_resolver", ID: match.ResolverID})
				}
			}
		}
	}
	for _, item := range config.Targets {
		if item.Format != "uri_base64" || target.Kind == "node" || target.Kind == "source" || target.Kind == "group" {
			graph.TargetIDs = append(graph.TargetIDs, item.ID)
		}
	}
	return graph, nil
}

// resourceLive reports whether the resource still appears in the configuration
// snapshot, expanding rule-set references across both policies.
func resourceLive(ctx context.Context, ports Ports, config resources.Configuration, target resources.Ref, rp *resources.RoutingPolicy, dp *resources.DnsPolicy) (bool, error) {
	if LiveRef(config, target) {
		return true, nil
	}
	if target.Kind != "rule_set" {
		return false, nil
	}
	exists, err := ports.RuleSetExists(ctx, target.ID)
	if err != nil {
		return false, err
	}
	if !exists {
		return false, nil
	}
	if config.Snapshot.BindingIndex("rule_set", target.ID) >= 0 {
		return true, nil
	}
	return rulesetReferencedByPolicies(rp, dp, target.ID), nil
}

func rulesetReferencedByPolicies(rp *resources.RoutingPolicy, dp *resources.DnsPolicy, setID string) bool {
	if rp != nil {
		for _, rule := range append(slices.Clone(rp.LocalRules), rp.SubscriptionRules...) {
			if slices.Contains(rule.RuleSetIDs, setID) {
				return true
			}
		}
	}
	if dp != nil {
		for _, match := range append(slices.Clone(dp.LocalDNS.Matches), dp.SubscriptionDNS.Matches...) {
			if slices.Contains(match.RuleSetIDs, setID) {
				return true
			}
		}
	}
	return false
}

// Issue is one diagnostic before it is localized. The transport layer turns it
// into a user-facing row with dictionary text.
type Issue struct {
	Code     string
	Severity string
	Subject  string
	TargetID string
	Field    string
	Time     string
}

const issueLimit = 2000

// CollectDiagnostics walks every configuration and reports structural
// problems: scope truncation, empty groups, missing policy bindings, missing
// rule-set references and failed generation attempts.
func CollectDiagnostics(ctx context.Context, ports Ports) ([]Issue, error) {
	configs, err := ports.Configurations(ctx)
	if err != nil {
		return nil, err
	}
	ruleSetsList, err := ports.RuleSets(ctx)
	if err != nil {
		return nil, err
	}
	ruleSets := make(map[string]resources.RuleSet, len(ruleSetsList))
	for _, set := range ruleSetsList {
		ruleSets[set.ID] = set
	}
	sink := &issueSink{}
	for _, cfg := range configs {
		if err := collectConfigurationIssues(ctx, ports, cfg, ruleSets, sink); err != nil {
			return nil, err
		}
	}
	return sink.issues, nil
}

func collectConfigurationIssues(ctx context.Context, ports Ports, cfg resources.Configuration, ruleSets map[string]resources.RuleSet, sink *issueSink) error {
	catalog := resources.WorkspaceCatalog{}
	if cfg.Snapshot != nil {
		catalog = cfg.Snapshot.Catalog()
	} else {
		loaded, err := ports.WorkspaceCatalog(ctx)
		if err != nil {
			return err
		}
		catalog = loaded
	}
	scope := resources.ExpandScope(catalog, cfg)
	if scope.Limited {
		sink.add(resources.ExpansionLimit, "error", cfg.ID, "", "scope", "")
	}
	for _, missing := range scope.Missing {
		sink.add("MISSING_REFERENCE", "error", cfg.ID, "", "scope/"+missing.ID, "")
	}
	for _, group := range cfg.Groups {
		if len(group.Members) == 0 {
			sink.add("EMPTY_GROUP", "warning", cfg.ID, "", "groups/"+group.ID, "")
		}
	}
	if needsPolicyTarget(cfg) {
		if err := collectPolicyIssues(ctx, ports, cfg, ruleSets, sink); err != nil {
			return err
		}
	}
	for _, target := range cfg.Targets {
		state, err := ports.GenerationState(ctx, target.ID)
		if err != nil {
			return err
		}
		state.Artifact = nil
		for _, issue := range state.Diagnostics {
			sink.add(issue.Code, "error", issue.SubjectID, target.ID, issue.Field, state.LastAttempt)
		}
		if len(state.Diagnostics) > 0 && state.Digest != "" {
			sink.add("GENERATION_STALE", "warning", cfg.ID, target.ID, "artifact", state.LastAttempt)
		}
	}
	return nil
}

func needsPolicyTarget(cfg resources.Configuration) bool {
	if len(cfg.Targets) == 0 {
		return true
	}
	return slices.ContainsFunc(cfg.Targets, func(target resources.Target) bool {
		return target.Format != "uri_base64"
	})
}

func collectPolicyIssues(ctx context.Context, ports Ports, cfg resources.Configuration, ruleSets map[string]resources.RuleSet, sink *issueSink) error {
	// An empty RoutingPolicyRef means the configuration intentionally has no
	// routing classification; only a non-empty missing policy is a problem.
	if cfg.RoutingPolicyRef != "" {
		rp, err := ports.RoutingPolicy(ctx, cfg.RoutingPolicyRef)
		switch {
		case errors.Is(err, ErrNotFound):
			sink.add("MISSING_ROUTING_POLICY", "error", cfg.RoutingPolicyRef, "", "routingPolicyRef", "")
		case err != nil:
			return err
		default:
			if rules, err := rp.EffectiveRules(); err == nil {
				for _, rule := range rules {
					if rule.Outbound.Kind == "" || rule.Outbound.ID == "" {
						sink.add("MISSING_CATEGORY_BINDING", "error", rule.ID, "", "routingPolicyRef", "")
					}
					for _, setID := range rule.RuleSetIDs {
						if _, ok := ruleSets[setID]; !ok {
							sink.add("MISSING_RULESET_REFERENCE", "error", setID, "", "rules", "")
						}
					}
				}
			}
		}
	}
	if cfg.DnsPolicyRef == "" {
		return nil
	}
	dp, err := ports.DnsPolicy(ctx, cfg.DnsPolicyRef)
	switch {
	case errors.Is(err, ErrNotFound):
		sink.add("MISSING_DNS_POLICY", "error", cfg.DnsPolicyRef, "", "dnsPolicyRef", "")
		return nil
	case err != nil:
		return err
	}
	dnsDef, err := dp.EffectiveDNS()
	if err != nil || !dnsDef.Enabled {
		return nil
	}
	for _, resolver := range dnsDef.Resolvers {
		if resolver.Outbound == nil || resolver.Outbound.Kind == "" || resolver.Outbound.ID == "" {
			sink.add("MISSING_RESOLVER_BINDING", "error", resolver.ID, "", "dnsPolicyRef", "")
		}
	}
	for _, match := range dnsDef.Matches {
		for _, setID := range match.RuleSetIDs {
			set, ok := ruleSets[setID]
			if !ok {
				sink.add("MISSING_RULESET_REFERENCE", "error", setID, "", "dnsMatches", "")
			} else if !set.DNSApplicable() {
				sink.add("INVALID_RULE_SCOPE", "error", cfg.ID, "", "dnsMatches", "")
			}
		}
	}
	return nil
}

type issueSink struct {
	issues []Issue
	seen   map[string]bool
}

func (s *issueSink) add(code, severity, subject, target, field, at string) {
	if code == "" || len(s.issues) >= issueLimit {
		return
	}
	key := code + "\x00" + subject + "\x00" + target + "\x00" + field
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	if s.seen[key] {
		return
	}
	s.seen[key] = true
	s.issues = append(s.issues, Issue{Code: code, Severity: severity, Subject: subject, TargetID: target, Field: field, Time: at})
}

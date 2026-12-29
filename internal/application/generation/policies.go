package generation

import (
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"relayloom/internal/domain/resources"
)

// RouteConditionKind names the payload a RouteCondition carries.
type RouteConditionKind string

const (
	ConditionAtom   RouteConditionKind = "atom"
	ConditionRemote RouteConditionKind = "remote"
	ConditionGeo    RouteConditionKind = "geo"
)

// RouteCondition is one entry in a classification's saved rule-set order. A
// manual or file rule set expands in place into one atom condition per rule;
// a remote or geo set stays a single condition. The sequence is the only
// source of cross-type priority, so targets encode it without regrouping.
type RouteCondition struct {
	Kind RouteConditionKind
	Atom *resources.RuleAtom
	Set  *resources.RuleSet
}

// InlineConditions wraps ordered inline atoms as route conditions.
func InlineConditions(atoms ...resources.RuleAtom) []RouteCondition {
	out := make([]RouteCondition, 0, len(atoms))
	for i := range atoms {
		out = append(out, RouteCondition{Kind: ConditionAtom, Atom: &atoms[i]})
	}
	return out
}

func RemoteCondition(set resources.RuleSet) RouteCondition {
	return RouteCondition{Kind: ConditionRemote, Set: &set}
}

func GeoCondition(set resources.RuleSet) RouteCondition {
	return RouteCondition{Kind: ConditionGeo, Set: &set}
}

type Route struct {
	ID         string
	Outbound   resources.Ref
	Conditions []RouteCondition
	Final      bool
}

type Resolver struct {
	resources.DNSResolver
	Outbound resources.Ref
}

type DNSMatch struct {
	ID         string
	ResolverID string
	Conditions []RouteCondition
}

type FullSnapshot struct {
	Snapshot
	Groups            []resources.Group
	Routes            []Route
	Resolvers         []Resolver
	DNSMatches        []DNSMatch
	DefaultResolverID string
	// RuleSetDownloads holds the resolved download outbound of each remote rule
	// set this configuration references, keyed by rule-set ID. It merges the
	// configuration-private Configuration.RuleSetDownloads with the legacy
	// workspace-global RuleSet.DownloadOutbound fallback. Absent keys mean the
	// target picks a download path automatically.
	RuleSetDownloads map[string]resources.Ref
	Geo              GeoSettings
}

// ResolvePolicies binds one configuration's routing and DNS policies to the
// workspace rule sets and resolves them into the flat policy view targets
// compile from. The configuration is the only owner of its bindings: rule sets
// are shared, read-only inputs here.
func ResolvePolicies(config resources.Configuration, routingPolicy *resources.RoutingPolicy, dnsPolicy *resources.DnsPolicy,
	ruleSets map[string]resources.RuleSet, snapshot Snapshot, scope resources.Scope, catalog resources.WorkspaceCatalog) (FullSnapshot, []Diagnostic) {
	out := FullSnapshot{Snapshot: snapshot}
	if snapshot.Target.Format == "uri_base64" {
		return out, nil
	}
	resolver := newPolicyResolver(config, routingPolicy, dnsPolicy, ruleSets, snapshot, scope, catalog)
	groups, ok := resolver.resolveGroups()
	if !ok {
		return FullSnapshot{Snapshot: snapshot}, resolver.issues
	}
	out.Groups = groups
	if config.RoutingPolicyRef != "" {
		if resolver.routing == nil {
			resolver.report("MISSING_ROUTING_POLICY", config.RoutingPolicyRef, "routingPolicyRef")
		} else {
			routes, ok := resolver.resolveRouting(resolver.routing)
			if !ok {
				return FullSnapshot{Snapshot: snapshot}, resolver.issues
			}
			out.Routes = routes
		}
	}
	if config.DnsPolicyRef != "" {
		if resolver.dns == nil {
			resolver.report("MISSING_DNS_POLICY", config.DnsPolicyRef, "dnsPolicyRef")
		} else {
			defaultID, resolvers, matches, ok := resolver.resolveDNS(resolver.dns)
			if !ok {
				return FullSnapshot{Snapshot: snapshot}, resolver.issues
			}
			out.DefaultResolverID, out.Resolvers, out.DNSMatches = defaultID, resolvers, matches
		}
	}
	out.RuleSetDownloads = resolver.resolveRuleSetDownloads()
	return out, resolver.issues
}

// policyResolver resolves one configuration's policies step by step. It owns
// the expansion budget, the diagnostics and the resolved download overrides, so
// each step is a single-responsibility helper rather than part of one long
// procedure.
type policyResolver struct {
	config   resources.Configuration
	routing  *resources.RoutingPolicy
	dns      *resources.DnsPolicy
	ruleSets map[string]resources.RuleSet
	snapshot Snapshot
	scope    resources.Scope
	catalog  resources.WorkspaceCatalog

	budget resources.ExpansionBudget
	issues []Diagnostic

	// bindings maps a rule set to the download override its configuration
	// declares. Legacy workspace-global overrides are read from the rule set
	// itself during expansion.
	bindings map[string]resources.Ref
	// downloads holds the resolved override of every referenced remote set.
	downloads map[string]resources.Ref
}

func newPolicyResolver(config resources.Configuration, routingPolicy *resources.RoutingPolicy, dnsPolicy *resources.DnsPolicy,
	ruleSets map[string]resources.RuleSet, snapshot Snapshot, scope resources.Scope, catalog resources.WorkspaceCatalog) *policyResolver {
	resolver := &policyResolver{
		config:    config,
		routing:   routingPolicy,
		dns:       dnsPolicy,
		ruleSets:  ruleSets,
		snapshot:  snapshot,
		scope:     scope,
		catalog:   catalog,
		issues:    []Diagnostic{},
		downloads: make(map[string]resources.Ref),
	}
	if len(config.RuleSetDownloads) > 0 {
		resolver.bindings = make(map[string]resources.Ref, len(config.RuleSetDownloads))
		for _, item := range config.RuleSetDownloads {
			if item.RuleSetID != "" {
				resolver.bindings[item.RuleSetID] = item.Outbound
			}
		}
	}
	return resolver
}

func (r *policyResolver) report(code, id, field string) {
	r.issues = append(r.issues, Diagnostic{Code: code, SubjectID: id, TargetID: r.snapshot.Target.ID, Field: field})
}

// outbound resolves one saved binding against the configuration's effective
// scope. It never substitutes a silent DIRECT: an unresolvable binding stays
// empty and reports why.
func (r *policyResolver) outbound(ref resources.Ref, subject, field string) resources.Ref {
	if ref.Kind == "node" && r.catalog.Identities[ref.ID].Missing {
		r.report("MISSING_REFERENCE", ref.ID, field)
		return resources.Ref{}
	}
	switch ref.Kind {
	case "builtin":
		if ref.ID == "DIRECT" || ref.ID == "REJECT" {
			return ref
		}
	case "group":
		if slices.Contains(r.scope.Groups, ref.ID) {
			return ref
		}
	case "node":
		if slices.Contains(r.scope.Nodes, ref.ID) {
			return ref
		}
	}
	r.report("BINDING_MISSING", subject, field)
	return resources.Ref{}
}

// resolveGroups expands dynamic source members and the fixed-member alias into
// concrete node refs. It reports aggregation diagnostics even for groups the
// target later rejects.
func (r *policyResolver) resolveGroups() ([]resources.Group, bool) {
	groups := make([]resources.Group, 0, len(r.config.Groups))
	for _, group := range r.config.Groups {
		if len(group.Members) == 0 {
			r.report("EMPTY_GROUP", group.ID, "scope")
		}
		for _, member := range group.Members {
			if member.Kind == "source" && len(r.catalog.SourceNodes[member.ID]) == 0 {
				r.report("EMPTY_SOURCE", member.ID, "scope")
			}
		}
		if group.Selected != nil && group.Selected.Kind == "source" && slices.Contains(group.Members, *group.Selected) {
			nodes := r.catalog.SourceNodes[group.Selected.ID]
			if len(nodes) != 1 {
				r.report("AMBIGUOUS_FIXED_MEMBER", group.ID, "scope")
			} else {
				selected := resources.Ref{Kind: "node", ID: nodes[0]}
				group.Selected = &selected
			}
		}
		members := make([]resources.Ref, 0, len(group.Members))
		seen := make(map[resources.Ref]bool)
		appendMember := func(ref resources.Ref) {
			if !seen[ref] {
				seen[ref] = true
				members = append(members, ref)
			}
		}
		for _, member := range group.Members {
			cost := 1
			if member.Kind == "source" {
				cost += len(r.catalog.SourceNodes[member.ID])
			}
			if !r.budget.Take(cost) {
				r.report(resources.ExpansionLimit, group.ID, "scope")
				return nil, false
			}
			if member.Kind != "source" {
				appendMember(member)
				continue
			}
			for _, id := range r.catalog.SourceNodes[member.ID] {
				appendMember(resources.Ref{Kind: "node", ID: id})
			}
		}
		group.Members = members
		groups = append(groups, group)
	}
	return groups, true
}

// resolveRouting flattens the effective routing rules. An unbound policy
// compiles an empty rule set, while a non-empty ref that is tombstoned/missing
// stays blocking.
func (r *policyResolver) resolveRouting(policy *resources.RoutingPolicy) ([]Route, bool) {
	rules, err := policy.EffectiveRules()
	if err != nil {
		var policyErr *resources.PolicyError
		if errors.As(err, &policyErr) && policyErr.Code != "" {
			r.report(policyErr.Code, policy.ID, "routingPolicyRef")
		} else {
			r.report("ROUTING_POLICY_REQUIRED", policy.ID, "routingPolicyRef")
		}
		return nil, true
	}
	routes := make([]Route, 0, len(rules))
	for _, row := range rules {
		var resolvedOutbound resources.Ref
		if row.Outbound.Kind == "" || row.Outbound.ID == "" {
			r.report("MISSING_CATEGORY_BINDING", row.ID, "routingPolicyRef")
		} else {
			resolvedOutbound = r.outbound(row.Outbound, row.ID, "routingPolicyRef")
		}
		route := Route{ID: row.ID, Final: row.Final, Outbound: resolvedOutbound}
		if !row.Final {
			conditions, expanded := r.expandRuleSets(row.RuleSetIDs, row.ID, false)
			if !expanded {
				return nil, false
			}
			route.Conditions = conditions
		}
		routes = append(routes, route)
	}
	return routes, true
}

// resolveDNS flattens the effective DNS definition: every resolver keeps its
// resolved outbound and every match its ordered conditions. ok=false means the
// expansion budget was exhausted.
func (r *policyResolver) resolveDNS(policy *resources.DnsPolicy) (defaultID string, resolvers []Resolver, matches []DNSMatch, ok bool) {
	definition, err := policy.EffectiveDNS()
	if err != nil {
		var policyErr *resources.PolicyError
		if errors.As(err, &policyErr) && policyErr.Code != "" {
			r.report(policyErr.Code, policy.ID, "dnsPolicyRef")
		} else {
			r.report("INVALID_DNS_RESOLVER", policy.ID, "dnsPolicyRef")
		}
		return "", nil, nil, true
	}
	if !definition.Enabled {
		return "", nil, nil, true
	}
	for _, item := range definition.Resolvers {
		var resolvedOutbound resources.Ref
		if item.Outbound == nil || item.Outbound.Kind == "" || item.Outbound.ID == "" {
			r.report("MISSING_RESOLVER_BINDING", item.ID, "dnsPolicyRef")
		} else if item.Outbound.Kind == "builtin" && item.Outbound.ID == "REJECT" {
			r.report("BINDING_MISSING", item.ID, "dnsPolicyRef")
		} else {
			resolvedOutbound = r.outbound(*item.Outbound, item.ID, "dnsPolicyRef")
		}
		resolvers = append(resolvers, Resolver{DNSResolver: item, Outbound: resolvedOutbound})
	}
	for _, item := range definition.Matches {
		subject := item.ID
		if subject == "" && len(item.RuleSetIDs) > 0 {
			subject = item.RuleSetIDs[0]
		}
		conditions, expanded := r.expandRuleSets(item.RuleSetIDs, subject, true)
		if !expanded {
			return "", nil, nil, false
		}
		matches = append(matches, DNSMatch{ID: item.ID, ResolverID: item.ResolverID, Conditions: conditions})
	}
	return definition.DefaultResolverID, resolvers, matches, true
}

// expandRuleSets resolves saved rule-set references in their stored order. A
// repeated reference keeps only its first position; an inline set contributes
// its atoms in their own order at that position.
func (r *policyResolver) expandRuleSets(ids []string, subject string, forDNS bool) ([]RouteCondition, bool) {
	var out []RouteCondition
	seen := make(map[string]bool)
	missingSet := false
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		set, found := r.ruleSets[id]
		if !r.budget.Take(1 + len(set.Atoms)) {
			r.report(resources.ExpansionLimit, id, "rules")
			return nil, false
		}
		if !found {
			missingSet = true
			r.report("MISSING_RULESET_REFERENCE", id, "rules")
			continue
		}
		if forDNS && !set.DNSApplicable() {
			r.report("INVALID_RULE_SCOPE", id, "rules")
			continue
		}
		if domain := set.BuiltinDownloadDomain(r.snapshot.Target.Format); domain != "" {
			if !r.budget.Take(1) {
				r.report(resources.ExpansionLimit, id, "rules")
				return nil, false
			}
			out = append(out, RouteCondition{Kind: ConditionAtom, Atom: &resources.RuleAtom{Kind: "domain", Value: domain}})
		}
		switch set.SourceKind {
		case "manual", "file":
			for i := range set.Atoms {
				out = append(out, RouteCondition{Kind: ConditionAtom, Atom: &set.Atoms[i]})
			}
		case "remote":
			set = r.downloadOverride(set)
			out = append(out, RemoteCondition(set))
		case "geo":
			out = append(out, GeoCondition(set))
		}
	}
	if !missingSet && len(out) == 0 {
		r.report("EMPTY_RULE_SCOPE", subject, "rules")
	}
	return out, true
}

// downloadOverride resolves the download outbound for one remote rule set. A
// configuration-private binding owns the decision; the legacy workspace-global
// field is the read-only fallback so existing workspaces keep compiling. The
// resolved ref travels with the condition, so targets never re-resolve it.
func (r *policyResolver) downloadOverride(set resources.RuleSet) resources.RuleSet {
	ref, explicit := r.bindings[set.ID]
	if !explicit {
		if set.DownloadOutbound == nil {
			return set
		}
		ref = *set.DownloadOutbound
	}
	if resolved, done := r.downloads[set.ID]; done {
		ref = resolved
	} else {
		ref = r.outbound(ref, set.ID, "rules")
		r.downloads[set.ID] = ref
	}
	set.DownloadOutbound = &ref
	return set
}

// resolveRuleSetDownloads exposes the resolved overrides of every rule set this
// configuration actually references. A binding on an unreferenced rule set is
// dormant: it is never validated here and never emits a diagnostic, so a stale
// override cannot block an unrelated edit.
func (r *policyResolver) resolveRuleSetDownloads() map[string]resources.Ref {
	if len(r.downloads) == 0 {
		return nil
	}
	downloads := make(map[string]resources.Ref, len(r.downloads))
	for id, ref := range r.downloads {
		downloads[id] = ref
	}
	return downloads
}

func OutboundTag(ref resources.Ref) string {
	if ref.Kind == "builtin" {
		return ref.ID
	}
	return StableTag(ref.Kind, ref.ID)
}

// StableTag preserves ordinary IDs and encodes all other IDs in a disjoint
// namespace. The result can also be used in comma-separated rules and paths.
func StableTag(prefix, id string) string {
	if strings.ContainsFunc(id, func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-')
	}) {
		id = "_" + hex.EncodeToString([]byte(id))
	}
	return prefix + "-" + id
}

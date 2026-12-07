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
	ResolverID string
	Atoms      []resources.RuleAtom
	Remote     []resources.RuleSet
	Geo        []resources.RuleSet
}

type FullSnapshot struct {
	Snapshot
	Groups            []resources.Group
	Routes            []Route
	Resolvers         []Resolver
	DNSMatches        []DNSMatch
	DefaultResolverID string
	Geo               GeoSettings
}

func ResolvePolicies(config resources.Configuration, routingPolicy *resources.RoutingPolicy, dnsPolicy *resources.DnsPolicy,
	ruleSets map[string]resources.RuleSet, snapshot Snapshot, scope resources.Scope, catalog resources.WorkspaceCatalog) (FullSnapshot, []Diagnostic) {
	out := FullSnapshot{Snapshot: snapshot}
	if snapshot.Target.Format == "uri_base64" {
		return out, nil
	}
	issues := []Diagnostic{}
	report := func(code, id, field string) {
		issues = append(issues, Diagnostic{Code: code, SubjectID: id, TargetID: snapshot.Target.ID, Field: field})
	}
	outbound := func(ref resources.Ref, subject, field string) resources.Ref {
		if ref.Kind == "node" && catalog.Identities[ref.ID].Missing {
			report("MISSING_REFERENCE", ref.ID, field)
			return resources.Ref{}
		}
		switch ref.Kind {
		case "builtin":
			if ref.ID == "DIRECT" || ref.ID == "REJECT" {
				return ref
			}
		case "group":
			if slices.Contains(scope.Groups, ref.ID) {
				return ref
			}
		case "node":
			if slices.Contains(scope.Nodes, ref.ID) {
				return ref
			}
		}
		report("BINDING_MISSING", subject, field)
		return resources.Ref{}
	}
	var budget resources.ExpansionBudget
	// expandRuleSets resolves saved rule-set references in their stored order.
	// A repeated reference keeps only its first position; an inline set
	// contributes its atoms in their own order at that position.
	expandRuleSets := func(ids []string, subject string, forDNS bool) ([]RouteCondition, bool) {
		var out []RouteCondition
		seen := make(map[string]bool)
		missingSet := false
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			set, found := ruleSets[id]
			if !budget.Take(1 + len(set.Atoms)) {
				report(resources.ExpansionLimit, id, "rules")
				return nil, false
			}
			if !found {
				missingSet = true
				report("MISSING_RULESET_REFERENCE", id, "rules")
				continue
			}
			if forDNS && !set.DNSApplicable() {
				report("INVALID_RULE_SCOPE", id, "rules")
				continue
			}
			switch set.SourceKind {
			case "manual", "file":
				for i := range set.Atoms {
					out = append(out, RouteCondition{Kind: ConditionAtom, Atom: &set.Atoms[i]})
				}
			case "remote":
				if set.DownloadOutbound != nil {
					ref := outbound(*set.DownloadOutbound, set.ID, "rules")
					set.DownloadOutbound = &ref
				}
				out = append(out, RemoteCondition(set))
			case "geo":
				out = append(out, GeoCondition(set))
			}
		}
		if !missingSet && len(out) == 0 {
			report("EMPTY_RULE_SCOPE", subject, "rules")
		}
		return out, true
	}
	// splitConditions keeps the DNS matcher's existing typed grouping.
	splitConditions := func(conditions []RouteCondition) ([]resources.RuleAtom, []resources.RuleSet, []resources.RuleSet) {
		var atoms []resources.RuleAtom
		var remote []resources.RuleSet
		var geo []resources.RuleSet
		for _, condition := range conditions {
			switch condition.Kind {
			case ConditionAtom:
				atoms = append(atoms, *condition.Atom)
			case ConditionRemote:
				remote = append(remote, *condition.Set)
			case ConditionGeo:
				geo = append(geo, *condition.Set)
			}
		}
		return atoms, remote, geo
	}
	for _, group := range config.Groups {
		if len(group.Members) == 0 {
			report("EMPTY_GROUP", group.ID, "scope")
		}
		for _, member := range group.Members {
			if member.Kind == "source" && len(catalog.SourceNodes[member.ID]) == 0 {
				report("EMPTY_SOURCE", member.ID, "scope")
			}
		}
		if group.Selected != nil && group.Selected.Kind == "source" && slices.Contains(group.Members, *group.Selected) {
			nodes := catalog.SourceNodes[group.Selected.ID]
			if len(nodes) != 1 {
				report("AMBIGUOUS_FIXED_MEMBER", group.ID, "scope")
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
				cost += len(catalog.SourceNodes[member.ID])
			}
			if !budget.Take(cost) {
				report(resources.ExpansionLimit, group.ID, "scope")
				return FullSnapshot{Snapshot: snapshot}, issues
			}
			if member.Kind != "source" {
				appendMember(member)
				continue
			}
			for _, id := range catalog.SourceNodes[member.ID] {
				appendMember(resources.Ref{Kind: "node", ID: id})
			}
		}
		group.Members = members
		out.Groups = append(out.Groups, group)
	}
	// An unbound routing policy compiles an empty rule set: the configuration
	// intentionally has no routing classification, and only a non-empty ref
	// that is tombstoned/missing stays blocking.
	if config.RoutingPolicyRef != "" {
		if routingPolicy == nil {
			report("MISSING_ROUTING_POLICY", config.RoutingPolicyRef, "routingPolicyRef")
		} else {
			rules, err := routingPolicy.EffectiveRules()
			if err != nil {
				var policyErr *resources.PolicyError
				if errors.As(err, &policyErr) && policyErr.Code != "" {
					report(policyErr.Code, routingPolicy.ID, "routingPolicyRef")
				} else {
					report("ROUTING_POLICY_REQUIRED", routingPolicy.ID, "routingPolicyRef")
				}
			} else {
				for _, row := range rules {
					var resolvedOutbound resources.Ref
					if row.Outbound.Kind == "" || row.Outbound.ID == "" {
						report("MISSING_CATEGORY_BINDING", row.ID, "routingPolicyRef")
					} else {
						resolvedOutbound = outbound(row.Outbound, row.ID, "routingPolicyRef")
					}
					route := Route{ID: row.ID, Final: row.Final, Outbound: resolvedOutbound}
					if !row.Final {
						conditions, expanded := expandRuleSets(row.RuleSetIDs, row.ID, false)
						if !expanded {
							return FullSnapshot{Snapshot: snapshot}, issues
						}
						route.Conditions = conditions
					}
					out.Routes = append(out.Routes, route)
				}
			}
		}
	}
	if config.DnsPolicyRef == "" {
		return out, issues
	}
	if dnsPolicy == nil {
		report("MISSING_DNS_POLICY", config.DnsPolicyRef, "dnsPolicyRef")
		return out, issues
	}
	dnsDef, err := dnsPolicy.EffectiveDNS()
	if err != nil {
		var policyErr *resources.PolicyError
		if errors.As(err, &policyErr) && policyErr.Code != "" {
			report(policyErr.Code, dnsPolicy.ID, "dnsPolicyRef")
		} else {
			report("INVALID_DNS_RESOLVER", dnsPolicy.ID, "dnsPolicyRef")
		}
		return out, issues
	}
	if !dnsDef.Enabled {
		return out, issues
	}
	out.DefaultResolverID = dnsDef.DefaultResolverID
	for _, item := range dnsDef.Resolvers {
		var resolvedOutbound resources.Ref
		if item.Outbound == nil || item.Outbound.Kind == "" || item.Outbound.ID == "" {
			report("MISSING_RESOLVER_BINDING", item.ID, "dnsPolicyRef")
		} else if item.Outbound.Kind == "builtin" && item.Outbound.ID == "REJECT" {
			report("BINDING_MISSING", item.ID, "dnsPolicyRef")
		} else {
			resolvedOutbound = outbound(*item.Outbound, item.ID, "dnsPolicyRef")
		}
		out.Resolvers = append(out.Resolvers, Resolver{DNSResolver: item, Outbound: resolvedOutbound})
	}
	for _, item := range dnsDef.Matches {
		conditions, expanded := expandRuleSets([]string{item.RuleSetID}, item.RuleSetID, true)
		if !expanded {
			return FullSnapshot{Snapshot: snapshot}, issues
		}
		atoms, remote, geo := splitConditions(conditions)
		out.DNSMatches = append(out.DNSMatches, DNSMatch{ResolverID: item.ResolverID, Atoms: atoms, Remote: remote, Geo: geo})
	}
	return out, issues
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

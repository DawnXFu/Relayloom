package generation

import (
	"encoding/hex"
	"slices"
	"strings"

	"relayloom/internal/domain/resources"
)

type Route struct {
	ID       string
	Outbound resources.Ref
	Atoms    []resources.RuleAtom
	Remote   []resources.RuleSet
	Geo      []resources.RuleSet
	Final    bool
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

func ResolvePolicies(config resources.Configuration, snapshot Snapshot, scope resources.Scope, groups resources.GroupGraph,
	rules resources.RuleGraph, routing resources.RoutingPolicy, dns resources.DNSPolicy) (FullSnapshot, []Diagnostic) {
	out := FullSnapshot{Snapshot: snapshot}
	issues := []Diagnostic{}
	report := func(code, id, field string) {
		issues = append(issues, Diagnostic{Code: code, SubjectID: id, TargetID: snapshot.Target.ID, Field: field})
	}
	binding := func(items []resources.Binding, id, field string) resources.Ref {
		for _, item := range items {
			if item.RequirementID != id {
				continue
			}
			ref := item.Outbound
			if groups.Identities[ref.ID].Missing {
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
		}
		report("BINDING_MISSING", id, field)
		return resources.Ref{}
	}
	var budget resources.ExpansionBudget
	conditions := func(ids []string, subject string, forDNS bool) ([]resources.RuleAtom, []resources.RuleSet, []resources.RuleSet, bool) {
		var atoms []resources.RuleAtom
		var remote []resources.RuleSet
		var geo []resources.RuleSet
		seen := make(map[string]bool)
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			scope := rules.ExpandWithBudget(id, &budget)
			if scope.Limited {
				report(resources.ExpansionLimit, id, "rules")
				return nil, nil, nil, false
			}
			if scope.Missing {
				report("MISSING_REFERENCE", id, "rules")
				continue
			}
			set := scope.Set
			if forDNS && !set.DNSApplicable() {
				report("INVALID_RULE_SCOPE", id, "rules")
				continue
			}
			switch set.SourceKind {
			case "manual", "file":
				atoms = append(atoms, set.Atoms...)
			case "remote":
				remote = append(remote, set)
			case "geo":
				geo = append(geo, set)
			}
		}
		if len(atoms) == 0 && len(remote) == 0 && len(geo) == 0 {
			report("EMPTY_RULE_SCOPE", subject, "rules")
		}
		return atoms, remote, geo, true
	}
	for _, id := range scope.Groups {
		group := groups.Groups[id]
		if len(group.Members) == 0 {
			report("EMPTY_GROUP", id, "scope")
		}
		for _, member := range group.Members {
			if member.Kind == "source" && len(groups.SourceNodes[member.ID]) == 0 {
				report("EMPTY_SOURCE", member.ID, "scope")
			}
		}
		if group.Selected != nil && group.Selected.Kind == "source" && slices.Contains(group.Members, *group.Selected) {
			nodes := groups.SourceNodes[group.Selected.ID]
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
				cost += len(groups.SourceNodes[member.ID])
			}
			if !budget.Take(cost) {
				report(resources.ExpansionLimit, id, "scope")
				return FullSnapshot{Snapshot: snapshot}, issues
			}
			if member.Kind != "source" {
				appendMember(member)
				continue
			}
			for _, id := range groups.SourceNodes[member.ID] {
				appendMember(resources.Ref{Kind: "node", ID: id})
			}
		}
		group.Members = members
		out.Groups = append(out.Groups, group)
	}
	if groups.Identities[config.RoutingPolicyID].Missing {
		report("MISSING_REFERENCE", config.RoutingPolicyID, "routingPolicyId")
	} else if routing.ID == "" || routing.ID != config.RoutingPolicyID || len(routing.Classifications) == 0 {
		report("ROUTING_POLICY_REQUIRED", config.ID, "routingPolicyId")
	}
	for _, row := range routing.Classifications {
		route := Route{ID: row.ID, Final: row.Final, Outbound: binding(config.RoutingBindings, row.ID, "routingBindings")}
		if !row.Final {
			atoms, remote, geo, expanded := conditions(row.RuleSetIDs, row.ID, false)
			if !expanded {
				return FullSnapshot{Snapshot: snapshot}, issues
			}
			route.Atoms, route.Remote, route.Geo = atoms, remote, geo
		}
		out.Routes = append(out.Routes, route)
	}
	if config.DNSPolicyID == "" {
		return out, issues
	}
	if dns.ID != config.DNSPolicyID {
		report("MISSING_REFERENCE", config.DNSPolicyID, "dnsPolicyId")
	}
	out.DefaultResolverID = dns.DefaultResolverID
	for _, item := range dns.Resolvers {
		out.Resolvers = append(out.Resolvers, Resolver{DNSResolver: item, Outbound: binding(config.DNSBindings, item.RequirementID, "dnsBindings")})
	}
	for _, item := range dns.Matches {
		atoms, remote, geo, expanded := conditions([]string{item.RuleSetID}, item.RuleSetID, true)
		if !expanded {
			return FullSnapshot{Snapshot: snapshot}, issues
		}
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

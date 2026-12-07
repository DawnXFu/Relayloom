package configurations

import (
	"slices"
	"strconv"

	"relayloom/internal/domain/resources"
)

type BrokenReferenceLocation struct {
	Kind         string `json:"kind"`
	OwnerID      string `json:"ownerId"`
	OwnerName    string `json:"ownerName"`
	ItemID       string `json:"itemId"`
	SafeToRemove bool   `json:"safeToRemove"`
}

type BrokenReferenceGroup struct {
	Target    resources.Ref             `json:"target"`
	Label     string                    `json:"label"`
	Count     int                       `json:"count"`
	Locations []BrokenReferenceLocation `json:"locations"`
}

type referenceEdit struct {
	target   resources.Ref
	location BrokenReferenceLocation
	apply    func(*resources.Ref)
}

func FindBrokenReferences(config resources.Configuration, rp *resources.RoutingPolicy, dp *resources.DnsPolicy, ruleSetIDs map[string]bool, catalogs ...resources.WorkspaceCatalog) []BrokenReferenceGroup {
	groups := []BrokenReferenceGroup{}
	index := map[resources.Ref]int{}
	scanBrokenReferences(&config, rp, dp, ruleSetIDs, referenceCatalog(config, catalogs), func(edit referenceEdit) {
		i, found := index[edit.target]
		if !found {
			i = len(groups)
			index[edit.target] = i
			groups = append(groups, BrokenReferenceGroup{Target: edit.target, Label: referenceLabel(config.Snapshot, edit.target)})
		}
		groups[i].Locations = append(groups[i].Locations, edit.location)
		groups[i].Count++
	})
	return groups
}

func referenceCatalog(config resources.Configuration, catalogs []resources.WorkspaceCatalog) resources.WorkspaceCatalog {
	if config.Snapshot != nil {
		return config.Snapshot.Catalog()
	}
	if len(catalogs) > 0 {
		return catalogs[0]
	}
	return resources.WorkspaceCatalog{}
}

func referenceLabel(snapshot *resources.ConfigurationSnapshot, ref resources.Ref) string {
	if snapshot != nil {
		for _, source := range snapshot.Sources {
			if ref.Kind == "source" && string(source.ID) == ref.ID && source.Name != "" {
				return source.Name
			}
			for _, node := range source.Nodes {
				if ref.Kind == "node" && string(node.ID) == ref.ID && node.Name != "" {
					return node.Name
				}
			}
		}
		if i := snapshot.BindingIndex(ref.Kind, ref.ID); i >= 0 && snapshot.Bindings[i].UpstreamKey != "" {
			return snapshot.Bindings[i].UpstreamKey
		}
	}
	return ref.ID
}

func LiveReference(config resources.Configuration, catalog resources.WorkspaceCatalog, ruleSets map[string]bool, ref resources.Ref) bool {
	switch ref.Kind {
	case "source", "node":
		identity, exists := catalog.Identities[ref.ID]
		if !exists || identity.Missing {
			return false
		}
		if ref.Kind == "source" {
			return identity.Kind == "source"
		}
		return identity.Kind == "proxy_node"
	case "group":
		return slices.ContainsFunc(config.Groups, func(group resources.Group) bool { return group.ID == ref.ID })
	case "rule_set":
		return ruleSets[ref.ID]
	case "builtin":
		return ref.ID == "DIRECT" || ref.ID == "REJECT"
	default:
		return false
	}
}

type memberKey struct {
	group string
	ref   resources.Ref
}

func scanBrokenReferences(config *resources.Configuration, rp *resources.RoutingPolicy, dp *resources.DnsPolicy, ruleSets map[string]bool, catalog resources.WorkspaceCatalog, visit func(referenceEdit)) {
	stale := map[memberKey]bool{}
	if config.Snapshot != nil {
		for _, edge := range config.Snapshot.Edges {
			stale[memberKey{edge.GroupID, edge.Target}] = edge.InvalidatedAt != ""
		}
	}
	missing := func(ref resources.Ref) bool {
		return ref.ID != "" && !LiveReference(*config, catalog, ruleSets, ref)
	}
	for i := range config.Groups {
		group := &config.Groups[i]
		broken := func(ref resources.Ref) bool {
			return stale[memberKey{group.ID, ref}] || missing(ref)
		}
		active := 0
		for _, ref := range group.Members {
			if !broken(ref) {
				active++
			}
		}
		for _, ref := range group.Members {
			if !broken(ref) {
				continue
			}
			selected := group.Mode == "fixed" && group.Selected != nil && *group.Selected == ref
			visit(referenceEdit{ref, BrokenReferenceLocation{"group_member", group.ID, group.Name, "", active > 0 && !selected}, func(replacement *resources.Ref) {
				group.Members = editReferenceList(group.Members, ref, replacement)
			}})
		}
		if group.Mode == "fixed" && group.Selected != nil && broken(*group.Selected) {
			visit(referenceEdit{*group.Selected, BrokenReferenceLocation{"group_fixed", group.ID, group.Name, "", false}, func(replacement *resources.Ref) {
				group.Selected = replacement
			}})
		}
	}
	// Configuration-private download bindings point at a shared workspace rule
	// set and at a private outbound. Either side may be removed independently:
	// dropping the rule-set side deletes the override, dropping the outbound
	// side falls back to automatic download-outbound selection.
	for _, item := range config.RuleSetDownloads {
		if item.RuleSetID != "" && missing(resources.Ref{Kind: "rule_set", ID: item.RuleSetID}) {
			visit(referenceEdit{resources.Ref{Kind: "rule_set", ID: item.RuleSetID}, BrokenReferenceLocation{"ruleset_download_ruleset", config.ID, config.Name, item.RuleSetID, true}, func(replacement *resources.Ref) {
				config.RuleSetDownloads = editRuleSetDownloadTargets(config.RuleSetDownloads, item.RuleSetID, replacement)
			}})
		}
		if missing(item.Outbound) {
			visit(referenceEdit{item.Outbound, BrokenReferenceLocation{"ruleset_download_outbound", config.ID, config.Name, item.RuleSetID, true}, func(replacement *resources.Ref) {
				config.RuleSetDownloads = editRuleSetDownloadOutbound(config.RuleSetDownloads, item.RuleSetID, item.Outbound, replacement)
			}})
		}
	}
	if rp != nil && (rp.Mode == resources.RoutingReplace || rp.Mode == resources.RoutingOverlay) {
		for i := range rp.LocalRules {
			rule := &rp.LocalRules[i]
			if missing(rule.Outbound) {
				visit(referenceEdit{rule.Outbound, BrokenReferenceLocation{"routing_outbound", rp.ID, rule.Name, rule.ID, false}, func(replacement *resources.Ref) {
					rule.Outbound, rule.OutboundHint = *replacement, ""
				}})
			}
			for _, id := range rule.RuleSetIDs {
				ref := resources.Ref{Kind: "rule_set", ID: id}
				if missing(ref) {
					visit(referenceEdit{ref, BrokenReferenceLocation{"routing_ruleset", rp.ID, rule.Name, rule.ID, len(rule.RuleSetIDs) > 1}, func(replacement *resources.Ref) {
						var next *string
						if replacement != nil {
							next = &replacement.ID
						}
						rule.RuleSetIDs = editReferenceList(rule.RuleSetIDs, id, next)
					}})
				}
			}
		}
	}
	if dp != nil && dp.Mode == resources.DNSLocal {
		for i := range dp.LocalDNS.Resolvers {
			resolver := &dp.LocalDNS.Resolvers[i]
			if resolver.Outbound != nil && missing(*resolver.Outbound) {
				visit(referenceEdit{*resolver.Outbound, BrokenReferenceLocation{"dns_outbound", dp.ID, resolver.Name, resolver.ID, false}, func(replacement *resources.Ref) {
					resolver.Outbound = replacement
				}})
			}
		}
		type dnsMatchKey struct {
			resolverID string
			ruleSetID  string
		}
		occurrences := map[dnsMatchKey]int{}
		for i := range dp.LocalDNS.Matches {
			match := &dp.LocalDNS.Matches[i]
			for _, id := range match.RuleSetIDs {
				key := dnsMatchKey{resolverID: match.ResolverID, ruleSetID: id}
				occurrences[key]++
				ref := resources.Ref{Kind: "rule_set", ID: id}
				if missing(ref) {
					itemID := match.ResolverID + "/" + strconv.Itoa(occurrences[key])
					if match.ID != "" {
						itemID = match.ID
					}
					visit(referenceEdit{ref, BrokenReferenceLocation{"dns_ruleset", dp.ID, dp.Name, itemID, len(match.RuleSetIDs) > 1}, func(replacement *resources.Ref) {
						var next *string
						if replacement != nil {
							next = &replacement.ID
						}
						match.RuleSetIDs = editReferenceList(match.RuleSetIDs, id, next)
					}})
				}
			}
		}
	}
}

func editReferenceList[T comparable](values []T, target T, replacement *T) []T {
	result := make([]T, 0, len(values))
	inserted := false
	for _, value := range values {
		if value == target {
			if replacement != nil && !inserted {
				result = append(result, *replacement)
				inserted = true
			}
		} else if replacement == nil || value != *replacement {
			result = append(result, value)
		}
	}
	return result
}

// editRuleSetDownloadTargets deletes the binding whose rule set disappeared, or
// retargets it. A rule set keeps at most one download path: when the
// replacement already owns one, the retargeted duplicate is dropped.
func editRuleSetDownloadTargets(bindings []resources.RuleSetDownloadBinding, ruleSetID string, replacement *resources.Ref) []resources.RuleSetDownloadBinding {
	if replacement != nil && slices.ContainsFunc(bindings, func(binding resources.RuleSetDownloadBinding) bool {
		return binding.RuleSetID == replacement.ID && binding.RuleSetID != ruleSetID
	}) {
		return slices.DeleteFunc(slices.Clone(bindings), func(binding resources.RuleSetDownloadBinding) bool {
			return binding.RuleSetID == ruleSetID
		})
	}
	result := make([]resources.RuleSetDownloadBinding, 0, len(bindings))
	seen := make(map[string]bool, len(bindings))
	for _, binding := range bindings {
		if binding.RuleSetID == ruleSetID {
			if replacement == nil {
				continue
			}
			binding.RuleSetID = replacement.ID
		}
		if seen[binding.RuleSetID] {
			continue
		}
		seen[binding.RuleSetID] = true
		result = append(result, binding)
	}
	return result
}

// editRuleSetDownloadOutbound deletes the override whose outbound disappeared,
// or replaces that outbound.
func editRuleSetDownloadOutbound(bindings []resources.RuleSetDownloadBinding, ruleSetID string, target resources.Ref, replacement *resources.Ref) []resources.RuleSetDownloadBinding {
	result := make([]resources.RuleSetDownloadBinding, 0, len(bindings))
	for _, binding := range bindings {
		if binding.RuleSetID == ruleSetID && binding.Outbound == target {
			if replacement == nil {
				continue
			}
			binding.Outbound = *replacement
		}
		result = append(result, binding)
	}
	return result
}

// ApplyReferenceRepair edits the caller's copies and reports the affected
// policy layers. A fixed selection and its member must be repaired together.
func ApplyReferenceRepair(config *resources.Configuration, rp *resources.RoutingPolicy, dp *resources.DnsPolicy, ruleSets map[string]bool, target resources.Ref, replacement *resources.Ref, locations []BrokenReferenceLocation, catalogs ...resources.WorkspaceCatalog) (skipped []BrokenReferenceLocation, changed, routing, dns bool) {
	config.Groups = slices.Clone(config.Groups)
	config.RuleSetDownloads = slices.Clone(config.RuleSetDownloads)
	if rp != nil {
		rp.LocalRules = slices.Clone(rp.LocalRules)
	}
	if dp != nil {
		dp.LocalDNS.Resolvers = slices.Clone(dp.LocalDNS.Resolvers)
		dp.LocalDNS.Matches = slices.Clone(dp.LocalDNS.Matches)
	}
	var edits []referenceEdit
	scanBrokenReferences(config, rp, dp, ruleSets, referenceCatalog(*config, catalogs), func(edit referenceEdit) {
		if edit.target == target {
			edits = append(edits, edit)
		}
	})
	matches := func(loc BrokenReferenceLocation) bool {
		return len(locations) == 0 || slices.ContainsFunc(locations, func(selected BrokenReferenceLocation) bool {
			return loc.Kind == selected.Kind && loc.OwnerID == selected.OwnerID && loc.ItemID == selected.ItemID
		})
	}
	fixed := map[string]bool{}
	if replacement != nil && len(locations) > 0 {
		for _, edit := range edits {
			loc := edit.location
			if (loc.Kind == "group_member" || loc.Kind == "group_fixed") && matches(loc) {
				fixed[loc.OwnerID] = true
			}
		}
	}
	replaced := map[string]bool{}
	for _, edit := range edits {
		loc := edit.location
		if !matches(loc) && !(fixed[loc.OwnerID] && (loc.Kind == "group_member" || loc.Kind == "group_fixed")) {
			continue
		}
		if replacement == nil && !loc.SafeToRemove {
			inlineMember := len(locations) > 0 && loc.Kind == "group_member" && slices.ContainsFunc(config.Groups, func(g resources.Group) bool {
				return g.ID == loc.OwnerID && len(g.Members) > 1 &&
					(g.Mode != "fixed" || g.Selected == nil || *g.Selected != target)
			})
			if !inlineMember {
				skipped = append(skipped, loc)
				continue
			}
		}
		edit.apply(replacement)
		changed = true
		switch loc.Kind {
		case "group_member":
			replaced[loc.OwnerID] = true
		case "routing_outbound", "routing_ruleset":
			routing = true
		case "dns_outbound", "dns_ruleset":
			dns = true
		}
	}
	if config.Snapshot != nil && replacement != nil && len(replaced) > 0 {
		config.Snapshot.Edges = slices.DeleteFunc(slices.Clone(config.Snapshot.Edges), func(edge resources.MemberEdge) bool {
			return replaced[edge.GroupID] && edge.Target == *replacement && edge.InvalidatedAt != ""
		})
	}
	return
}

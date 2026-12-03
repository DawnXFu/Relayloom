package resources

import "errors"

var (
	ErrConfigurationSnapshot = errors.New("configuration refresh requires committed and incoming snapshots")
	ErrConfigurationCycle    = errors.New("configuration refresh would create a group cycle")
)

// MergeUpstreamDefinitions applies a fully fetched and parsed subscription to
// its configuration. The caller has reconciled sources and mapped incoming
// references to final local identities before calling. Identity bindings remain
// available for matching even when the corresponding definition is absent.
func MergeUpstreamDefinitions(previous, incoming Configuration, at string) (Configuration, error) {
	if previous.Snapshot == nil || incoming.Snapshot == nil {
		return Configuration{}, ErrConfigurationSnapshot
	}
	result := previous
	snapshot := *incoming.Snapshot
	result.Snapshot = &snapshot
	result.Scope = incoming.Scope
	bindings := make(map[Ref]UpstreamBinding, len(snapshot.Bindings))
	for _, binding := range snapshot.Bindings {
		bindings[Ref{Kind: binding.Kind, ID: binding.LocalID}] = binding
	}
	result.Groups = mergeManagedResources("group", previous.Groups, incoming.Groups, bindings, func(g Group) string { return g.ID })
	result.RuleSets = mergeManagedResources("rule_set", previous.RuleSets, incoming.RuleSets, bindings, func(r RuleSet) string { return r.ID })
	groupMap := make(map[string]Group, len(result.Groups))
	for _, group := range result.Groups {
		groupMap[group.ID] = group
	}
	for id := range groupMap {
		if hasGroupCycle(groupMap, id) {
			return Configuration{}, ErrConfigurationCycle
		}
	}
	policy := previous.Snapshot.Policy
	policy.SubscriptionRouting = mergeSubscriptionRouting(policy.SubscriptionRouting, incoming.Routing, bindings)
	policy.SubscriptionDNS = incoming.DNS
	snapshot.Policy = policy
	var err error
	result.Routing, err = policy.EffectiveRouting()
	if err != nil {
		return Configuration{}, err
	}
	result.DNS, err = policy.EffectiveDNS()
	if err != nil {
		return Configuration{}, err
	}
	snapshot.Edges = mergeMemberEdges(previous.Snapshot.Edges, incoming.Snapshot.Edges, groupMap, bindings)
	InvalidateConfigurationMembers(&result, at)
	return result, nil
}

func mergeManagedResources[T any](kind string, previous, incoming []T, bindings map[Ref]UpstreamBinding, id func(T) string) []T {
	old := make(map[string]T, len(previous))
	for _, resource := range previous {
		old[id(resource)] = resource
	}
	result := make([]T, 0, len(previous)+len(incoming))
	for _, resource := range incoming {
		key := id(resource)
		binding, known := bindings[Ref{Kind: kind, ID: key}]
		if !binding.Suppressed {
			if prior, ok := old[key]; ok && known && !binding.Managed {
				resource = prior
			}
			result = append(result, resource)
		}
		delete(old, key)
	}
	for _, resource := range previous {
		key := id(resource)
		if _, unmatched := old[key]; unmatched {
			binding := bindings[Ref{Kind: kind, ID: key}]
			if !binding.Managed && !binding.Suppressed {
				result = append(result, resource)
			}
		}
	}
	return result
}

func mergeSubscriptionRouting(previous, incoming EmbeddedRouting, bindings map[Ref]UpstreamBinding) EmbeddedRouting {
	rules := mergeManagedResources("routing_rule", previous.Rules, incoming.Rules, bindings, func(r RoutingRule) string { return r.ID })
	var fallback *RoutingRule
	merged := make([]RoutingRule, 0, len(rules))
	for _, rule := range rules {
		if !rule.Final {
			merged = append(merged, rule)
			continue
		}
		if fallback == nil || !bindings[Ref{Kind: "routing_rule", ID: rule.ID}].Managed {
			fallback = &rule
		}
	}
	if fallback != nil {
		merged = append(merged, *fallback)
	}
	return EmbeddedRouting{Rules: merged}
}

func mergeMemberEdges(previous, incoming []MemberEdge, groups map[string]Group, bindings map[Ref]UpstreamBinding) []MemberEdge {
	result := make([]MemberEdge, 0, len(previous)+len(incoming))
	incomingGroups := make(map[string]bool, len(groups))
	for _, edge := range incoming {
		if _, found := groups[edge.GroupID]; found && bindings[Ref{Kind: "group", ID: edge.GroupID}].Managed {
			incomingGroups[edge.GroupID] = true
			result = append(result, edge)
		}
	}
	for _, edge := range previous {
		if _, found := groups[edge.GroupID]; !found {
			continue
		}
		if !incomingGroups[edge.GroupID] && !bindings[Ref{Kind: "group", ID: edge.GroupID}].Managed {
			result = append(result, edge)
		}
	}
	return result
}

// InvalidateConfigurationMembers applies sticky invalidation to manual groups
// after a source update, subscription update, or explicit resource removal.
// Subscription-managed groups keep following their upstream declarations.
func InvalidateConfigurationMembers(config *Configuration, at string) {
	snapshot := config.Snapshot
	if snapshot == nil {
		return
	}
	catalog := snapshot.Catalog()
	groups := make(map[string]bool, len(config.Groups))
	for _, group := range config.Groups {
		groups[group.ID] = true
	}
	managed := make(map[string]bool, len(config.Groups))
	for _, binding := range snapshot.Bindings {
		if binding.Kind == "group" && binding.Managed {
			managed[binding.LocalID] = true
		}
	}
	missing := make(map[Ref]bool)
	for _, edge := range snapshot.Edges {
		switch edge.Target.Kind {
		case "node", "source":
			i, exists := catalog.Identities[edge.Target.ID]
			missing[edge.Target] = !exists || i.Missing
		case "group":
			missing[edge.Target] = !groups[edge.Target.ID]
		}
	}
	edges := InvalidateMemberEdges(snapshot.Edges, missing, at)
	for index, edge := range snapshot.Edges {
		if managed[edge.GroupID] {
			edges[index] = edge
		}
	}
	snapshot.Edges = edges
}

package resources

import (
	"errors"
	"maps"
)

var (
	ErrConfigurationSnapshot = errors.New("configuration refresh requires committed and incoming snapshots")
	ErrConfigurationCycle    = errors.New("configuration refresh would create a group cycle")
)

// MergeUpstreamDefinitions applies a fully fetched and parsed subscription to
// its configuration's private objects (groups, edges, scope, bindings).
// Workspace-level RoutingPolicy, DnsPolicy, and RuleSets are merged separately.
func MergeUpstreamDefinitions(previous, incoming Configuration, at string) (Configuration, error) {
	if previous.Snapshot == nil || incoming.Snapshot == nil {
		return Configuration{}, ErrConfigurationSnapshot
	}
	result := previous
	result.CategoryBindings = maps.Clone(previous.CategoryBindings)
	if result.CategoryBindings == nil && len(incoming.CategoryBindings) > 0 {
		result.CategoryBindings = make(map[string]Ref, len(incoming.CategoryBindings))
	}
	for k, ref := range incoming.CategoryBindings {
		if _, exists := result.CategoryBindings[k]; !exists {
			result.CategoryBindings[k] = ref
		}
	}
	result.ResolverOutboundBindings = maps.Clone(previous.ResolverOutboundBindings)
	if result.ResolverOutboundBindings == nil && len(incoming.ResolverOutboundBindings) > 0 {
		result.ResolverOutboundBindings = make(map[string]Ref, len(incoming.ResolverOutboundBindings))
	}
	for k, ref := range incoming.ResolverOutboundBindings {
		if _, exists := result.ResolverOutboundBindings[k]; !exists {
			result.ResolverOutboundBindings[k] = ref
		}
	}
	snapshot := *incoming.Snapshot
	result.Snapshot = &snapshot
	result.Scope = incoming.Scope
	bindings := make(map[Ref]UpstreamBinding, len(snapshot.Bindings))
	for _, binding := range snapshot.Bindings {
		bindings[Ref{Kind: binding.Kind, ID: binding.LocalID}] = binding
	}
	result.Groups = mergeManagedResources("group", previous.Groups, incoming.Groups, bindings, func(g Group) string { return g.ID })
	groupMap := make(map[string]Group, len(result.Groups))
	for _, group := range result.Groups {
		groupMap[group.ID] = group
	}
	for id := range groupMap {
		if hasGroupCycle(groupMap, id) {
			return Configuration{}, ErrConfigurationCycle
		}
	}
	snapshot.Edges = mergeMemberEdges(previous.Snapshot.Edges, incoming.Snapshot.Edges, groupMap, bindings)
	result.InvalidateMembers(at)
	return result, nil
}

// MergeRoutingPolicySubscription updates SubscriptionRules on a workspace
// RoutingPolicy from its owning configuration refresh without touching LocalRules.
func MergeRoutingPolicySubscription(previous RoutingPolicy, incoming []RoutingRule, bindings map[Ref]UpstreamBinding, origin *PolicyOrigin, updatedAt string) (RoutingPolicy, error) {
	result := previous
	result.SubscriptionRules = mergeSubscriptionRules(previous.SubscriptionRules, incoming, bindings)
	if hasDuplicateRuleIDsAcrossLayers(result.LocalRules, result.SubscriptionRules) {
		return RoutingPolicy{}, &PolicyError{Code: "DUPLICATE_POLICY_ITEM_ID", Err: ErrDuplicateItemID}
	}
	if origin != nil {
		copiedOrigin := *origin
		copiedOrigin.UpdatedAt = updatedAt
		result.Origin = &copiedOrigin
	}
	result.UpdatedAt = updatedAt
	return result, nil
}

// MergeDnsPolicySubscription updates SubscriptionDNS on a workspace DnsPolicy
// from its owning configuration refresh without touching LocalDNS.
func MergeDnsPolicySubscription(previous DnsPolicy, incoming DNSDefinition, origin *PolicyOrigin, updatedAt string) (DnsPolicy, error) {
	result := previous
	result.SubscriptionDNS = incoming
	if hasDuplicateResolverIDsAcrossLayers(result.LocalDNS.Resolvers, result.SubscriptionDNS.Resolvers) {
		return DnsPolicy{}, &PolicyError{Code: "DUPLICATE_POLICY_ITEM_ID", Err: ErrDuplicateItemID}
	}
	if origin != nil {
		copiedOrigin := *origin
		copiedOrigin.UpdatedAt = updatedAt
		result.Origin = &copiedOrigin
	}
	result.UpdatedAt = updatedAt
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

func mergeSubscriptionRules(previous, incoming []RoutingRule, bindings map[Ref]UpstreamBinding) []RoutingRule {
	rules := mergeManagedResources("routing_rule", previous, incoming, bindings, func(r RoutingRule) string { return r.ID })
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
	return merged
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

// ReplaceGroups swaps the aggregate's group list and refreshes the derived
// member edges in one step, so callers cannot forget the invalidation.
func (c *Configuration) ReplaceGroups(groups []Group, at string) {
	c.Groups = groups
	c.InvalidateMembers(at)
}

// InvalidateConfigurationMembers is retained for callers that still pass the
// aggregate explicitly; new code should use (*Configuration).InvalidateMembers.
func InvalidateConfigurationMembers(config *Configuration, at string) {
	config.InvalidateMembers(at)
}

// InvalidateMembers applies sticky invalidation to manual groups after a
// source update, subscription update, or explicit resource removal.
// Subscription-managed groups keep following their upstream declarations.
func (c *Configuration) InvalidateMembers(at string) {
	snapshot := c.Snapshot
	if snapshot == nil {
		return
	}
	catalog := snapshot.Catalog()
	groups := make(map[string]bool, len(c.Groups))
	for _, group := range c.Groups {
		groups[group.ID] = true
	}
	managed := make(map[string]bool, len(c.Groups))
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

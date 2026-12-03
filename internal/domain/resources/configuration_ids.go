package resources

// Reconnect rewrites relationships after copying or matching declarations.
// Missing references keep their identity unless the allocator assigned a copy.
func (c *Configuration) Reconnect(ids map[string]string) {
	replace := func(id string) string {
		if next := ids[id]; next != "" {
			return next
		}
		return id
	}
	replaceRef := func(ref Ref) Ref {
		if ref.Kind != "builtin" {
			ref.ID = replace(ref.ID)
		}
		return ref
	}
	changeRouting := func(routing *EmbeddedRouting) {
		for i := range routing.Rules {
			rule := &routing.Rules[i]
			rule.ID, rule.Outbound = replace(rule.ID), replaceRef(rule.Outbound)
			for j, id := range rule.RuleSetIDs {
				rule.RuleSetIDs[j] = replace(id)
			}
		}
	}
	changeDNS := func(dns *EmbeddedDNS) {
		dns.DefaultResolverID = replace(dns.DefaultResolverID)
		for i := range dns.Resolvers {
			item := &dns.Resolvers[i]
			item.ID, item.BootstrapID, item.Outbound = replace(item.ID), replace(item.BootstrapID), replaceRef(item.Outbound)
		}
		for i := range dns.Matches {
			item := &dns.Matches[i]
			item.RuleSetID, item.ResolverID = replace(item.RuleSetID), replace(item.ResolverID)
		}
	}
	c.ID = replace(c.ID)
	for i, ref := range c.Scope {
		c.Scope[i] = replaceRef(ref)
	}
	for i := range c.Groups {
		group := &c.Groups[i]
		group.ID = replace(group.ID)
		for j, ref := range group.Members {
			group.Members[j] = replaceRef(ref)
		}
		if group.Selected != nil {
			ref := replaceRef(*group.Selected)
			group.Selected = &ref
		}
	}
	for i := range c.RuleSets {
		c.RuleSets[i].ID = replace(c.RuleSets[i].ID)
		if c.RuleSets[i].DownloadOutbound != nil {
			ref := replaceRef(*c.RuleSets[i].DownloadOutbound)
			c.RuleSets[i].DownloadOutbound = &ref
		}
	}
	changeRouting(&c.Routing)
	changeDNS(&c.DNS)
	for i := range c.Targets {
		c.Targets[i].ID = replace(c.Targets[i].ID)
	}
	for i := range c.ConnectionPreferences {
		item := &c.ConnectionPreferences[i]
		item.TargetID, item.NodeID, item.DefinitionID = replace(item.TargetID), replace(item.NodeID), replace(item.DefinitionID)
	}
	if s := c.Snapshot; s != nil {
		if s.Origin != nil {
			s.Origin.ID = OriginID(replace(string(s.Origin.ID)))
		}
		for i := range s.Sources {
			item := &s.Sources[i]
			item.ID = SourceID(replace(string(item.ID)))
			for j := range item.Nodes {
				node := &item.Nodes[j]
				node.ID, node.DefinitionID = NodeID(replace(string(node.ID))), replace(node.DefinitionID)
			}
		}
		for i := range s.Bindings {
			s.Bindings[i].LocalID = replace(s.Bindings[i].LocalID)
		}
		for i := range s.Edges {
			edge := &s.Edges[i]
			edge.ID, edge.GroupID, edge.Target = MemberID(replace(string(edge.ID))), replace(edge.GroupID), replaceRef(edge.Target)
		}
		changeRouting(&s.Policy.SubscriptionRouting)
		changeRouting(&s.Policy.LocalRouting)
		changeDNS(&s.Policy.SubscriptionDNS)
		changeDNS(&s.Policy.LocalDNS)
	}
}

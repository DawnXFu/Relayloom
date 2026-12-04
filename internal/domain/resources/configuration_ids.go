package resources

// Reconnect rewrites private relationships after copying or matching
// declarations. Workspace-level RoutingPolicyRef, DnsPolicyRef, and
// CategoryID/ResolverID keys stay shared; binding target values are remapped
// to newly allocated private groups/nodes.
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
	if len(c.CategoryBindings) > 0 {
		next := make(map[string]Ref, len(c.CategoryBindings))
		for categoryID, ref := range c.CategoryBindings {
			next[categoryID] = replaceRef(ref)
		}
		c.CategoryBindings = next
	}
	if len(c.ResolverOutboundBindings) > 0 {
		next := make(map[string]Ref, len(c.ResolverOutboundBindings))
		for resolverID, ref := range c.ResolverOutboundBindings {
			next[resolverID] = replaceRef(ref)
		}
		c.ResolverOutboundBindings = next
	}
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
			switch s.Bindings[i].Kind {
			case "group", "source", "node":
				s.Bindings[i].LocalID = replace(s.Bindings[i].LocalID)
			}
		}
		for i := range s.Edges {
			edge := &s.Edges[i]
			edge.ID, edge.GroupID, edge.Target = MemberID(replace(string(edge.ID))), replace(edge.GroupID), replaceRef(edge.Target)
		}
	}
}

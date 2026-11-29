package resources

import "slices"

// DependencyGraph holds persistent ownership and reverse references. IDs are
// workspace-wide. Missing identities remain available for resolving saved refs.
type DependencyGraph struct {
	Identities map[string]Identity
	References []Reference
}

type Reference struct {
	Dependent string
	Target    string
}

type DeletionImpact struct {
	Owned      []Ref
	Dependents []Ref
}

// OwnershipCascade only follows single-parent ownership. Extra roots may be
// supplied when source reconciliation independently removes nodes or definitions.
func (g DependencyGraph) OwnershipCascade(roots ...string) []Ref {
	children := make(map[string][]string)
	for id, identity := range g.Identities {
		if identity.Owner != "" && !identity.Missing {
			children[identity.Owner] = append(children[identity.Owner], id)
		}
	}
	var result []Ref
	seen := make(map[string]bool)
	queue := slices.Clone(roots)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		identity, exists := g.Identities[id]
		if !exists || identity.Missing || seen[id] {
			continue
		}
		seen[id] = true
		result = append(result, Ref{Kind: identity.Kind, ID: id})
		queue = append(queue, children[id]...)
	}
	slices.SortFunc(result, compareDependencyIDs)
	return result
}

func (g DependencyGraph) DeletionImpact(roots ...string) DeletionImpact {
	owned := g.OwnershipCascade(roots...)
	ids := make([]string, 0, len(owned))
	for _, item := range owned {
		ids = append(ids, item.ID)
	}
	return DeletionImpact{Owned: owned, Dependents: g.Dependents(ids...)}
}

// Dependents traverses references transitively, excluding the starting objects.
func (g DependencyGraph) Dependents(ids ...string) []Ref {
	reverse := make(map[string][]string)
	for _, edge := range g.References {
		reverse[edge.Target] = append(reverse[edge.Target], edge.Dependent)
	}
	for id, row := range g.Identities {
		switch row.Kind {
		case "proxy_group":
			// Configurations implicitly include their live private groups.
			if row.Owner != "" && !row.Missing {
				reverse[id] = append(reverse[id], row.Owner)
			}
		case "proxy_node":
			// Source references expand to their logical nodes.
			if !row.Missing {
				reverse[id] = append(reverse[id], row.Owner)
			}
		}
	}
	result := make([]Ref, 0)
	seen := make(map[string]bool, len(ids))
	queue := slices.Clone(ids)
	for _, id := range queue {
		seen[id] = true
	}
	for len(queue) > 0 {
		target := queue[0]
		queue = queue[1:]
		for _, id := range reverse[target] {
			identity, exists := g.Identities[id]
			if !exists || identity.Missing || seen[id] {
				continue
			}
			seen[id] = true
			queue = append(queue, id)
			switch identity.Kind {
			case "proxy_group", "rule_set", "routing_policy", "dns_policy", "configuration":
				result = append(result, Ref{Kind: identity.Kind, ID: id})
			}
		}
	}
	slices.SortFunc(result, compareDependencyIDs)
	return result
}

func compareDependencyIDs(a, b Ref) int {
	if a.ID < b.ID {
		return -1
	}
	if a.ID > b.ID {
		return 1
	}
	return 0
}

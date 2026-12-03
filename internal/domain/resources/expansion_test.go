package resources

import (
	"strconv"
	"testing"
)

func TestNestedExpansionStopsAtEdgeBudget(t *testing.T) {
	catalog, groups := expansionFixture()
	rootGroup := Ref{Kind: "group", ID: "0"}
	if got := expandRefs(catalog, groups, []Ref{rootGroup}); got.Limited || len(got.Nodes) != 1 || len(got.Groups) != fixtureDepth {
		t.Fatalf("group expansion at limit: limited=%v nodes=%d groups=%d", got.Limited, len(got.Nodes), len(got.Groups))
	}
	last := fixtureDepth - 1
	groups[last].Members = append(groups[last].Members, Ref{Kind: "node", ID: "leaf"})
	if got := expandRefs(catalog, groups, []Ref{rootGroup}); !got.Limited || len(got.Nodes)+len(got.Groups)+len(got.Missing) != 0 {
		t.Fatal("over-budget group returned a partial or usable expansion")
	}
}

func BenchmarkNestedGroupExpansion(b *testing.B) {
	catalog, groups := expansionFixture()
	for b.Loop() {
		if expandRefs(catalog, groups, []Ref{{Kind: "group", ID: "0"}}).Limited {
			b.Fatal("fixture unexpectedly exceeds limit")
		}
	}
}

const fixtureDepth = 447

// A dense DAG visits shared descendants once, but still charges each edge.
// The first few ancestors also reference the same leaf.
func expansionFixture() (WorkspaceCatalog, []Group) {
	catalog := WorkspaceCatalog{Identities: map[string]Identity{"leaf": {Kind: "proxy_node"}}}
	groups := make([]Group, 0, fixtureDepth)
	const leafEdges = MaxExpansionEdges - fixtureDepth*(fixtureDepth-1)/2 - 1 // The root also costs one.
	for index := range fixtureDepth {
		id := strconv.Itoa(index)
		members := make([]Ref, 0, fixtureDepth-index)
		for next := index + 1; next < fixtureDepth; next++ {
			child := strconv.Itoa(next)
			members = append(members, Ref{Kind: "group", ID: child})
		}
		if index < leafEdges {
			members = append(members, Ref{Kind: "node", ID: "leaf"})
		}
		groups = append(groups, Group{ID: id, Name: "Group " + id, Mode: "select", Members: members})
	}
	return catalog, groups
}

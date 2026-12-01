package resources

import (
	"strconv"
	"testing"
)

func TestNestedExpansionStopsAtEdgeBudget(t *testing.T) {
	group := expansionFixture()
	rootGroup := Ref{Kind: "group", ID: "0"}
	if got := group.Expand([]Ref{rootGroup}); got.Limited || len(got.Nodes) != 1 || len(got.Groups) != fixtureDepth {
		t.Fatalf("group expansion at limit: limited=%v nodes=%d groups=%d", got.Limited, len(got.Nodes), len(got.Groups))
	}
	last := strconv.Itoa(fixtureDepth - 1)
	lastGroup := group.Groups[last]
	lastGroup.Members = append(lastGroup.Members, Ref{Kind: "node", ID: "leaf"})
	group.Groups[last] = lastGroup
	if got := group.Expand([]Ref{rootGroup}); !got.Limited || len(got.Nodes)+len(got.Groups)+len(got.Missing) != 0 {
		t.Fatal("over-budget group returned a partial or usable expansion")
	}
}

func BenchmarkNestedGroupExpansion(b *testing.B) {
	group := expansionFixture()
	for b.Loop() {
		if group.Expand([]Ref{{Kind: "group", ID: "0"}}).Limited {
			b.Fatal("fixture unexpectedly exceeds limit")
		}
	}
}

const fixtureDepth = 447

// A dense DAG visits shared descendants once, but still charges each edge.
// The first few ancestors also reference the same leaf.
func expansionFixture() GroupGraph {
	group := GroupGraph{Groups: map[string]Group{}, Identities: map[string]Identity{"leaf": {Kind: "proxy_node"}}}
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
		group.Groups[id] = Group{ID: id, Members: members}
		group.Identities[id] = Identity{Kind: "proxy_group"}
	}
	return group
}

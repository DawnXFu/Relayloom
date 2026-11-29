package resources

import (
	"strconv"
	"testing"
)

func TestNestedExpansionStopsAtEdgeBudget(t *testing.T) {
	group, rule := expansionFixture()
	rootGroup := Ref{Kind: "group", ID: "0"}
	if got := group.Expand([]Ref{rootGroup}); got.Limited || len(got.Nodes) != 1 || len(got.Groups) != fixtureDepth {
		t.Fatalf("group expansion at limit: limited=%v nodes=%d groups=%d", got.Limited, len(got.Nodes), len(got.Groups))
	}
	if got := rule.Expand("0"); got.Limited || len(got.Nodes) != 1 || !got.DNSApplicable {
		t.Fatalf("rule expansion at limit: limited=%v nodes=%d DNS=%v", got.Limited, len(got.Nodes), got.DNSApplicable)
	}
	last := strconv.Itoa(fixtureDepth - 1)
	lastGroup := group.Groups[last]
	lastGroup.Members = append(lastGroup.Members, Ref{Kind: "node", ID: "leaf"})
	group.Groups[last] = lastGroup
	if got := group.Expand([]Ref{rootGroup}); !got.Limited || len(got.Nodes)+len(got.Groups)+len(got.Missing) != 0 {
		t.Fatal("over-budget group returned a partial or usable expansion")
	}
	lastSet := rule.Sets[last]
	lastSet.Members = append(lastSet.Members, Ref{Kind: "rule_node", ID: "leaf"})
	rule.Sets[last] = lastSet
	if got := rule.Expand("0"); !got.Limited || got.DNSApplicable || len(got.Nodes)+len(got.Missing) != 0 {
		t.Fatal("over-budget rule set returned a partial or usable expansion")
	}
}

func BenchmarkNestedExpansion(b *testing.B) {
	group, rule := expansionFixture()
	b.Run("groups-100k-edges", func(b *testing.B) {
		for b.Loop() {
			if group.Expand([]Ref{{Kind: "group", ID: "0"}}).Limited {
				b.Fatal("fixture unexpectedly exceeds limit")
			}
		}
	})
	b.Run("rules-100k-edges", func(b *testing.B) {
		for b.Loop() {
			if rule.Expand("0").Limited {
				b.Fatal("fixture unexpectedly exceeds limit")
			}
		}
	})
}

const fixtureDepth = 447

// A dense DAG visits shared descendants once, but still charges each edge.
// The first few ancestors also reference the same leaf.
func expansionFixture() (GroupGraph, RuleGraph) {
	group := GroupGraph{Groups: map[string]Group{}, Identities: map[string]Identity{"leaf": {Kind: "proxy_node"}}}
	rule := RuleGraph{Sets: map[string]RuleSet{}, Nodes: map[string]RuleNode{"leaf": {ID: "leaf"}}}
	const leafEdges = MaxExpansionEdges - fixtureDepth*(fixtureDepth-1)/2 - 1 // The root also costs one.
	for index := range fixtureDepth {
		id := strconv.Itoa(index)
		members := make([]Ref, 0, fixtureDepth-index)
		rules := make([]Ref, 0, fixtureDepth-index)
		for next := index + 1; next < fixtureDepth; next++ {
			child := strconv.Itoa(next)
			members = append(members, Ref{Kind: "group", ID: child})
			rules = append(rules, Ref{Kind: "rule_set", ID: child})
		}
		if index < leafEdges {
			members = append(members, Ref{Kind: "node", ID: "leaf"})
			rules = append(rules, Ref{Kind: "rule_node", ID: "leaf"})
		}
		group.Groups[id] = Group{ID: id, Members: members}
		group.Identities[id] = Identity{Kind: "proxy_group"}
		rule.Sets[id] = RuleSet{ID: id, Members: rules}
	}
	return group, rule
}

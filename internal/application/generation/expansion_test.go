package generation

import (
	"testing"

	"relayloom/internal/domain/resources"
)

func TestRuleExpansionBudgetAppliesAcrossClassifications(t *testing.T) {
	atoms := make([]resources.RuleAtom, 10_000)
	for i := range atoms {
		atoms[i] = resources.RuleAtom{Kind: "suffix", Value: "fixture.example"}
	}
	graph := resources.RuleGraph{
		Sets: map[string]resources.RuleSet{"set": {Members: []resources.Ref{{Kind: "rule_node", ID: "node"}}}},
		Nodes: map[string]resources.RuleNode{
			"node": {ID: "node", Atoms: atoms},
		},
	}
	outbound := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	config := resources.Configuration{RoutingPolicyID: "policy"}
	routing := resources.RoutingPolicy{ID: "policy"}
	for i := range 10 {
		id := string(rune('a' + i))
		routing.Classifications = append(routing.Classifications, resources.Classification{ID: id, RuleSetIDs: []string{"set"}})
		config.RoutingBindings = append(config.RoutingBindings, resources.Binding{RequirementID: id, Outbound: outbound})
	}
	routing.Classifications = append(routing.Classifications, resources.Classification{ID: "final", Final: true})
	config.RoutingBindings = append(config.RoutingBindings, resources.Binding{RequirementID: "final", Outbound: outbound})
	snapshot := Snapshot{Target: resources.Target{ID: "target", Format: "mihomo"}}
	got, issues := ResolvePolicies(config, snapshot, resources.Scope{}, resources.GroupGraph{}, graph, routing, resources.DNSPolicy{})
	if len(issues) != 1 || issues[0].Code != resources.ExpansionLimit || issues[0].TargetID != "target" || len(got.Routes) != 0 {
		t.Fatalf("over-budget target retained a partial policy or lacks a diagnostic: routes=%d issues=%v", len(got.Routes), issues)
	}
}

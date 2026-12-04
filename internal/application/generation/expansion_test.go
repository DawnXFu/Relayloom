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
	outbound := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	ruleSets := map[string]resources.RuleSet{
		"set": {ID: "set", SourceKind: "manual", Atoms: atoms},
	}
	routing := resources.RoutingPolicy{
		ID:   "rp-1",
		Name: "Policy",
		Mode: resources.RoutingReplace,
	}
	bindings := make(map[string]resources.Ref)
	for i := range 10 {
		id := string(rune('a' + i))
		routing.LocalRules = append(routing.LocalRules, resources.RoutingRule{
			ID: id, RuleSetIDs: []string{"set"},
		})
		bindings[id] = outbound
	}
	routing.LocalRules = append(routing.LocalRules, resources.RoutingRule{
		ID: "final", Final: true,
	})
	bindings["final"] = outbound
	config := resources.Configuration{
		ID:               "cfg-1",
		RoutingPolicyRef: routing.ID,
		CategoryBindings: bindings,
	}
	snapshot := Snapshot{Target: resources.Target{ID: "target", Format: "mihomo"}}
	got, issues := ResolvePolicies(config, &routing, nil, ruleSets, snapshot, resources.Scope{}, resources.WorkspaceCatalog{})
	if len(issues) != 1 || issues[0].Code != resources.ExpansionLimit || issues[0].TargetID != "target" || len(got.Routes) != 0 {
		t.Fatalf("over-budget target retained a partial policy or lacks a diagnostic: routes=%d issues=%v", len(got.Routes), issues)
	}
}

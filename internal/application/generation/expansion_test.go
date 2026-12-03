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
	config := resources.Configuration{
		RuleSets: []resources.RuleSet{{ID: "set", SourceKind: "manual", Atoms: atoms}},
	}
	for i := range 10 {
		id := string(rune('a' + i))
		config.Routing.Rules = append(config.Routing.Rules, resources.RoutingRule{
			ID: id, RuleSetIDs: []string{"set"}, Outbound: outbound,
		})
	}
	config.Routing.Rules = append(config.Routing.Rules, resources.RoutingRule{
		ID: "final", Outbound: outbound, Final: true,
	})
	snapshot := Snapshot{Target: resources.Target{ID: "target", Format: "mihomo"}}
	got, issues := ResolvePolicies(config, snapshot, resources.Scope{}, resources.WorkspaceCatalog{})
	if len(issues) != 1 || issues[0].Code != resources.ExpansionLimit || issues[0].TargetID != "target" || len(got.Routes) != 0 {
		t.Fatalf("over-budget target retained a partial policy or lacks a diagnostic: routes=%d issues=%v", len(got.Routes), issues)
	}
}

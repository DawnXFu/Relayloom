package desktop

import (
	"path/filepath"
	"slices"
	"testing"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func TestRuleLibraryPreservesRemoteDefinitionAndMissingReferences(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	service, policies, configs := NewResourcesService(host), NewPoliciesService(host), NewConfigService(host)
	remote := resources.RemoteRule{URL: "https://rules.example/domains.list", Format: "mihomo_text", MatchKind: "domain"}
	node := service.SaveRuleNode(ctx, RuleNodeDraft{Name: "Original", SourceKind: "remote", Remote: &remote})
	if !node.OK {
		t.Fatalf("save remote: %+v", node.Error)
	}
	clone := service.CopyRuleNode(ctx, RuleCopyRequest{ID: node.Data.ID, Name: "Independent", ExpectedRevision: node.Data.Revision})
	if !clone.OK || clone.Data.ID == node.Data.ID {
		t.Fatalf("copy remote: %+v", clone.Error)
	}
	ref := resources.Ref{Kind: "rule_node", ID: node.Data.ID}
	set := service.SaveRuleSet(ctx, RuleSetDraft{Name: "Shared", Members: []resources.Ref{ref}})
	if !set.OK {
		t.Fatalf("save set: %+v", set.Error)
	}
	outer := requireGenerationResult(t, service.SaveRuleSet(ctx, RuleSetDraft{Name: "Nested shared set",
		Members: []resources.Ref{{Kind: "rule_set", ID: set.Data.ID}},
	}))
	routing := requireGenerationResult(t, policies.CreateRouting(ctx, RoutingDraft{Name: "Routing", Classifications: []resources.Classification{
		{Name: "Conditional", RuleSetIDs: []string{outer.ID}}, {Name: "Final", Final: true},
	}}))
	dns := requireGenerationResult(t, policies.CreateDNS(ctx, DNSDraft{Policy: resources.DNSPolicy{
		Name: "DNS", DefaultResolverID: "resolver",
		Requirements: []resources.DNSRequirement{{ID: "direct", Name: "Direct"}},
		Resolvers:    []resources.DNSResolver{{ID: "resolver", Name: "DNS resolver", Protocol: "udp", Address: "127.0.0.1:53", RequirementID: "direct"}},
		Matches:      []resources.DNSMatch{{RuleSetID: outer.ID, ResolverID: "resolver"}},
	}}))
	cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "Config", RoutingPolicyID: routing.ID, DNSPolicyID: dns.ID,
	}}))
	impact := service.PreviewDeleteRule(ctx, RuleImpactRequest{ID: node.Data.ID, ExpectedRevision: node.Data.Revision})
	if !impact.OK {
		t.Fatal(impact.Error)
	}
	want := []string{set.Data.ID, outer.ID, routing.ID, dns.ID, cfg.ID}
	slices.Sort(want)
	if !slices.Equal(impact.Data.Dependents, want) {
		t.Fatalf("incomplete cross-layer reverse references: got %v, want %v", impact.Data.Dependents, want)
	}
	if removed := service.DeleteRule(ctx, GroupConfirmation{Token: impact.Data.Token}); !removed.OK {
		t.Fatalf("remove: %+v", removed.Error)
	}
	graph, err := workspace.RuleGraph(ctx)
	if err != nil || graph.Nodes[clone.Data.ID].Remote == nil || *graph.Nodes[clone.Data.ID].Remote != remote {
		t.Fatal("copy lost client-managed remote definition")
	}
	if missing := graph.Expand(set.Data.ID).Missing; len(missing) != 1 || missing[0] != ref {
		t.Fatal("incoming rule reference disappeared")
	}
	diagnostics := requireGenerationResult(t, NewDiagnosticsService(host, configs).List(ctx, DiagnosticQuery{}))
	for _, id := range []string{set.Data.ID, outer.ID, routing.ID, dns.ID, cfg.ID} {
		if !slices.ContainsFunc(*diagnostics, func(d Diagnostic) bool { return d.Subject == id && d.Code == "MISSING_REFERENCE" }) {
			t.Fatalf("surviving dependent %s has no explicit missing-reference diagnostic", id)
		}
	}
}

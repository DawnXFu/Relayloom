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

func TestAuditedPresetRuleNodeSavesAndRejectsUnaudited(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	service := NewResourcesService(NewWorkspaceService(workspace))
	saved := requireGenerationResult(t, service.SaveRuleNode(ctx, RuleNodeDraft{
		Name:       "LAN",
		SourceKind: "preset",
		Atoms: []resources.RuleAtom{
			{Kind: "suffix", Value: "local"},
			{Kind: "suffix", Value: "localhost"},
			{Kind: "cidr", Value: "10.0.0.0/8"},
			{Kind: "cidr", Value: "100.64.0.0/10"},
			{Kind: "cidr", Value: "127.0.0.0/8"},
			{Kind: "cidr", Value: "169.254.0.0/16"},
			{Kind: "cidr", Value: "172.16.0.0/12"},
			{Kind: "cidr", Value: "192.168.0.0/16"},
			{Kind: "cidr", Value: "::1/128"},
			{Kind: "cidr", Value: "fc00::/7"},
			{Kind: "cidr", Value: "fe80::/10"},
		},
	}))
	loaded := requireGenerationResult(t, service.GetRuleNode(ctx, RuleImpactRequest{ID: saved.ID, ExpectedRevision: saved.Revision}))
	if len(loaded.Atoms) != 11 {
		t.Fatalf("expected 11 preset atoms, got %d", len(loaded.Atoms))
	}
	rejected := service.SaveRuleNode(ctx, RuleNodeDraft{
		Name:       "Unaudited",
		SourceKind: "preset",
		Atoms:      []resources.RuleAtom{{Kind: "domain", Value: "unaudited.example"}},
	})
	if rejected.OK || rejected.Error.Code != "PRESET_LICENSE_REQUIRED" {
		t.Fatalf("expected PRESET_LICENSE_REQUIRED for unaudited preset, got %+v", rejected)
	}
}

func TestPresetRuleNodeConvertsInPlaceAndSeedingIsIdempotent(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "workspace")
	workspace, err := sqlite.OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	service := NewResourcesService(NewWorkspaceService(workspace))
	pack := resources.BuiltinPresetPacks()[0]
	node := requireGenerationResult(t, service.SaveRuleNode(ctx, RuleNodeDraft{Name: pack.Name, SourceKind: "preset", Atoms: pack.Atoms}))
	set := requireGenerationResult(t, service.SaveRuleSet(ctx, RuleSetDraft{Name: pack.Name, Members: []resources.Ref{{Kind: "rule_node", ID: node.ID}}}))

	edited := append(slices.Clone(pack.Atoms), resources.RuleAtom{Kind: "domain", Value: "edited.example"})
	updated := requireGenerationResult(t, service.SaveRuleNode(ctx, RuleNodeDraft{
		ID: node.ID, ExpectedRevision: node.Revision, Name: node.Name, SourceKind: "preset", Atoms: edited,
	}))
	if updated.ID != node.ID || updated.SourceKind != "manual" {
		t.Fatalf("edited preset did not convert in place: %+v", updated)
	}
	graph, err := workspace.RuleGraph(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if graph.Nodes[node.ID].License != "" || len(graph.Sets[set.ID].Members) != 1 || graph.Sets[set.ID].Members[0].ID != node.ID {
		t.Fatal("conversion dropped license or broke the existing rule set reference")
	}
	restored := requireGenerationResult(t, service.SaveRuleNode(ctx, RuleNodeDraft{
		ID: node.ID, ExpectedRevision: updated.Revision, Name: node.Name, SourceKind: "preset", Atoms: pack.Atoms,
	}))
	if restored.SourceKind != "preset" {
		t.Fatalf("restored node is not preset: %+v", restored)
	}

	if err := SeedDefaultPresetsIfNeeded(ctx, service, dir); err != nil {
		t.Fatal(err)
	}
	library := requireGenerationResult(t, service.ListRules(ctx))
	if len(library.Nodes) != len(resources.BuiltinPresetPacks()) || len(library.Sets) != len(resources.BuiltinPresetPacks()) {
		t.Fatalf("unexpected seeded library: %d nodes, %d sets", len(library.Nodes), len(library.Sets))
	}
	if err := SeedDefaultPresetsIfNeeded(ctx, service, dir); err != nil {
		t.Fatal(err)
	}
	if again := requireGenerationResult(t, service.ListRules(ctx)); len(again.Nodes) != len(library.Nodes) {
		t.Fatalf("seeding was not idempotent: %d nodes", len(again.Nodes))
	}
	graph, err = workspace.RuleGraph(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := workspace.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.DeleteRule(ctx, node.ID, settings.Revision); err != nil {
		t.Fatal(err)
	}
	if err := SeedDefaultPresetsIfNeeded(ctx, service, dir); err != nil {
		t.Fatal(err)
	}
	if graph, err = workspace.RuleGraph(ctx); err != nil {
		t.Fatal(err)
	} else if _, exists := graph.Nodes[node.ID]; exists {
		t.Fatal("seeding resurrected a deleted preset")
	}
}

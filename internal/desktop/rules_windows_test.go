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
	set := service.SaveRuleSet(ctx, RuleSetDraft{Name: "Original", SourceKind: "remote", Remote: &remote})
	if !set.OK {
		t.Fatalf("save remote: %+v", set.Error)
	}
	clone := service.CopyRuleSet(ctx, RuleCopyRequest{ID: set.Data.ID, Name: "Independent", ExpectedRevision: set.Data.Revision})
	if !clone.OK || clone.Data.ID == set.Data.ID {
		t.Fatalf("copy remote: %+v", clone.Error)
	}
	routing := requireGenerationResult(t, policies.CreateRouting(ctx, RoutingDraft{Name: "Routing", Classifications: []resources.Classification{
		{Name: "Conditional", RuleSetIDs: []string{set.Data.ID}}, {Name: "Final", Final: true},
	}}))
	dns := requireGenerationResult(t, policies.CreateDNS(ctx, DNSDraft{Policy: resources.DNSPolicy{
		Name: "DNS", DefaultResolverID: "resolver",
		Requirements: []resources.DNSRequirement{{ID: "direct", Name: "Direct"}},
		Resolvers:    []resources.DNSResolver{{ID: "resolver", Name: "DNS resolver", Protocol: "udp", Address: "127.0.0.1:53", RequirementID: "direct"}},
		Matches:      []resources.DNSMatch{{RuleSetID: set.Data.ID, ResolverID: "resolver"}},
	}}))
	cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "Config", RoutingPolicyID: routing.ID, DNSPolicyID: dns.ID,
	}}))
	impact := service.PreviewDeleteRule(ctx, RuleImpactRequest{ID: set.Data.ID, ExpectedRevision: set.Data.Revision})
	if !impact.OK {
		t.Fatal(impact.Error)
	}
	want := []string{routing.ID, dns.ID, cfg.ID}
	slices.Sort(want)
	if !slices.Equal(impact.Data.Dependents, want) {
		t.Fatalf("incomplete cross-layer reverse references: got %v, want %v", impact.Data.Dependents, want)
	}
	if removed := service.DeleteRule(ctx, GroupConfirmation{Token: impact.Data.Token}); !removed.OK {
		t.Fatalf("remove: %+v", removed.Error)
	}
	graph, err := workspace.RuleGraph(ctx)
	if err != nil || graph.Sets[clone.Data.ID].Remote == nil || *graph.Sets[clone.Data.ID].Remote != remote {
		t.Fatal("copy lost client-managed remote definition")
	}
	if !graph.Expand(set.Data.ID).Missing {
		t.Fatal("incoming rule reference disappeared")
	}
	diagnostics := requireGenerationResult(t, NewDiagnosticsService(host, configs).List(ctx, DiagnosticQuery{}))
	for _, id := range []string{routing.ID, dns.ID, cfg.ID} {
		if !slices.ContainsFunc(*diagnostics, func(d Diagnostic) bool { return d.Subject == id && d.Code == "MISSING_REFERENCE" }) {
			t.Fatalf("surviving dependent %s has no explicit missing-reference diagnostic", id)
		}
	}
}

func TestBatchDeleteRulesRequiresPreviewAndKeepsDependentsMissing(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	service, policies, configs := NewResourcesService(host), NewPoliciesService(host), NewConfigService(host)
	set := requireGenerationResult(t, service.SaveRuleSet(ctx, RuleSetDraft{
		Name: "Batch set", SourceKind: "manual", Atoms: []resources.RuleAtom{{Kind: "domain", Value: "batch.example"}},
	}))
	untouched := requireGenerationResult(t, service.SaveRuleSet(ctx, RuleSetDraft{
		Name: "Untouched set", SourceKind: "manual", Atoms: []resources.RuleAtom{{Kind: "domain", Value: "keep.example"}},
	}))
	second := requireGenerationResult(t, service.SaveRuleSet(ctx, RuleSetDraft{
		Name: "Second set", SourceKind: "manual", Atoms: []resources.RuleAtom{{Kind: "domain", Value: "second.example"}},
	}))
	routing := requireGenerationResult(t, policies.CreateRouting(ctx, RoutingDraft{Name: "Batch policy", Classifications: []resources.Classification{
		{Name: "Conditional", RuleSetIDs: []string{set.ID, second.ID}}, {Name: "Final", Final: true},
	}}))
	cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "Batch config", RoutingPolicyID: routing.ID,
	}}))

	staleRevision := service.PreviewBatchDeleteRules(ctx, []RuleImpactRequest{{ID: set.ID, ExpectedRevision: "no-such-revision"}})
	if staleRevision.OK || staleRevision.Error.Code != "REVISION_CONFLICT" {
		t.Fatalf("expected revision conflict, got %+v", staleRevision)
	}
	preview := service.PreviewBatchDeleteRules(ctx, []RuleImpactRequest{
		{ID: set.ID, ExpectedRevision: set.Revision},
		{ID: second.ID, ExpectedRevision: second.Revision},
		{ID: second.ID, ExpectedRevision: second.Revision},
	})
	if !preview.OK || preview.Data.Token == "" {
		t.Fatalf("preview: %+v", preview.Error)
	}
	for _, id := range []string{set.ID, second.ID} {
		if slices.Contains(preview.Data.Dependents, id) {
			t.Fatal("selected resource appeared in its own dependents list")
		}
	}
	for _, id := range []string{routing.ID, cfg.ID} {
		if !slices.Contains(preview.Data.Dependents, id) {
			t.Fatalf("dependents omitted %s: %v", id, preview.Data.Dependents)
		}
	}

	requireGenerationResult(t, service.SaveRuleSet(ctx, RuleSetDraft{
		Name: "Concurrent edit", SourceKind: "manual", Atoms: []resources.RuleAtom{{Kind: "domain", Value: "later.example"}},
	}))
	if confirmed := service.BatchDeleteRules(ctx, GroupConfirmation{Token: preview.Data.Token}); confirmed.OK || confirmed.Error.Code != "STALE_CONFIRMATION" {
		t.Fatalf("stale preview was accepted: %+v", confirmed)
	}

	preview = service.PreviewBatchDeleteRules(ctx, []RuleImpactRequest{
		{ID: set.ID, ExpectedRevision: set.Revision},
		{ID: second.ID, ExpectedRevision: second.Revision},
	})
	if !preview.OK {
		t.Fatalf("re-preview: %+v", preview.Error)
	}
	if confirmed := service.BatchDeleteRules(ctx, GroupConfirmation{Token: preview.Data.Token}); !confirmed.OK {
		t.Fatalf("confirm: %+v", confirmed.Error)
	}
	if again := service.BatchDeleteRules(ctx, GroupConfirmation{Token: preview.Data.Token}); again.OK {
		t.Fatal("confirmation token was reusable")
	}

	graph, err := workspace.RuleGraph(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !graph.Identities[set.ID].Missing || !graph.Identities[second.ID].Missing {
		t.Fatal("selected rules were not deleted")
	}
	if graph.Identities[untouched.ID].Missing {
		t.Fatal("unselected rule was deleted")
	}
	if _, exists := graph.Sets[set.ID]; exists {
		t.Fatal("deleted set payload survived")
	}
	if graph.Identities[routing.ID].Missing {
		t.Fatal("deleting rules cascaded into a dependent policy")
	}
	diagnostics := requireGenerationResult(t, NewDiagnosticsService(host, configs).List(ctx, DiagnosticQuery{}))
	for _, id := range []string{routing.ID, cfg.ID} {
		if !slices.ContainsFunc(*diagnostics, func(d Diagnostic) bool { return d.Subject == id && d.Code == "MISSING_REFERENCE" }) {
			t.Fatalf("dependent %s has no explicit missing-reference diagnostic", id)
		}
	}
}

package desktop

import (
	"path/filepath"
	"testing"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func TestRoutingPreservesFinalIdentityAndSharesRuleSets(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	policies, rules := NewPoliciesService(host), NewResourcesService(host)
	created := policies.CreateRouting(ctx, RoutingDraft{Name: "Base", Classifications: []resources.Classification{{Name: "Final", Final: true}}})
	if !created.OK {
		t.Fatalf("create: %+v", created.Error)
	}
	old := created.Data
	shared := rules.SaveRuleSet(ctx, RuleSetDraft{Name: "Shared", SourceKind: "manual"})
	if !shared.OK {
		t.Fatalf("save shared rule set: %+v", shared.Error)
	}
	updated := policies.UpdateRouting(ctx, RoutingDraft{
		ID: old.ID, Name: old.Name, ExpectedRevision: old.Revision,
		Classifications: []resources.Classification{{Name: "Conditional", RuleSetIDs: []string{shared.Data.ID}}, {ID: old.Classifications[0].ID, Name: "Renamed", Final: true}},
	})
	if !updated.OK || updated.Data.Classifications[1].ID != old.Classifications[0].ID {
		t.Fatal("final identity changed")
	}
	if denied := policies.UpdateRouting(ctx, RoutingDraft{ID: old.ID, Name: old.Name, ExpectedRevision: updated.Data.Revision, Classifications: []resources.Classification{{Name: "Replacement", Final: true}}}); denied.OK {
		t.Fatal("allowed replacement of final classification")
	}
	copy := policies.CopyRouting(ctx, RuleCopyRequest{ID: old.ID, Name: "Independent", ExpectedRevision: updated.Data.Revision})
	if !copy.OK {
		t.Fatalf("copy: %+v", copy.Error)
	}
	if newRef := copy.Data.Classifications[0].RuleSetIDs[0]; newRef != shared.Data.ID {
		t.Fatal("copy cloned a shared rule set instead of referencing it")
	}
	impact := policies.PreviewDeleteRouting(ctx, RuleImpactRequest{ID: old.ID, ExpectedRevision: updated.Data.Revision})
	if !impact.OK || !policies.DeleteRouting(ctx, GroupConfirmation{Token: impact.Data.Token}).OK {
		t.Fatal("delete policy failed")
	}
	graph, err := workspace.RuleGraph(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if graph.Identities[shared.Data.ID].Missing {
		t.Fatal("deleting a policy removed a reusable rule set")
	}
	if _, exists := graph.Sets[shared.Data.ID]; !exists {
		t.Fatal("shared rule set payload disappeared with the policy")
	}
}

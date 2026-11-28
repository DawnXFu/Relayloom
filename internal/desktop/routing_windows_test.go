package desktop

import (
	"path/filepath"
	"testing"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func TestRoutingPreservesFinalIdentityAndCopiesOwnedSets(t *testing.T) {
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
	private := rules.SaveRuleSet(ctx, RuleSetDraft{Owner: old.ID, Name: "Private"})
	if !private.OK {
		t.Fatalf("save private rule set: %+v", private.Error)
	}
	updated := policies.UpdateRouting(ctx, RoutingDraft{
		ID: old.ID, Name: old.Name, ExpectedRevision: old.Revision,
		Classifications: []resources.Classification{{Name: "Conditional", RuleSetIDs: []string{private.Data.ID}}, {ID: old.Classifications[0].ID, Name: "Renamed", Final: true}},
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
	newRef := copy.Data.Classifications[0].RuleSetIDs[0]
	graph, err := workspace.RuleGraph(ctx)
	if err != nil || newRef == private.Data.ID || graph.Sets[newRef].Owner != copy.Data.ID {
		t.Fatal("owned rule set did not follow copy")
	}
	impact := policies.PreviewDeleteRouting(ctx, RuleImpactRequest{ID: old.ID, ExpectedRevision: updated.Data.Revision})
	if !impact.OK || !policies.DeleteRouting(ctx, GroupConfirmation{Token: impact.Data.Token}).OK {
		t.Fatal("delete policy failed")
	}
	graph, err = workspace.RuleGraph(ctx)
	if err != nil || !graph.Identities[private.Data.ID].Missing || graph.Identities[newRef].Missing {
		t.Fatal("policy deletion did not follow ownership")
	}
}

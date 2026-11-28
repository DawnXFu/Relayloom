package desktop

import (
	"path/filepath"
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
	service := NewResourcesService(NewWorkspaceService(workspace))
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
	impact := service.PreviewDeleteRule(ctx, RuleImpactRequest{ID: node.Data.ID, ExpectedRevision: node.Data.Revision})
	if !impact.OK || len(impact.Data.Dependents) != 1 || impact.Data.Dependents[0] != set.Data.ID {
		t.Fatal("missing reverse reference")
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
}

package desktop

import (
	"path/filepath"
	"testing"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func TestGroupLifecyclePreservesIncomingReference(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	service := NewResourcesService(NewWorkspaceService(workspace))
	child := service.CreateGroup(ctx, GroupDraft{Name: "child", Mode: "select"})
	if !child.OK {
		t.Fatalf("create child: %+v", child.Error)
	}
	member := resources.Ref{Kind: "group", ID: child.Data.ID}
	parent := service.CreateGroup(ctx, GroupDraft{Name: "parent", Mode: "fixed", Members: []resources.Ref{member}, Selected: &member})
	if !parent.OK {
		t.Fatalf("create parent: %+v", parent.Error)
	}
	cycle := service.UpdateGroup(ctx, GroupDraft{
		ID: child.Data.ID, Name: child.Data.Name, Mode: "select", ExpectedRevision: child.Data.Revision,
		Members: []resources.Ref{{Kind: "group", ID: parent.Data.ID}},
	})
	if cycle.OK || cycle.Error.Code != "CYCLE_DETECTED" {
		t.Fatal("accepted a cycle")
	}
	copy := service.CopyGroup(ctx, GroupEdit{ID: parent.Data.ID, Name: "copy", ExpectedRevision: parent.Data.Revision})
	if !copy.OK || copy.Data.ID == parent.Data.ID || copy.Data.Members[0] != member {
		t.Fatal("copy failed to preserve shared references")
	}
	impact := service.PreviewDeleteGroup(ctx, GroupEdit{ID: child.Data.ID, ExpectedRevision: child.Data.Revision})
	if !impact.OK || len(impact.Data.Dependents) != 2 {
		t.Fatalf("delete impact: %+v", impact)
	}
	if result := service.DeleteGroup(ctx, GroupConfirmation{Token: impact.Data.Token}); !result.OK {
		t.Fatalf("delete: %+v", result.Error)
	}
	view := service.getGroup(ctx, GroupRequest{ID: parent.Data.ID})
	if !view.OK || len(view.Data.Missing) != 1 || view.Data.Missing[0] != member || view.Data.Group.Members[0] != member {
		t.Fatal("incoming reference was removed when its destination was deleted")
	}
}

func TestGetGroupCandidatesReturnsReadableSourceAndNodeNames(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	sources, resourcesSvc := NewSourceService(host), NewResourcesService(host)
	preview := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{
		Name: "Airport Alpha", Kind: "text", Text: "ss://aes-128-gcm:fixture@127.0.0.1:8021#HK-01",
	}))
	imported := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: preview.Token}))
	candidates := requireGenerationResult(t, resourcesSvc.GetGroupCandidates(ctx, GroupCandidateRequest{}))
	var foundSource, foundNode bool
	for _, item := range candidates.Items {
		if item.Ref.Kind == "source" && item.Ref.ID == imported.SourceID {
			if item.Name != "Airport Alpha" {
				t.Fatalf("unexpected source candidate name: %q", item.Name)
			}
			foundSource = true
		}
		if item.Ref.Kind == "node" {
			if item.Name != "Airport Alpha / HK-01" {
				t.Fatalf("unexpected node candidate name: %q", item.Name)
			}
			foundNode = true
		}
	}
	if !foundSource || !foundNode {
		t.Fatalf("missing source or node candidate: %+v", candidates.Items)
	}
}

func TestGetGroupCandidatesHidesManualOnlySource(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	sources, resourcesSvc := NewSourceService(host), NewResourcesService(host)
	manual := requireGenerationResult(t, sources.CreateManualDefinition(ctx, ManualDefinitionDraft{
		Name: "WAP", URI: "ss://aes-128-gcm:fixture@127.0.0.1:8100",
	}))
	candidates := requireGenerationResult(t, resourcesSvc.GetGroupCandidates(ctx, GroupCandidateRequest{}))
	nodes := 0
	for _, item := range candidates.Items {
		if item.Ref.Kind == "source" && item.Ref.ID == manual.SourceID {
			t.Fatalf("manual-only source leaked into candidates: %+v", item)
		}
		if item.Ref.Kind == "node" && item.Ref.ID == manual.NodeID {
			nodes++
			if item.Name != "WAP" {
				t.Fatalf("unexpected manual node name: %q", item.Name)
			}
		}
	}
	if nodes != 1 {
		t.Fatalf("manual node candidate count = %d, want 1", nodes)
	}
}

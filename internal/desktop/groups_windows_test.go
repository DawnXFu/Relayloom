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
	view := service.GetGroup(ctx, GroupRequest{ID: parent.Data.ID})
	if !view.OK || len(view.Data.Missing) != 1 || view.Data.Missing[0] != member || view.Data.Group.Members[0] != member {
		t.Fatal("incoming reference was removed when its destination was deleted")
	}
}

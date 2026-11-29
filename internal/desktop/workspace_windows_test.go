package desktop

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"relayloom/internal/infrastructure/sqlite"
)

func TestWorkspaceServiceAllowlist(t *testing.T) {
	service := reflect.TypeFor[*WorkspaceService]()
	var names []string
	for method := range service.Methods() {
		if method.Name != "ServiceShutdown" {
			names = append(names, method.Name)
		}
	}
	expected := []string{"Backup", "GetCapabilities", "GetSettings", "GetStatus", "RequestQuit", "RestoreConfirm", "RestorePreview", "UpdateSettings", "VerifyKernel"}
	if !slices.Equal(names, expected) {
		t.Fatalf("unexpected exported service methods %v", names)
	}
}

func TestWorkspaceSettingsRestoreConfirmation(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	service := NewWorkspaceService(workspace)
	defer service.ServiceShutdown()
	settings := service.GetSettings(ctx)
	if !settings.OK || settings.Data.RefreshMinutes != 1440 || settings.Data.Revision != "0" {
		t.Fatalf("unexpected workspace defaults: %+v", settings)
	}
	backup, err := os.CreateTemp(t.TempDir(), "fixture-*.rlbk")
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	if err := workspace.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	preview := func() string {
		t.Helper()
		if _, err := backup.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		result := service.prepareRestore(ctx, backup)
		if !result.OK {
			t.Fatalf("preview failed: %+v", result.Error)
		}
		return result.Data.Token
	}
	token := preview()
	updated := service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 60, ExpectedRevision: "0"})
	if !updated.OK || updated.Data.Revision != "1" {
		t.Fatalf("could not save settings: %+v", updated.Error)
	}
	if result := service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 90, ExpectedRevision: "0"}); result.OK ||
		result.Error.Code != "REVISION_CONFLICT" || result.Error.CurrentRevision != "1" {
		t.Fatalf("stale settings revision was not rejected: %+v", result)
	}
	if result := service.RestoreConfirm(ctx, RestoreConfirmation{token}); result.OK || result.Error.Code != "STALE_CONFIRMATION" {
		t.Fatalf("stale restore confirmation was not rejected: %+v", result)
	}
	token = preview()
	if result := service.RestoreConfirm(ctx, RestoreConfirmation{token}); !result.OK || result.Data.ChangeSeq != "2" {
		t.Fatalf("restore did not apply: %+v", result.Error)
	}
	if result := service.RestoreConfirm(ctx, RestoreConfirmation{token}); result.OK || result.Error.Code != "CONFIRMATION_REQUIRED" {
		t.Fatalf("restore confirmation was reusable: %+v", result)
	}
	if settings := service.GetSettings(ctx); !settings.OK || settings.Data.RefreshMinutes != 1440 {
		t.Fatalf("restore did not recover workspace settings: %+v", settings)
	}
}

func TestFileHandleUsesSelectedSnapshotOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input.txt")
	if err := os.WriteFile(path, []byte("selected"), 0600); err != nil {
		t.Fatal(err)
	}
	var handles FileHandles
	id, err := handles.AddSelection(path, "source")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replaced"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := handles.Consume(id, "rule"); err == nil {
		t.Fatal("file selection accepted by another operation")
	}
	if data, err := handles.Consume(id, "source"); err != nil || string(data) != "selected" {
		t.Fatalf("consumed %q, %v", data, err)
	}
	if _, err := handles.Consume(id, "source"); err == nil {
		t.Fatal("file selection was reusable")
	}
	handles.entries["expired"] = fileHandle{purpose: "source", expires: time.Now().Add(-time.Second)}
	if _, err := handles.Consume("expired", "source"); err == nil {
		t.Fatal("expired file selection accepted")
	}
}

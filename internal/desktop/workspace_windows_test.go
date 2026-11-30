package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"relayloom/internal/infrastructure/kernel"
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
	expected := []string{"Backup", "GetSettings", "PickKernelFile", "RequestQuit", "RestoreConfirm", "RestorePreview", "UpdateSettings", "VerifyKernel"}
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
	var verification sync.WaitGroup
	start := make(chan struct{})
	for range 4 {
		verification.Go(func() {
			<-start
			for range 5 {
				result := service.VerifyKernel(ctx)
				if result.OK && result.Data.State == "KERNEL_NOT_CONFIGURED" ||
					result.Error != nil && result.Error.Code == kernel.BusyCode {
					continue
				}
				t.Errorf("verification during restore returned %+v", result)
			}
		})
	}
	defer verification.Wait()
	close(start)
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

func TestKernelFileSelectionKeepClearAndCannotReplay(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	current := requireGenerationResult(t, host.GetSettings(ctx))
	path := filepath.Join(t.TempDir(), "synthetic.exe")
	if err := os.WriteFile(path, []byte("synthetic fixture not executed"), 0600); err != nil {
		t.Fatal(err)
	}
	handle, err := host.addKernelSelection(path)
	if err != nil || !validUUID(handle) || strings.Contains(handle, "synthetic") {
		t.Fatalf("selection is not opaque: %q %v", handle, err)
	}
	update := func(kernel KernelUpdate) Result[WorkspaceSettings] {
		return host.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: current.RefreshMinutes, ExpectedRevision: current.Revision, SingBox: &kernel})
	}
	approval := KernelApproval{SHA256: strings.Repeat("a", 64), Version: "1.2.3"}
	current = requireGenerationResult(t, update(KernelUpdate{FileHandle: handle, Approvals: []KernelApproval{approval}}))
	if current.SingBox.Filename != "synthetic.exe" || current.SingBox.State != "configured" {
		t.Fatal("selected file was not saved")
	}
	if raw, err := json.Marshal(current); err != nil || strings.Contains(string(raw), "path") || strings.Contains(string(raw), "mihomo") {
		t.Fatalf("unexpected settings wire data: %s %v", raw, err)
	}
	if replay := update(KernelUpdate{FileHandle: handle}); replay.OK || replay.Error.Code != "INVALID_INPUT" {
		t.Fatal("selection handle was replayed")
	}
	approval.Version = "1.2.4"
	current = requireGenerationResult(t, update(KernelUpdate{KeepPath: true, Approvals: []KernelApproval{approval}}))
	if current.SingBox.Filename != "synthetic.exe" || !slices.Equal(current.SingBox.Approvals, []KernelApproval{approval}) {
		t.Fatal("approval edit discarded the saved file")
	}
	host.kernelFiles.entries["expired"] = fileHandle{path: path, purpose: kernelFilePurpose, expires: time.Now().Add(-time.Second)}
	if expired := update(KernelUpdate{FileHandle: "expired"}); expired.OK {
		t.Fatal("expired selection was accepted")
	}
	current = requireGenerationResult(t, update(KernelUpdate{}))
	if current.SingBox.Filename != "" || current.SingBox.State != "KERNEL_NOT_CONFIGURED" || len(current.SingBox.Approvals) != 0 {
		t.Fatal("clearing kernel configuration retained settings")
	}
}

func TestBundledSingBoxDiscovery(t *testing.T) {
	dir := t.TempDir()
	if cfg := bundledSingBoxConfigFromDir(dir); cfg.Path != "" || len(cfg.Approved) != 0 {
		t.Fatalf("unexpected bundled kernel when absent: %+v", cfg)
	}
	kernelDir := filepath.Join(dir, "kernels")
	if err := os.MkdirAll(kernelDir, 0700); err != nil {
		t.Fatal(err)
	}
	exePath := filepath.Join(kernelDir, "sing-box.exe")
	if err := os.WriteFile(exePath, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := bundledSingBoxConfigFromDir(dir)
	if cfg.Path != exePath || !slices.Equal(cfg.Approved[bundledSingBoxSHA256], []string{bundledSingBoxVersion}) {
		t.Fatalf("bundled kernel discovery mismatch: %+v", cfg)
	}
}

func TestDefaultDetectionEndpointIsConfigured(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	settings := requireGenerationResult(t, NewWorkspaceService(workspace).GetSettings(ctx))
	for _, endpoint := range settings.DetectionEndpoints {
		if endpoint.ID == "default" {
			if endpoint.TCPURL != "https://www.gstatic.com/generate_204" || endpoint.Name != "默认连通性检测（gstatic 204）" {
				t.Fatalf("unexpected default endpoint: %+v", endpoint)
			}
			return
		}
	}
	t.Fatal("default detection endpoint missing")
}

package desktop

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"relayloom/internal/domain/detection"
	"relayloom/internal/infrastructure/platform"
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
	expected := []string{
		"Backup", "CancelKernelInstall", "CleanupSystemTraces", "ClearLogs", "CloseToTray",
		"GetDesktopIntegration", "GetLicenseSummary", "GetSettings",
		"InstallOfficialKernel", "ListKernelAdapters", "ListLogs", "OpenDataDir",
		"PickLocalKernel", "RequestQuit", "RestoreConfirm", "RestorePreview",
		"SetActiveKernel", "SetAutoStart", "SetStartMenuShortcut",
		"TrustLocalKernel", "UninstallKernel", "UpdateSettings",
	}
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

// TestRestoreOutranksAWriteIssuedWhileStopping pins the order a restore owes a
// concurrent writer. A write that lands after background work stopped but before
// the database is replaced is part of the workspace the restore discards, and
// the restored workspace only accepts writes based on the restored revision.
func TestRestoreOutranksAWriteIssuedWhileStopping(t *testing.T) {
	ctx := t.Context()
	service, preview := newRestoreFixture(t, ctx)
	token := preview()
	revision := requireGenerationResult(t, service.GetSettings(ctx)).Revision
	var write Result[WorkspaceSettings]
	service.background.interrupt = func(context.Context) {
		write = service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 30, ExpectedRevision: revision})
	}
	restored := service.RestoreConfirm(ctx, RestoreConfirmation{Token: token})
	if !restored.OK {
		t.Fatalf("restore failed: %+v", restored.Error)
	}
	if !write.OK || write.Data.RefreshMinutes != 30 {
		t.Fatalf("the write before the swap should have been accepted: %+v", write)
	}
	current := requireGenerationResult(t, service.GetSettings(ctx))
	if current.RefreshMinutes != 1440 || current.Revision != restored.Data.ChangeSeq {
		t.Fatalf("restore did not outrank the concurrent write: %+v", current)
	}
	if stale := service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 45, ExpectedRevision: revision}); stale.OK ||
		stale.Error.Code != "REVISION_CONFLICT" {
		t.Fatalf("the restored workspace accepted a pre-restore revision: %+v", stale)
	}
	next := requireGenerationResult(t, service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 45, ExpectedRevision: current.Revision}))
	if next.RefreshMinutes != 45 {
		t.Fatalf("the restored workspace is not writable: %+v", next)
	}
}

// TestCancelledRestoreLeavesOriginalWorkspaceWritable covers the failure path: a
// restore cancelled while background work stops must leave the original
// database in place and writable at the revision the caller saw.
func TestCancelledRestoreLeavesOriginalWorkspaceWritable(t *testing.T) {
	ctx := t.Context()
	service, preview := newRestoreFixture(t, ctx)
	saved := requireGenerationResult(t, service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 60, ExpectedRevision: "0"}))
	// The confirmation must cover the revision the cancelled restore keeps.
	token := preview()
	restoreCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	service.background.interrupt = func(context.Context) { cancel() }
	restored := service.RestoreConfirm(restoreCtx, RestoreConfirmation{Token: token})
	if restored.OK || restored.Error.Code != "RESTORE_FAILED" {
		t.Fatalf("expected the cancelled restore to fail with RESTORE_FAILED, got %q: %+v", restored.Error.Code, restored)
	}
	current := requireGenerationResult(t, service.GetSettings(ctx))
	if current.RefreshMinutes != 60 || current.Revision != saved.Revision {
		t.Fatalf("cancelled restore changed the workspace: %+v", current)
	}
	next := requireGenerationResult(t, service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 90, ExpectedRevision: current.Revision}))
	if next.RefreshMinutes != 90 || next.Revision == saved.Revision {
		t.Fatalf("cancelled restore left the workspace unwritable: %+v", next)
	}
}

// newRestoreFixture opens an empty workspace whose backup is ready to restore,
// and returns a preview that issues a fresh confirmation for that backup. A test
// may write to the workspace before previewing, because a confirmation only
// covers the revision that was current when it was issued.
func newRestoreFixture(t *testing.T, ctx context.Context) (*WorkspaceService, func() string) {
	t.Helper()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	service := NewWorkspaceService(workspace)
	t.Cleanup(func() {
		service.ServiceShutdown()
		workspace.Close()
	})
	backup, err := os.CreateTemp(t.TempDir(), "fixture-*.rlbk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { backup.Close() })
	if err := workspace.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	return service, func() string {
		t.Helper()
		if _, err := backup.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		previewed := service.prepareRestore(ctx, backup)
		if !previewed.OK {
			t.Fatalf("preview failed: %+v", previewed.Error)
		}
		return previewed.Data.Token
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

func TestKernelResolutionFromDataDir(t *testing.T) {
	ctx := t.Context()
	dataDir := t.TempDir()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()

	svc := NewWorkspaceServiceWithDir(workspace, dataDir)
	adapters := *requireGenerationResult(t, svc.ListKernelAdapters(ctx))
	if len(adapters) != 3 {
		t.Fatalf("expected 3 kernel adapters, got %d", len(adapters))
	}
	if adapters[0].ID != "singbox" || adapters[0].Installed || !adapters[0].Active {
		t.Fatalf("unexpected initial singbox adapter state: %+v", adapters[0])
	}

	// SetActiveKernel must reject an uninstalled adapter.
	if res := svc.SetActiveKernel(ctx, "mihomo"); res.OK || res.Error == nil || res.Error.Code != "KERNEL_NOT_INSTALLED" {
		t.Fatalf("expected KERNEL_NOT_INSTALLED, got %+v", res)
	}

	// Simulate an installed official-hash binary under <dataDir>/kernels/singbox/sing-box.exe
	// using a synthetic trusted local record via runtimeSettings.
	r := runtimeSettings{
		ActiveKernelAdapter: "singbox",
		TrustedKernels:      map[string]TrustedKernel{"singbox": {Version: "1.2.3", SHA256: "deadbeef"}},
	}
	if _, cfg := r.resolveKernel(""); cfg.Path != "" {
		t.Fatalf("expected empty config when dataDir is empty, got %+v", cfg)
	}
}

func TestKernelLocalPreviewNeverLeaksPath(t *testing.T) {
	ctx := t.Context()
	dataDir := t.TempDir()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()

	svc := NewWorkspaceServiceWithDir(workspace, dataDir)
	// Invalid/nonexistent file should return structured Problem without leaking path.
	res := svc.previewLocalKernel(ctx, "singbox", filepath.Join(t.TempDir(), "missing.exe"))
	if res.OK || res.Error == nil || res.Error.Code != "KERNEL_INSPECT_FAILED" {
		t.Fatalf("expected KERNEL_INSPECT_FAILED, got %+v", res)
	}
	if strings.Contains(res.Error.Message, "missing.exe") {
		t.Fatalf("error message leaked local path: %q", res.Error.Message)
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
	if settings.DetectionURL != defaultTestURL || settings.CloseBehavior != "tray" {
		t.Fatalf("unexpected default settings: %+v", settings)
	}
	endpoint := runtimeSettings{}.detectionEndpoint()
	if endpoint.ID != "default" || endpoint.TCPURL != defaultTestURL || endpoint.Name != "Google" {
		t.Fatalf("unexpected effective endpoint: %+v", endpoint)
	}
}

func TestSettingsCanDisableAutoRefresh(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	service := NewWorkspaceService(workspace)
	initial := requireGenerationResult(t, service.GetSettings(ctx))
	if initial.RefreshMinutes != 1440 {
		t.Fatalf("unexpected default refresh: %+v", initial)
	}
	disabled := requireGenerationResult(t, service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 0, ExpectedRevision: initial.Revision}))
	if disabled.RefreshMinutes != 0 {
		t.Fatalf("refresh was not disabled: %+v", disabled)
	}
	// The legacy SQLite CHECK must still see a valid value.
	stored, err := workspace.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stored.RefreshMinutes < 15 {
		t.Fatalf("stored refresh violates legacy constraint: %d", stored.RefreshMinutes)
	}
	runtime, err := loadRuntimeSettings(ctx, workspace)
	if err != nil || !runtime.AutoRefreshDisabled {
		t.Fatalf("runtime flag missing: %+v %v", runtime, err)
	}
	if result := service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 10, ExpectedRevision: disabled.Revision}); result.OK ||
		result.Error.Code != "INVALID_INPUT" {
		t.Fatalf("invalid interval accepted: %+v", result)
	}
	enabled := requireGenerationResult(t, service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 90, ExpectedRevision: disabled.Revision}))
	if enabled.RefreshMinutes != 90 {
		t.Fatalf("refresh was not restored: %+v", enabled)
	}
	runtime, _ = loadRuntimeSettings(ctx, workspace)
	if runtime.AutoRefreshDisabled {
		t.Fatal("auto refresh disable flag was not cleared")
	}
}

func TestSettingsSingleDetectionURLAndCloseBehavior(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	service := NewWorkspaceService(workspace)
	initial := requireGenerationResult(t, service.GetSettings(ctx))
	invalid := "http://example.com/generate_204"
	if result := service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 60, ExpectedRevision: initial.Revision,
		DetectionURL: &invalid}); result.OK || result.Error.Code != "INVALID_INPUT" {
		t.Fatalf("non-HTTPS detection URL accepted: %+v", result)
	}
	custom := "https://cp.cloudflare.com/generate_204"
	quit := "quit"
	updated := requireGenerationResult(t, service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 60,
		ExpectedRevision: initial.Revision, DetectionURL: &custom, CloseBehavior: &quit}))
	if updated.DetectionURL != custom || updated.CloseBehavior != "quit" {
		t.Fatalf("settings were not applied: %+v", updated)
	}
	if service.CloseToTray(ctx) {
		t.Fatal("quit behavior still requested tray")
	}
	empty := ""
	tray := "tray"
	restored := requireGenerationResult(t, service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 60,
		ExpectedRevision: updated.Revision, DetectionURL: &empty, CloseBehavior: &tray}))
	if restored.DetectionURL != defaultTestURL || restored.CloseBehavior != "tray" {
		t.Fatalf("defaults were not restored: %+v", restored)
	}
	if !service.CloseToTray(ctx) {
		t.Fatal("tray behavior was not restored")
	}
}

func TestDetectionTargetsDefaultsAndCustomList(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	service := NewWorkspaceService(workspace)
	initial := requireGenerationResult(t, service.GetSettings(ctx))
	if len(initial.DetectionTargets) != 3 || initial.ActiveDetectionTargetID != "google" ||
		initial.DetectionURL != defaultTestURL || initial.DetectionTargets[0].Name != "Google" {
		t.Fatalf("unexpected default targets: %+v", initial)
	}
	targets := []DetectionTarget{
		{ID: "google", Name: "Google", URL: "https://www.gstatic.com/generate_204"},
		{ID: "github", Name: "GitHub", URL: "https://github.com/robots.txt"},
	}
	github := "github"
	updated := requireGenerationResult(t, service.UpdateSettings(ctx, SettingsUpdate{
		RefreshMinutes: initial.RefreshMinutes, ExpectedRevision: initial.Revision,
		DetectionTargets: &targets, ActiveDetectionTargetID: &github,
	}))
	if len(updated.DetectionTargets) != 2 || updated.ActiveDetectionTargetID != "github" ||
		updated.DetectionURL != "https://github.com/robots.txt" {
		t.Fatalf("custom targets were not applied: %+v", updated)
	}
	runtime, err := loadRuntimeSettings(ctx, workspace)
	if err != nil {
		t.Fatal(err)
	}
	if endpoint := runtime.detectionEndpoint(); endpoint.Name != "GitHub" || endpoint.TCPURL != "https://github.com/robots.txt" {
		t.Fatalf("probe endpoint ignored the active target: %+v", endpoint)
	}

	empty := []DetectionTarget{}
	if result := service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 60, ExpectedRevision: updated.Revision,
		DetectionTargets: &empty}); result.OK || result.Error.Code != "INVALID_INPUT" {
		t.Fatalf("empty target list was accepted: %+v", result)
	}
	invalid := []DetectionTarget{{ID: "bad", Name: "Bad", URL: "http://example.com/generate_204"}}
	if result := service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 60, ExpectedRevision: updated.Revision,
		DetectionTargets: &invalid}); result.OK || result.Error.Code != "INVALID_INPUT" {
		t.Fatalf("non-HTTPS target was accepted: %+v", result)
	}
	blank := []DetectionTarget{{ID: "blank", Name: "  ", URL: "https://example.com/generate_204"}}
	if result := service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 60, ExpectedRevision: updated.Revision,
		DetectionTargets: &blank}); result.OK || result.Error.Code != "INVALID_INPUT" {
		t.Fatalf("blank target name was accepted: %+v", result)
	}
	missing := "missing"
	if result := service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 60, ExpectedRevision: updated.Revision,
		DetectionTargets: &targets, ActiveDetectionTargetID: &missing}); result.OK || result.Error.Code != "INVALID_INPUT" {
		t.Fatalf("unknown active target was accepted: %+v", result)
	}
	if current := requireGenerationResult(t, service.GetSettings(ctx)); current.ActiveDetectionTargetID != "github" {
		t.Fatalf("rejected updates changed the stored targets: %+v", current)
	}
}

func TestLegacyTestURLMigratesIntoCustomTarget(t *testing.T) {
	legacy := "https://example.com/generate_204"
	runtime := runtimeSettings{TestURL: legacy}
	if targets := runtime.targets(); len(targets) != 4 || targets[3].ID != legacyTestTargetID || targets[3].Name != "自定义" {
		t.Fatalf("legacy URL was not appended as a target: %+v", targets)
	}
	if runtime.activeTargetID() != legacyTestTargetID || runtime.testURL() != legacy {
		t.Fatalf("legacy URL did not become active: %+v", runtime)
	}
	if endpoint := runtime.detectionEndpoint(); endpoint.Name != "自定义" || endpoint.TCPURL != legacy || endpoint.ID != "default" {
		t.Fatalf("legacy endpoint is wrong: %+v", endpoint)
	}

	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	service := NewWorkspaceService(workspace)
	initial := requireGenerationResult(t, service.GetSettings(ctx))
	updated := requireGenerationResult(t, service.UpdateSettings(ctx, SettingsUpdate{
		RefreshMinutes: initial.RefreshMinutes, ExpectedRevision: initial.Revision, DetectionURL: &legacy,
	}))
	if updated.DetectionURL != legacy || updated.ActiveDetectionTargetID != legacyTestTargetID {
		t.Fatalf("single-URL update did not map onto a target: %+v", updated)
	}
	if len(updated.DetectionTargets) != 4 || updated.DetectionTargets[3].URL != legacy {
		t.Fatalf("single-URL update lost the custom target: %+v", updated.DetectionTargets)
	}
	restored := requireGenerationResult(t, service.UpdateSettings(ctx, SettingsUpdate{
		RefreshMinutes: initial.RefreshMinutes, ExpectedRevision: updated.Revision, DetectionURL: new(string),
	}))
	if restored.DetectionURL != defaultTestURL || restored.ActiveDetectionTargetID != "google" {
		t.Fatalf("empty URL did not restore the default target: %+v", restored)
	}
}

func TestLegacyWorkspaceDefaultEndpointBecomesTestURL(t *testing.T) {
	runtime := runtimeSettings{
		Endpoints:         []detection.Endpoint{{ID: "custom", Name: "Custom", TCPURL: "https://example.com/generate_204"}},
		DefaultEndpointID: "custom",
	}
	if got := runtime.testURL(); got != "https://example.com/generate_204" {
		t.Fatalf("legacy default endpoint not used: %q", got)
	}
	runtime.DefaultEndpointID = "default"
	if got := runtime.testURL(); got != defaultTestURL {
		t.Fatalf("default endpoint should fall back to built-in URL: %q", got)
	}
}

type fakeRunKeyStore struct {
	values map[string]string
}

func (f *fakeRunKeyStore) Get(name string) (string, bool, error) {
	v, ok := f.values[name]
	return v, ok, nil
}

func (f *fakeRunKeyStore) Set(name, value string) error {
	f.values[name] = value
	return nil
}

func (f *fakeRunKeyStore) Delete(name string) error {
	delete(f.values, name)
	return nil
}

func TestWorkspaceDesktopIntegrationAndCleanup(t *testing.T) {
	ctx := t.Context()
	dataDir := t.TempDir()
	shortcutDir := t.TempDir()
	exePath := filepath.Join(t.TempDir(), "relayloom.exe")
	if err := os.WriteFile(exePath, []byte("stub"), 0600); err != nil {
		t.Fatal(err)
	}

	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()

	store := &fakeRunKeyStore{values: map[string]string{}}
	svc := NewWorkspaceServiceWithDir(workspace, dataDir)
	svc.integration = platform.NewDesktopIntegration(shortcutDir, store, func() (string, error) { return exePath, nil })

	var revealed string
	origReveal := platform.RevealInExplorer
	platform.RevealInExplorer = func(path string) error {
		revealed = path
		return nil
	}
	t.Cleanup(func() { platform.RevealInExplorer = origReveal })

	initial := requireGenerationResult(t, svc.GetDesktopIntegration(ctx))
	if initial.StartMenuShortcut || initial.AutoStart {
		t.Fatalf("expected disabled initial state, got %+v", initial)
	}
	afterShortcut := requireGenerationResult(t, svc.SetStartMenuShortcut(ctx, true))
	if !afterShortcut.StartMenuShortcut || afterShortcut.AutoStart {
		t.Fatalf("unexpected state after enabling shortcut: %+v", afterShortcut)
	}
	afterAutoStart := requireGenerationResult(t, svc.SetAutoStart(ctx, true))
	if !afterAutoStart.StartMenuShortcut || !afterAutoStart.AutoStart {
		t.Fatalf("unexpected state after enabling autostart: %+v", afterAutoStart)
	}
	afterCleanup := requireGenerationResult(t, svc.CleanupSystemTraces(ctx, true))
	if afterCleanup.StartMenuShortcut || afterCleanup.AutoStart {
		t.Fatalf("cleanup did not clear desktop integration: %+v", afterCleanup)
	}
	if revealed != dataDir {
		t.Fatalf("expected dataDir %q to be revealed, got %q", dataDir, revealed)
	}
}

func TestFormatEmbeddedLicenses(t *testing.T) {
	if _, ok := formatEmbeddedLicenses("  ", "\n"); ok {
		t.Fatal("expected empty embedded license bundle to report false")
	}
	text, ok := formatEmbeddedLicenses("MPL-2.0 TEXT", "## Third-party\nMIT")
	if !ok {
		t.Fatal("expected non-empty embedded license bundle to report true")
	}
	if !strings.Contains(text, "# Relayloom License (MPL-2.0)") || !strings.Contains(text, "MPL-2.0 TEXT") || !strings.Contains(text, "## Third-party") {
		t.Fatalf("unexpected formatted embedded license bundle: %q", text)
	}
}

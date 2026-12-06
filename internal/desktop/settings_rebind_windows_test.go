package desktop

import (
	"path/filepath"
	"testing"

	"relayloom/internal/infrastructure/sqlite"
)

// TestUpdateSettingsRebindsWithoutTheWorkspaceLock pins the lock contract of
// the delivery hook. The hook records activity and its stop callback reacquires
// the workspace mutex, so a rebind issued while UpdateSettings still held that
// mutex would re-enter it from the delivery goroutine and deadlock the first
// time the listener stopped. The hook below asserts it runs unlocked.
func TestUpdateSettingsRebindsWithoutTheWorkspaceLock(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	service := NewWorkspaceService(workspace)
	defer service.ServiceShutdown()
	settings := service.GetSettings(ctx)
	if !settings.OK {
		t.Fatalf("unexpected settings error: %+v", settings.Error)
	}
	var calls int
	service.background.delivery = func(port int, seq string) {
		calls++
		if port != 7891 {
			t.Errorf("rebound to port %d, want 7891", port)
		}
		if !service.mu.TryLock() {
			t.Error("UpdateSettings called the delivery hook with the workspace lock held")
			return
		}
		service.mu.Unlock()
	}
	port := 7891
	updated := service.UpdateSettings(ctx, SettingsUpdate{
		RefreshMinutes:   settings.Data.RefreshMinutes,
		SubscriptionPort: &port,
		ExpectedRevision: settings.Data.Revision,
	})
	if !updated.OK {
		t.Fatalf("UpdateSettings failed: %+v", updated.Error)
	}
	if calls != 1 {
		t.Fatalf("delivery hook called %d times, want 1", calls)
	}
}

// TestUpdateSettingsSkipsTheRebindWhenThePortIsUnchanged keeps the hook off the
// startup path: a settings change that leaves the port alone must not tear down
// a listener that is already correct.
func TestUpdateSettingsSkipsTheRebindWhenThePortIsUnchanged(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	service := NewWorkspaceService(workspace)
	defer service.ServiceShutdown()
	settings := service.GetSettings(ctx)
	if !settings.OK {
		t.Fatalf("unexpected settings error: %+v", settings.Error)
	}
	calls := 0
	service.background.delivery = func(int, string) { calls++ }
	updated := service.UpdateSettings(ctx, SettingsUpdate{
		RefreshMinutes:   settings.Data.RefreshMinutes + 30,
		ExpectedRevision: settings.Data.Revision,
	})
	if !updated.OK {
		t.Fatalf("UpdateSettings failed: %+v", updated.Error)
	}
	if calls != 0 {
		t.Fatalf("delivery hook called %d times for an unchanged port, want 0", calls)
	}
}

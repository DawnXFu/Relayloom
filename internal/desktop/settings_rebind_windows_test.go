package desktop

import (
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"relayloom/internal/infrastructure/delivery"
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

// TestSubscriptionRebindRacesTheStatusReader drives the update, rebind and
// status-read paths against each other. rebindDelivery used to read
// subscriptionActive and call bindSubscriptions without workspace.mu while
// GetSubscriptionServerStatus and RebindSubscriptionServer held it, so the
// shared subscription fields had two owners and an interleaved rebind could
// bind a port the status reader was reporting as closed. Run under -race.
func TestSubscriptionRebindRacesTheStatusReader(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	defer host.ServiceShutdown()
	service := NewConfigService(host)
	service.subscriptionActive = true

	// Two free ports so each rebind does real work instead of short-circuiting
	// on the already-bound port.
	first, second := freePort(t), freePort(t)
	var wg sync.WaitGroup
	start := make(chan struct{})
	// The real settings path: UpdateSettings saves, then calls the delivery hook
	// outside its own lock. Revision conflicts here are expected and harmless;
	// the point is the concurrent access to the subscription state.
	wg.Go(func() {
		<-start
		for i := range 12 {
			current := host.GetSettings(ctx)
			if !current.OK {
				continue
			}
			port := first
			if i%2 == 1 {
				port = second
			}
			host.UpdateSettings(ctx, SettingsUpdate{
				RefreshMinutes:   current.Data.RefreshMinutes,
				SubscriptionPort: &port,
				ExpectedRevision: current.Data.Revision,
			})
		}
	})
	wg.Go(func() {
		<-start
		for i := range 12 {
			service.rebindDelivery(first, "0")
			if i%2 == 1 {
				service.rebindDelivery(second, "0")
			}
		}
	})
	wg.Go(func() {
		<-start
		for range 12 {
			service.GetSubscriptionServerStatus(ctx)
			service.RebindSubscriptionServer(ctx)
		}
	})
	close(start)
	wg.Wait()
	service.subscriptions.Close()
}

// TestRebindDeliveryTakesTheWorkspaceLock pins the contract rebindDelivery owes
// bindSubscriptions. The hook used to read subscriptionActive and bind with no
// lock at all; it now takes workspace.mu, so a rebind issued while another
// goroutine holds the lock must wait instead of moving the listener underneath
// the holder.
func TestRebindDeliveryTakesTheWorkspaceLock(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	defer host.ServiceShutdown()
	service := NewConfigService(host)
	service.subscriptionActive = true

	port := freePort(t)
	host.mu.Lock()
	bound := make(chan struct{})
	go func() {
		defer close(bound)
		service.rebindDelivery(port, "0")
	}()
	select {
	case <-bound:
		host.mu.Unlock()
		t.Fatal("rebindDelivery bound the port without waiting for workspace.mu")
	case <-time.After(50 * time.Millisecond):
	}
	host.mu.Unlock()
	<-bound
	if !service.subscriptions.Listening() {
		t.Fatal("rebindDelivery did not bind an active subscription")
	}
	if service.subscriptionPort != port {
		t.Fatalf("rebound to port %d, want %d", service.subscriptionPort, port)
	}
	if listener, err := net.Listen("tcp4", delivery.Endpoint(port)); err == nil {
		listener.Close()
		t.Fatal("rebindDelivery reported a port it is not actually listening on")
	}
}

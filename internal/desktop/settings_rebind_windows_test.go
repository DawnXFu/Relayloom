package desktop

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"relayloom/internal/application/gateway"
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
// status-read paths against each other: the gateway snapshot is read while the
// settings path starts and retries the socket, so the shared state has one
// owner and an interleaved rebind can never report a port the socket does not
// serve. Run under -race.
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

// TestRebindDeliveryRunsOutsideTheWorkspaceLock pins the lock contract. The
// gateway drains the socket before it binds the next one, which can wait for a
// subscriber's download, so a rebind must never wait for workspace.mu: a
// settings read that holds it would otherwise be blocked for the length of that
// drain. The listener below is a fake, so the test moves the port without
// opening a socket.
func TestRebindDeliveryRunsOutsideTheWorkspaceLock(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	defer host.ServiceShutdown()
	service := NewConfigService(host)
	listener, ports := &fakeGatewayListener{}, &fakeGatewayPort{port: 40101}
	useGateway(t, service, listener, ports, &fakeGatewayPolicyStore{scope: gateway.ScopeLoopback})
	if snapshot := service.gateway.Start(ctx, "0"); !snapshot.Listening {
		t.Fatalf("gateway did not start: %+v", snapshot)
	}
	ports.setPort(40102)

	host.mu.Lock()
	rebound := make(chan struct{})
	go func() {
		defer close(rebound)
		service.rebindDelivery(40102, "0")
	}()
	select {
	case <-rebound:
		host.mu.Unlock()
	case <-time.After(5 * time.Second):
		host.mu.Unlock()
		t.Fatal("rebindDelivery waited for workspace.mu")
	}
	if snapshot := service.gateway.Snapshot(); !snapshot.Listening || snapshot.Port != 40102 {
		t.Fatalf("gateway = %+v, want a listener on 40102", snapshot)
	}
	if last := listener.lastBind(); last.Port != 40102 || last.Scope != gateway.ScopeLoopback {
		t.Fatalf("last bind = %+v, want loopback on 40102", last)
	}
}

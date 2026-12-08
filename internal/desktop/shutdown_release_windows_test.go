package desktop

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"

	"relayloom/internal/application/gateway"
	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/source"
	"relayloom/internal/infrastructure/delivery"
	"relayloom/internal/infrastructure/sqlite"
)

// TestPrepareShutdownReleasesThePortBeforeDraining pins the shutdown order. The
// listener used to close only after the two second drain wait, so a relaunch
// starting while the previous process was still quitting lost the port race
// against its own predecessor and reported a conflict with itself. The port has
// to be bindable as soon as prepareShutdown returns, with the drain still
// running.
func TestPrepareShutdownReleasesThePortBeforeDraining(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	defer host.ServiceShutdown()
	service := NewConfigService(host)
	port := freePort(t)
	settings := requireGenerationResult(t, host.GetSettings(ctx))
	_ = requireGenerationResult(t, host.UpdateSettings(ctx, SettingsUpdate{
		RefreshMinutes: settings.RefreshMinutes, SubscriptionPort: &port, ExpectedRevision: settings.Revision,
	}))
	// The policy store is a fake so the test never writes a machine-local file,
	// and the scope is loopback so the real socket stays on this machine.
	useGateway(t, service, gatewayListenerAdapter{server: service.subscriptions},
		gatewayPortReaderAdapter{workspace: workspace}, &fakeGatewayPolicyStore{scope: gateway.ScopeLoopback})
	if snapshot := service.gateway.Start(ctx, "0"); !snapshot.Listening {
		t.Fatalf("subscription listener did not bind: %+v", snapshot)
	}
	service.prepareShutdown()
	if service.subscriptions.Listening() {
		t.Fatal("prepareShutdown left the subscription listener open")
	}
	if snapshot := service.gateway.Snapshot(); snapshot.Listening || snapshot.Active {
		t.Fatalf("prepareShutdown left the gateway %+v", snapshot)
	}
	// A relaunch binds this exact port. It must succeed without waiting for
	// whatever the shutdown drain is still doing.
	reclaim, err := net.Listen("tcp4", delivery.Endpoint(port))
	if err != nil {
		t.Fatalf("port %d still held after prepareShutdown: %v", port, err)
	}
	if err := reclaim.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestPrepareShutdownCancelsTheActiveTask covers the probe that outlived its
// shutdown. ServiceShutdown cleared the pending task but never the running one,
// so a quit during detection left the probe holding the kernel gate until its
// thirty second timeout, and the next start refused to begin.
func TestPrepareShutdownCancelsTheActiveTask(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	defer host.ServiceShutdown()
	tasks, sources := NewTasksService(host), NewSourceService(host)
	requireGenerationResult(t, sources.CreateManualDefinition(ctx, ManualDefinitionDraft{
		Name: "Shutdown", URI: "ss://aes-128-gcm:fixture@127.0.0.1:8021",
	}))
	entered := make(chan struct{})
	tasks.runner = syntheticProbe(func(ctx context.Context, _ source.Connection, _ detection.Endpoint) detection.Result {
		close(entered)
		<-ctx.Done()
		return detection.Result{TCPState: detection.Indeterminate}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		tasks.runNext(ctx)
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("probe never started")
	}
	tasks.prepareShutdown()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("prepareShutdown did not cancel the active probe")
	}
}

// TestPrepareShutdownCancelsWhileTheWorkspaceLockIsHeld covers the quit that
// arrived during a settings save. An earlier shutdown reached the cancel
// handle through workspace.mu.TryLock, so a concurrent holder made it skip the
// cancel and left the probe running with the kernel gate until its timeout. The
// cancel handle now lives behind a leaf mutex and is always reachable.
func TestPrepareShutdownCancelsWhileTheWorkspaceLockIsHeld(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	defer host.ServiceShutdown()
	tasks, sources := NewTasksService(host), NewSourceService(host)
	requireGenerationResult(t, sources.CreateManualDefinition(ctx, ManualDefinitionDraft{
		Name: "Shutdown", URI: "ss://aes-128-gcm:fixture@127.0.0.1:8021",
	}))
	entered := make(chan struct{})
	cancelled := make(chan struct{})
	tasks.runner = syntheticProbe(func(ctx context.Context, _ source.Connection, _ detection.Endpoint) detection.Result {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		return detection.Result{TCPState: detection.Indeterminate}
	})
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		tasks.runNext(ctx)
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("probe never started")
	}

	host.mu.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		tasks.prepareShutdown()
	}()
	// Wait for the cancel to land before releasing the workspace lock. A
	// prepareShutdown that needs workspace.mu for the cancel blocks here and
	// trips the timeout instead of passing on a race.
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		host.mu.Unlock()
		<-done
		<-runDone
		t.Fatal("prepareShutdown did not cancel the active task while workspace.mu was held")
	}
	host.mu.Unlock()
	<-done
	<-runDone
}

// TestPrepareShutdownRefusesToRebindAfterClose covers the rebind that raced the
// quit. The gateway latches itself closed before it releases the socket and
// does not wait for workspace.mu, so a settings change holding the lock can no
// longer hide a reopen: every start, rebind, toggle and resume is refused.
func TestPrepareShutdownRefusesToRebindAfterClose(t *testing.T) {
	ctx := context.Background()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	defer host.ServiceShutdown()
	service := NewConfigService(host)

	port := freePort(t)
	settings := requireGenerationResult(t, host.GetSettings(ctx))
	_ = requireGenerationResult(t, host.UpdateSettings(ctx, SettingsUpdate{
		RefreshMinutes: settings.RefreshMinutes, SubscriptionPort: &port, ExpectedRevision: settings.Revision,
	}))
	host.mu.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.prepareShutdown()
	}()
	// Let prepareShutdown finish while the workspace lock is held: shutting down
	// must not need a lock another goroutine can pin.
	select {
	case <-done:
		host.mu.Unlock()
	case <-time.After(5 * time.Second):
		host.mu.Unlock()
		t.Fatal("prepareShutdown waited for workspace.mu")
	}
	if !service.shuttingDown.Load() {
		t.Fatal("prepareShutdown did not latch the service closed")
	}

	service.rebindDelivery(port, "0")
	if service.subscriptions.Listening() {
		t.Fatal("rebindDelivery reopened the subscription listener after shutdown")
	}
	if result := service.RebindSubscriptionServer(ctx); result.Error != nil {
		t.Fatal(result.Error)
	}
	if service.subscriptions.Listening() {
		t.Fatal("RebindSubscriptionServer reopened the subscription listener after shutdown")
	}
	if result := service.SetSubscriptionExternalAccess(ctx, true); result.Error != nil {
		t.Fatal(result.Error)
	}
	if service.subscriptions.Listening() {
		t.Fatal("SetSubscriptionExternalAccess reopened the subscription listener after shutdown")
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	probe, err := net.Listen("tcp4", delivery.Endpoint(0))
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

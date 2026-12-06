package desktop

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"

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
	service.subscriptionActive = true
	probe, err := net.Listen("tcp4", delivery.Endpoint(0))
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	service.bindSubscriptions(port, "0")
	if !service.subscriptions.Listening() {
		t.Fatal("subscription listener did not bind")
	}
	service.prepareShutdown()
	if service.subscriptions.Listening() {
		t.Fatal("prepareShutdown left the subscription listener open")
	}
	if service.subscriptionActive {
		t.Fatal("prepareShutdown left the subscription marked active")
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
	ctx := context.Background()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	defer host.ServiceShutdown()
	tasks := NewTasksService(host)
	cancelled := false
	tasks.claimActive("task-running", func() { cancelled = true })
	tasks.prepareShutdown()
	if !cancelled {
		t.Fatal("prepareShutdown did not cancel the active task")
	}
}

// TestPrepareShutdownCancelsWhileTheWorkspaceLockIsHeld covers the quit that
// arrived during a settings save. The earlier shutdown reached the cancel
// handle through workspace.mu.TryLock, so a concurrent holder made it skip the
// cancel and left the probe running with the kernel gate until its timeout. The
// cancel handle now lives behind a leaf mutex and is always reachable.
func TestPrepareShutdownCancelsWhileTheWorkspaceLockIsHeld(t *testing.T) {
	ctx := context.Background()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	defer host.ServiceShutdown()
	tasks := NewTasksService(host)
	cancelled := false
	tasks.claimActive("task-running", func() { cancelled = true })

	host.mu.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		tasks.prepareShutdown()
	}()
	// Wait for the cancel to land before releasing the workspace lock. A
	// prepareShutdown that needs workspace.mu for the cancel blocks here and
	// trips the timeout instead of passing on a race.
	deadline := time.After(2 * time.Second)
	for !cancelled {
		select {
		case <-deadline:
			host.mu.Unlock()
			<-done
			t.Fatal("prepareShutdown did not cancel the active task while workspace.mu was held")
		case <-time.After(5 * time.Millisecond):
		}
	}
	host.mu.Unlock()
	<-done
}

// TestPrepareShutdownRefusesToRebindAfterClose covers the rebind that raced the
// quit. prepareShutdown cleared subscriptionActive under workspace.mu.TryLock,
// so a settings change holding the lock made the clear a no-op and the rebind
// that followed reopened the listener on a port the process had released.
// The shuttingDown latch is independent of workspace.mu and every bind path
// consults it.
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
	service.subscriptionActive = true

	port := freePort(t)
	host.mu.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.prepareShutdown()
	}()
	// Let prepareShutdown run to completion while the workspace lock is held, so
	// the subscriptionActive clear cannot happen and the latch is the only thing
	// standing between shutdown and a reopened port.
	time.Sleep(50 * time.Millisecond)
	host.mu.Unlock()
	<-done
	if !service.shuttingDown.Load() {
		t.Fatal("prepareShutdown did not latch the service closed")
	}
	if !service.subscriptionActive {
		t.Fatal("test setup expected subscriptionActive to survive the locked shutdown")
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

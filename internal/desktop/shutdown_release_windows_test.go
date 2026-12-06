package desktop

import (
	"context"
	"net"
	"path/filepath"
	"testing"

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
	tasks.activeID = "task-running"
	tasks.cancelActive = func() { cancelled = true }
	tasks.prepareShutdown()
	if !cancelled {
		t.Fatal("prepareShutdown did not cancel the active task")
	}
}

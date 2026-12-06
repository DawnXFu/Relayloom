package desktop

import (
	"path/filepath"
	"testing"
)

// TestHostPrepareShutdownIsIdempotent covers the two teardown paths a quit can
// take: quitApp calls PrepareShutdown while the window is closing, then the
// deferred host.Close calls it again. Running the per-service shutdown twice
// must be safe, and Close must still close the workspace database.
func TestHostPrepareShutdownIsIdempotent(t *testing.T) {
	ctx := t.Context()
	host, err := OpenHost(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	host.PrepareShutdown()
	host.PrepareShutdown()
	if err := host.Close(); err != nil {
		t.Fatalf("Close after PrepareShutdown failed: %v", err)
	}
	// The workspace is closed now: a settings read must fail rather than panic.
	if _, err := host.workspace.Settings(ctx); err == nil {
		t.Fatal("workspace still readable after Close")
	}
}

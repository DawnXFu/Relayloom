package delivery

import (
	"errors"
	"net"
	"testing"
	"time"
)

// TestServerBindWinsTheShutdownRace covers the common relaunch case: the port
// is still held for a moment by the previous process, which is already on its
// way out. A single listen would fail; the bounded retry waits it out.
func TestServerBindWinsTheShutdownRace(t *testing.T) {
	blocker, err := net.Listen("tcp4", Endpoint(0))
	if err != nil {
		t.Fatal(err)
	}
	port := blocker.Addr().(*net.TCPAddr).Port
	released := make(chan struct{})
	go func() {
		time.Sleep(bindBackoff / 2)
		_ = blocker.Close()
		close(released)
	}()
	server := NewServer(nil)
	if err := server.Bind(port, nil); err != nil {
		t.Fatalf("bind did not wait out the previous owner: %v", err)
	}
	t.Cleanup(server.Close)
	<-released
	if !server.Listening() {
		t.Fatal("bind succeeded but left no listener")
	}
}

// TestServerConflictNamesTheOwner keeps the conflict sentinel while adding the
// process name, so the UI can tell the user what to close.
func TestServerConflictNamesTheOwner(t *testing.T) {
	blocker, err := net.Listen("tcp4", Endpoint(0))
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	port := blocker.Addr().(*net.TCPAddr).Port
	server := NewServer(nil)
	err = server.Bind(port, nil)
	if !errors.Is(err, ErrPortConflict) {
		t.Fatalf("expected ErrPortConflict, got %v", err)
	}
	var conflict *ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("expected a ConflictError, got %T", err)
	}
	if conflict.Port != port {
		t.Fatalf("conflict reports port %d, want %d", conflict.Port, port)
	}
	if conflict.Owner == "" {
		t.Fatal("conflict did not name the owning process")
	}
	if server.Listening() {
		t.Fatal("failed bind left a listener behind")
	}
}

// TestReclaimStaleOwnerNeverEndsThisProcess is the safety guard for the
// self-eviction path: a port held by the running program must never be
// reclaimed, or the program would terminate itself.
func TestReclaimStaleOwnerNeverEndsThisProcess(t *testing.T) {
	blocker, err := net.Listen("tcp4", Endpoint(0))
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	port := blocker.Addr().(*net.TCPAddr).Port
	reclaimed, err := ReclaimStaleOwner(port)
	if err != nil {
		t.Fatalf("reclaim reported an error: %v", err)
	}
	if reclaimed {
		t.Fatal("reclaim targeted a process owned by this program")
	}
}

// TestReclaimStaleOwnerIgnoresAFreePort keeps the lookup quiet when there is
// nothing holding the port.
func TestReclaimStaleOwnerIgnoresAFreePort(t *testing.T) {
	reclaimed, err := ReclaimStaleOwner(freePort(t))
	if err != nil {
		t.Fatalf("reclaim reported an error: %v", err)
	}
	if reclaimed {
		t.Fatal("reclaim targeted a port nobody holds")
	}
}

// TestPortDeniedIsNotAConflict pins the sentinel split: a permission failure
// and an occupied port have different remedies and must stay distinguishable.
func TestPortDeniedIsNotAConflict(t *testing.T) {
	if errors.Is(ErrPortDenied, ErrPortConflict) || errors.Is(ErrPortConflict, ErrPortDenied) {
		t.Fatal("port denied and port conflict must not share a sentinel")
	}
}

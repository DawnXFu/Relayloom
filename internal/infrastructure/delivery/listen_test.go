package delivery

import (
	"bytes"
	"errors"
	"net"
	"os"
	"os/exec"
	"strconv"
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

// portHolderEnv marks the helper process below. It carries the port to hold.
const portHolderEnv = "RELAYLOOM_TEST_PORT_HOLDER"

// TestPortHolderChild is not a test: it is the helper the reclaim test starts.
// Running it as a child of this same binary makes its executable name and
// account match the parent, which is exactly the shape of a stale Relayloom.
func TestPortHolderChild(t *testing.T) {
	raw := os.Getenv(portHolderEnv)
	if raw == "" {
		t.Skip("helper process for TestReclaimStaleOwnerEndsAVerifiedStaleInstance")
	}
	port, err := strconv.Atoi(raw)
	if err != nil {
		t.Fatalf("helper received a bad port: %v", err)
	}
	listener, err := net.Listen("tcp4", Endpoint(port))
	if err != nil {
		t.Fatalf("helper could not bind %d: %v", port, err)
	}
	defer listener.Close()
	// Hold the port until the parent ends this process. The deadline only
	// matters if the parent fails, so a broken test cannot leak a process.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
}

// TestReclaimStaleOwnerEndsAVerifiedStaleInstance covers the eviction itself,
// not just the refusal to evict this process. A previous instance that is still
// alive but has already given up its single-instance claim holds the port; the
// next launch has to take it back, and the only way to verify that is to end a
// real process that really holds the port.
func TestReclaimStaleOwnerEndsAVerifiedStaleInstance(t *testing.T) {
	port := freePort(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=TestPortHolderChild")
	cmd.Env = append(os.Environ(), portHolderEnv+"="+strconv.Itoa(port))
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() {
		if cmd.ProcessState == nil || !cmd.ProcessState.Exited() {
			_ = cmd.Process.Kill()
		}
	})
	waitForListener(t, port)
	reclaimed, err := ReclaimStaleOwner(port)
	if err != nil {
		t.Fatalf("reclaim failed: %v", err)
	}
	if !reclaimed {
		t.Fatalf("reclaim did not end the verified stale owner\n%s", output.String())
	}
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Fatal("stale owner still running after reclaim")
	}
	listener, err := net.Listen("tcp4", Endpoint(port))
	if err != nil {
		t.Fatalf("port %d still held after reclaim: %v", port, err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
}

// waitForListener blocks until something accepts connections on the port, so
// the reclaim runs against a bound socket rather than a race.
func waitForListener(t *testing.T, port int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp4", Endpoint(port), 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("nothing listened on port %d in time", port)
}

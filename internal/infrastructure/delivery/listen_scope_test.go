package delivery

import (
	"errors"
	"net"
	"testing"

	"relayloom/internal/infrastructure/platform"
)

func TestBinderListenWithRetryUsesTheRequestedScope(t *testing.T) {
	netstub := &fakeNet{}
	b := binder{listen: netstub.listen, owners: func(int, bool) ([]platform.PortOwner, error) { return nil, nil }}
	listener, err := b.listenWithRetry("0.0.0.0", 27891, true)
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	networks, addresses, _ := netstub.snapshot()
	if len(networks) != 1 || networks[0] != "tcp4" || len(addresses) != 1 || addresses[0] != "0.0.0.0:27891" {
		t.Fatalf("listen called with networks %v addresses %v, want one tcp4 0.0.0.0:27891", networks, addresses)
	}
}

// TestBinderConflictReportUsesTheRequestedScope keeps the wider scan behind the
// external scope: a listener on a single NIC is invisible to a loopback bind and
// a conflict to an external one.
func TestBinderConflictReportUsesTheRequestedScope(t *testing.T) {
	var scopes []bool
	b := binder{
		owners: func(_ int, allIPv4 bool) ([]platform.PortOwner, error) {
			scopes = append(scopes, allIPv4)
			if !allIPv4 {
				return nil, nil
			}
			return []platform.PortOwner{{PID: 4242, Executable: "wireguard.exe"}}, nil
		},
		terminate: func(int) error {
			t.Fatal("reporting a conflict must not end a process")
			return nil
		},
	}
	loopbackErr := b.describeConflict(7891, false, ErrPortConflict)
	if !errors.Is(loopbackErr, ErrPortConflict) {
		t.Fatalf("loopback conflict = %v, want ErrPortConflict", loopbackErr)
	}
	var conflict *ConflictError
	if errors.As(loopbackErr, &conflict) {
		t.Fatalf("loopback scope reported a NIC owner: %+v", conflict)
	}
	externalErr := b.describeConflict(7891, true, ErrPortConflict)
	if !errors.As(externalErr, &conflict) {
		t.Fatalf("external conflict = %v, want a ConflictError", externalErr)
	}
	if conflict.Port != 7891 || conflict.Owner != "wireguard.exe (PID 4242)" {
		t.Fatalf("external conflict = %+v, want port 7891 held by wireguard.exe", conflict)
	}
	if !errors.Is(externalErr, ErrPortConflict) {
		t.Fatalf("external conflict lost the sentinel: %v", externalErr)
	}
	if want := []bool{false, true}; len(scopes) != len(want) || scopes[0] != want[0] || scopes[1] != want[1] {
		t.Fatalf("scopes queried = %v, want %v", scopes, want)
	}
}

// TestBinderReclaimOnlyEndsAVerifiedStaleInstance covers the eviction decision
// without ending anything: only another process with this program's name, on
// this account, that is not this process, is a stale instance.
func TestBinderReclaimOnlyEndsAVerifiedStaleInstance(t *testing.T) {
	self := selfExecutable()
	if self == "" {
		t.Fatal("this test needs the running executable name")
	}
	var scopes []bool
	var terminated []int
	b := binder{
		owners: func(_ int, allIPv4 bool) ([]platform.PortOwner, error) {
			scopes = append(scopes, allIPv4)
			return []platform.PortOwner{
				{PID: 1, Executable: self, SameUser: false},
				{PID: 2, Executable: "other.exe", SameUser: true},
				{PID: 3, Executable: self, SameUser: true, Self: true},
				{PID: 4},
				{PID: 5, Executable: self, SameUser: true},
				{PID: 6, Executable: self, SameUser: true},
			}, nil
		},
		terminate: func(pid int) error {
			terminated = append(terminated, pid)
			return nil
		},
	}
	reclaimed, err := b.reclaimStaleOwner(27891, true)
	if err != nil {
		t.Fatalf("reclaim failed: %v", err)
	}
	if !reclaimed {
		t.Fatal("reclaim reported no stale instance")
	}
	if len(terminated) != 2 || terminated[0] != 5 || terminated[1] != 6 {
		t.Fatalf("terminated PIDs = %v, want [5 6]", terminated)
	}
	if len(scopes) != 1 || !scopes[0] {
		t.Fatalf("scopes queried = %v, want the external scope", scopes)
	}
}

func TestBinderReclaimReportsATerminateFailure(t *testing.T) {
	self := selfExecutable()
	if self == "" {
		t.Fatal("this test needs the running executable name")
	}
	b := binder{
		owners: func(int, bool) ([]platform.PortOwner, error) {
			return []platform.PortOwner{{PID: 5, Executable: self, SameUser: true}}, nil
		},
		terminate: func(int) error { return errors.New("access denied") },
	}
	reclaimed, err := b.reclaimStaleOwner(27891, false)
	if err == nil {
		t.Fatal("reclaim hid the terminate failure")
	}
	if reclaimed {
		t.Fatal("reclaim claimed a success after a failure")
	}
}

func TestReclaimStaleOwnerForScopeKeepsTheLoopbackDefault(t *testing.T) {
	port := freePort(t)
	reclaimed, err := ReclaimStaleOwnerForScope(port, true)
	if err != nil {
		t.Fatalf("reclaim reported an error: %v", err)
	}
	if reclaimed {
		t.Fatal("reclaim targeted a port nobody holds")
	}
	if _, err := ReclaimStaleOwner(port); err != nil {
		t.Fatalf("loopback reclaim reported an error: %v", err)
	}
}

// TestBinderRetriesAConflictBeforeGivingUp keeps the relaunch race covered for
// the external scope, where the first listen fails and the next one succeeds.
func TestBinderRetriesAConflictBeforeGivingUp(t *testing.T) {
	attempts := 0
	netstub := &fakeNet{}
	b := binder{
		listen: func(network, address string) (net.Listener, error) {
			attempts++
			if attempts == 1 {
				return nil, conflictListenError()
			}
			return netstub.listen(network, address)
		},
		owners: func(int, bool) ([]platform.PortOwner, error) { return nil, nil },
	}
	listener, err := b.listenWithRetry("0.0.0.0", 27891, true)
	if err != nil {
		t.Fatalf("listen did not wait out the previous owner: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	if attempts != 2 {
		t.Fatalf("listen was attempted %d times, want 2", attempts)
	}
}

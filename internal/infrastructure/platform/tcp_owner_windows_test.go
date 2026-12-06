//go:build windows

package platform

import (
	"net"
	"testing"
)

// TestPortOwnersSeesAWildcardListener pins the wildcard case. A process
// listening on 0.0.0.0:<port> also blocks net.Listen("tcp4",
// "127.0.0.1:<port>") with WSAEADDRINUSE, but the lookup used to match only
// 127.0.0.1 rows, so the user was told the port was in use and never learned
// which program held it.
func TestPortOwnersSeesAWildcardListener(t *testing.T) {
	listener, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	owners, err := PortOwners(port)
	if err != nil {
		t.Fatal(err)
	}
	if len(owners) == 0 {
		t.Fatalf("PortOwners(%d) found no owner for a 0.0.0.0 listener", port)
	}
	found := false
	for _, owner := range owners {
		if owner.Self {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("PortOwners(%d) = %+v, want this process among the owners", port, owners)
	}
}

// TestPortOwnersSeesALoopbackListener covers the ordinary shape, so a change
// that only fixes the wildcard path cannot silently drop loopback.
func TestPortOwnersSeesALoopbackListener(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	owners, err := PortOwners(port)
	if err != nil {
		t.Fatal(err)
	}
	if len(owners) == 0 || !owners[0].Self {
		t.Fatalf("PortOwners(%d) = %+v, want this process first", port, owners)
	}
}

// TestPortOwnersReportsAnUnusedPort keeps the empty answer honest: a free port
// must not report a stale owner, or the reclaim path would act on nothing.
func TestPortOwnersReportsAnUnusedPort(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	owners, err := PortOwners(port)
	if err != nil {
		t.Fatal(err)
	}
	if len(owners) != 0 {
		t.Fatalf("PortOwners(%d) = %+v, want no owners for a free port", port, owners)
	}
}

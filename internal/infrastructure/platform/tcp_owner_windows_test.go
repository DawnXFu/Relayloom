//go:build windows

package platform

import (
	"net"
	"slices"
	"testing"
)

func TestListeningPIDsIncludesWildcardAfterLoopback(t *testing.T) {
	const port = 8080
	const networkPort = 0x901f // 8080 in network byte order, read as a DWORD.
	rows := []mibTCPRowOwnerPID{
		{State: tcpStateListen, LocalAddr: wildcardIPv4, LocalPort: networkPort, OwningPID: 20},
		{State: tcpStateListen, LocalAddr: loopbackIPv4, LocalPort: networkPort, OwningPID: 10},
		{State: tcpStateListen, LocalAddr: wildcardIPv4, LocalPort: networkPort, OwningPID: 10},
		{State: 5, LocalAddr: wildcardIPv4, LocalPort: networkPort, OwningPID: 30},
		{State: tcpStateListen, LocalAddr: wildcardIPv4, LocalPort: networkPort + 1, OwningPID: 40},
	}
	if got, want := listeningPIDs(rows, port), []uint32{10, 20}; !slices.Equal(got, want) {
		t.Fatalf("listeningPIDs(%d) = %v, want %v", port, got, want)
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

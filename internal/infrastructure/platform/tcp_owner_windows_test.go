//go:build windows

package platform

import (
	"net"
	"slices"
	"testing"
)

// ipv4DWORD builds the in-memory DWORD a MIB_TCPROW_OWNER_PID holds for an IPv4
// address: the four octets in network order, read back little-endian.
func ipv4DWORD(a, b, c, d byte) uint32 {
	return uint32(a) | uint32(b)<<8 | uint32(c)<<16 | uint32(d)<<24
}

// networkPortDWORD builds the value a MIB_TCPROW_OWNER_PID carries for a port in
// network byte order, read back as a little-endian DWORD.
func networkPortDWORD(port int) uint32 {
	return uint32(port&0xff)<<8 | uint32(port>>8&0xff)
}

func TestNetworkPortDWORDRoundTripsThroughSwapPort(t *testing.T) {
	for _, port := range []int{1, 8080, 7891, 27891, 65535} {
		if got := swapPort(networkPortDWORD(port)); got != port {
			t.Fatalf("swapPort(networkPortDWORD(%d)) = %d", port, got)
		}
	}
}

func TestIPv4DWORDMatchesTheWildcardAndLoopbackConstants(t *testing.T) {
	if got := ipv4DWORD(127, 0, 0, 1); got != loopbackIPv4 {
		t.Fatalf("ipv4DWORD(127,0,0,1) = %#x, want %#x", got, loopbackIPv4)
	}
	if got := ipv4DWORD(0, 0, 0, 0); got != wildcardIPv4 {
		t.Fatalf("ipv4DWORD(0,0,0,0) = %#x, want %#x", got, wildcardIPv4)
	}
}

func TestListeningPIDsForScopeReportsNICListenersOnlyForAllIPv4(t *testing.T) {
	const port = 27891
	networkPort := networkPortDWORD(port)
	wireGuard := ipv4DWORD(10, 66, 66, 4)
	lan := ipv4DWORD(192, 168, 1, 20)
	otherNIC := ipv4DWORD(10, 0, 0, 9)
	rows := []mibTCPRowOwnerPID{
		{State: tcpStateListen, LocalAddr: wireGuard, LocalPort: networkPort, OwningPID: 30},
		{State: tcpStateListen, LocalAddr: wildcardIPv4, LocalPort: networkPort, OwningPID: 20},
		{State: tcpStateListen, LocalAddr: loopbackIPv4, LocalPort: networkPort, OwningPID: 10},
		// A second row for the same process on another NIC must not repeat it.
		{State: tcpStateListen, LocalAddr: lan, LocalPort: networkPort, OwningPID: 10},
		{State: tcpStateListen, LocalAddr: otherNIC, LocalPort: networkPort, OwningPID: 40},
		// Not listening, or listening on another port: never a conflict.
		{State: 5, LocalAddr: wireGuard, LocalPort: networkPort, OwningPID: 50},
		{State: tcpStateListen, LocalAddr: wireGuard, LocalPort: networkPort + 1, OwningPID: 60},
	}
	if got, want := listeningPIDsForScope(rows, port, false), []uint32{10, 20}; !slices.Equal(got, want) {
		t.Fatalf("listeningPIDsForScope(%d, false) = %v, want %v", port, got, want)
	}
	if got, want := listeningPIDsForScope(rows, port, true), []uint32{10, 20, 30, 40}; !slices.Equal(got, want) {
		t.Fatalf("listeningPIDsForScope(%d, true) = %v, want %v", port, got, want)
	}
}

// TestListeningPIDsForScopeKeepsWildcardAndLoopbackFirst pins the order the
// conflict report relies on, so the strongest evidence is always reported first
// in both scopes.
func TestListeningPIDsForScopeKeepsWildcardAndLoopbackFirst(t *testing.T) {
	const port = 7891
	networkPort := networkPortDWORD(port)
	nic := ipv4DWORD(10, 66, 66, 4)
	rows := []mibTCPRowOwnerPID{
		{State: tcpStateListen, LocalAddr: nic, LocalPort: networkPort, OwningPID: 1},
		{State: tcpStateListen, LocalAddr: wildcardIPv4, LocalPort: networkPort, OwningPID: 2},
		{State: tcpStateListen, LocalAddr: loopbackIPv4, LocalPort: networkPort, OwningPID: 3},
	}
	for _, allIPv4 := range []bool{false, true} {
		got := listeningPIDsForScope(rows, port, allIPv4)
		if len(got) < 2 || got[0] != 3 || got[1] != 2 {
			t.Fatalf("listeningPIDsForScope(%d, %v) = %v, want loopback then wildcard first", port, allIPv4, got)
		}
	}
}

// TestPortOwnersForScopeKeepsTheLoopbackAnswer covers the unchanged scope so a
// change to the all-IPv4 scan cannot silently drop loopback reporting.
func TestPortOwnersForScopeKeepsTheLoopbackAnswer(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	for _, allIPv4 := range []bool{false, true} {
		owners, err := PortOwnersForScope(port, allIPv4)
		if err != nil {
			t.Fatal(err)
		}
		if len(owners) == 0 || !owners[0].Self {
			t.Fatalf("PortOwnersForScope(%d, %v) = %+v, want this process first", port, allIPv4, owners)
		}
	}
}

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
	if got, want := listeningPIDsForScope(rows, port, false), []uint32{10, 20}; !slices.Equal(got, want) {
		t.Fatalf("listeningPIDsForScope(%d) = %v, want %v", port, got, want)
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

func TestListeningPIDsForHostIsolatesSingleNICConflicts(t *testing.T) {
	const port = 27891
	networkPort := networkPortDWORD(port)
	wireGuard := ipv4DWORD(10, 66, 66, 4)
	lan := ipv4DWORD(192, 168, 1, 20)
	rows := []mibTCPRowOwnerPID{
		{State: tcpStateListen, LocalAddr: loopbackIPv4, LocalPort: networkPort, OwningPID: 10},
		{State: tcpStateListen, LocalAddr: lan, LocalPort: networkPort, OwningPID: 20},
		{State: tcpStateListen, LocalAddr: wildcardIPv4, LocalPort: networkPort, OwningPID: 30},
		{State: tcpStateListen, LocalAddr: wireGuard, LocalPort: networkPort, OwningPID: 40},
	}

	// Single-NIC conflict scan must report only the target NIC IP then 0.0.0.0,
	// ignoring both loopback and unrelated NICs.
	if got, want := listeningPIDsForHost(rows, port, "10.66.66.4"), []uint32{40, 30}; !slices.Equal(got, want) {
		t.Fatalf("listeningPIDsForHost(10.66.66.4) = %v, want %v", got, want)
	}
	if got, want := listeningPIDsForHost(rows, port, "192.168.1.20"), []uint32{20, 30}; !slices.Equal(got, want) {
		t.Fatalf("listeningPIDsForHost(192.168.1.20) = %v, want %v", got, want)
	}
	if got := listeningPIDsForHost(rows, port, "not-an-ip"); len(got) != 0 {
		t.Fatalf("listeningPIDsForHost(invalid) = %v, want empty", got)
	}
}

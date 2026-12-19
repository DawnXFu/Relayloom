//go:build windows

package platform

import (
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// PortOwner is one process holding a loopback TCP port. The lookup never fails
// the caller for a single inaccessible process: a higher-integrity owner is
// reported with an empty Executable and SameUser false, because a process this
// account cannot open is by definition not one it may reclaim.
type PortOwner struct {
	PID        int
	Executable string
	// SameUser reports whether the process token belongs to the account running
	// this program.
	SameUser bool
	// Self reports whether the owner is the calling process.
	Self bool
}

// Addresses a conflict can come from. The delivery server binds 127.0.0.1, but
// a process listening on 0.0.0.0 holds every local address including loopback,
// so both shapes block the bind and both must be reported.
const (
	loopbackIPv4        = 0x0100007F // 127.0.0.1 in network byte order, read as a DWORD
	wildcardIPv4        = 0          // 0.0.0.0 in network byte order, read as a DWORD
	tcpTableOwnerPIDAll = 5
	addressFamilyIPv4   = 2
	tcpStateListen      = 2
	// tcpTableAttempts bounds the sizing/fetch retry. The table can grow between
	// the two calls; three tries covers ordinary churn without spinning.
	tcpTableAttempts = 3
)

// mibTCPRowOwnerPID mirrors MIB_TCPROW_OWNER_PID from iphlpapi.h.
type mibTCPRowOwnerPID struct {
	State      uint32
	LocalAddr  uint32
	LocalPort  uint32
	RemoteAddr uint32
	RemotePort uint32
	OwningPID  uint32
}

// mibTCPTableOwnerPID mirrors MIB_TCPTABLE_OWNER_PID: a row count followed by
// that many rows in one allocation.
type mibTCPTableOwnerPID struct {
	NumEntries uint32
	Table      [1]mibTCPRowOwnerPID
}

var (
	getExtendedTcpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")
	currentUserOnce     sync.Once
	currentUserSID      *windows.SID
)

// PortOwners lists the processes holding a TCP port this program could bind on
// loopback. Listeners on 127.0.0.1 come before listeners on 0.0.0.0, and
// listeners come before any transient connection sharing the port number, so a
// caller deciding whether a port is stale sees the strongest evidence first.
func PortOwners(port int) ([]PortOwner, error) {
	return PortOwnersForScope(port, false)
}

// PortOwnersForScope lists the processes holding a TCP port for the requested
// bind scope. The loopback scope is exactly what PortOwners reports: 127.0.0.1
// listeners then 0.0.0.0 listeners, because a wildcard listener holds loopback
// too. The all-IPv4 scope adds every other address listening on the port, so a
// process bound to one NIC (a LAN address, a WireGuard address such as
// 10.66.66.4) is reported as a conflict with a bind on 0.0.0.0 even though it
// never touches 127.0.0.1.
func PortOwnersForScope(port int, allIPv4 bool) ([]PortOwner, error) {
	if allIPv4 {
		return PortOwnersForHost(port, "0.0.0.0")
	}
	return PortOwnersForHost(port, "127.0.0.1")
}

// PortOwnersForHost lists the processes holding port on the requested IPv4 bind
// host. A loopback host scans 127.0.0.1 then 0.0.0.0; the wildcard host scans
// 127.0.0.1, 0.0.0.0 and every single-NIC listener; a concrete single-NIC IPv4
// host scans only that NIC IP then 0.0.0.0 so an unrelated loopback or other-NIC
// listener is never misattributed as a conflict.
func PortOwnersForHost(port int, host string) ([]PortOwner, error) {
	rows, err := readTCPTable()
	if err != nil {
		return nil, err
	}
	self := uint32(windows.GetCurrentProcessId())
	pids := listeningPIDsForHost(rows, port, host)
	owners := make([]PortOwner, 0, len(pids))
	for _, pid := range pids {
		executable, sameAccount := describeProcess(pid)
		owners = append(owners, PortOwner{PID: int(pid), Executable: executable, SameUser: sameAccount, Self: pid == self})
	}
	return owners, nil
}

// listeningPIDsForScope selects the owner PIDs of the listeners holding port.
// Kept as a thin delegate over listeningPIDsForHost for existing callers/tests.
func listeningPIDsForScope(rows []mibTCPRowOwnerPID, port int, allIPv4 bool) []uint32 {
	if allIPv4 {
		return listeningPIDsForHost(rows, port, "0.0.0.0")
	}
	return listeningPIDsForHost(rows, port, "127.0.0.1")
}

func listeningPIDsForHost(rows []mibTCPRowOwnerPID, port int, host string) []uint32 {
	pids := make([]uint32, 0, 4)
	seen := make(map[uint32]bool, 4)
	collect := func(row mibTCPRowOwnerPID) {
		if row.State != tcpStateListen || swapPort(row.LocalPort) != port || seen[row.OwningPID] {
			return
		}
		seen[row.OwningPID] = true
		pids = append(pids, row.OwningPID)
	}
	trimmed := strings.TrimSpace(host)
	if trimmed == "" || trimmed == "127.0.0.1" {
		for _, address := range []uint32{loopbackIPv4, wildcardIPv4} {
			for _, row := range rows {
				if row.LocalAddr == address {
					collect(row)
				}
			}
		}
		return pids
	}
	if trimmed == "0.0.0.0" {
		for _, address := range []uint32{loopbackIPv4, wildcardIPv4} {
			for _, row := range rows {
				if row.LocalAddr == address {
					collect(row)
				}
			}
		}
		for _, row := range rows {
			if row.LocalAddr == loopbackIPv4 || row.LocalAddr == wildcardIPv4 {
				continue
			}
			collect(row)
		}
		return pids
	}
	target, ok := ipv4HostToDWORD(trimmed)
	if !ok {
		return nil
	}
	for _, address := range []uint32{target, wildcardIPv4} {
		for _, row := range rows {
			if row.LocalAddr == address {
				collect(row)
			}
		}
	}
	return pids
}

func ipv4HostToDWORD(host string) (uint32, bool) {
	addr, err := netip.ParseAddr(host)
	if err != nil || !addr.IsValid() || !addr.Is4() {
		return 0, false
	}
	b := addr.As4()
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24, true
}

// readTCPTable fetches the IPv4 TCP table with owner PIDs. GetExtendedTcpTable
// reports its status in the return value, not through SetLastError, so the
// errno LazyProc.Call also returns is ignored: reading it would report a stale
// thread error. The table can grow between the sizing call and the fetch, so
// the pair is retried a bounded number of times on ERROR_INSUFFICIENT_BUFFER.
func readTCPTable() ([]mibTCPRowOwnerPID, error) {
	for range tcpTableAttempts {
		var size uint32
		// The sizing call always reports ERROR_INSUFFICIENT_BUFFER; its only
		// useful output is the buffer length.
		_, _, _ = getExtendedTcpTable.Call(0, uintptr(unsafe.Pointer(&size)), 1, addressFamilyIPv4, tcpTableOwnerPIDAll, 0)
		if size < uint32(unsafe.Offsetof(mibTCPTableOwnerPID{}.Table)) {
			// An empty table is reported as zero bytes on some builds.
			return nil, nil
		}
		buffer := make([]byte, size)
		ret, _, _ := getExtendedTcpTable.Call(uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&size)),
			1, addressFamilyIPv4, tcpTableOwnerPIDAll, 0)
		if ret == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			// The table grew between the calls; the sizing value was rewritten
			// with the new requirement, so the next attempt allocates enough.
			continue
		}
		if ret != 0 {
			return nil, syscall.Errno(ret)
		}
		table := (*mibTCPTableOwnerPID)(unsafe.Pointer(&buffer[0]))
		header := int(unsafe.Offsetof(mibTCPTableOwnerPID{}.Table))
		rowSize := int(unsafe.Sizeof(mibTCPRowOwnerPID{}))
		// The count comes from the OS, so it is validated against the buffer it
		// arrived in before the slice is built over it.
		if len(buffer) < header+int(table.NumEntries)*rowSize {
			return nil, syscall.ERROR_INSUFFICIENT_BUFFER
		}
		if table.NumEntries == 0 {
			return nil, nil
		}
		return unsafe.Slice(&table.Table[0], table.NumEntries), nil
	}
	return nil, syscall.ERROR_INSUFFICIENT_BUFFER
}

// swapPort converts a port stored in network byte order inside a DWORD.
func swapPort(value uint32) int {
	return int(value&0xff)<<8 | int(value>>8&0xff)
}

// TerminateOwner ends one process by id. Callers decide whether the process is
// theirs to end; this only performs the syscall and reports the failure.
func TerminateOwner(pid int) error {
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	return windows.TerminateProcess(handle, 1)
}

// describeProcess resolves the executable base name and whether the process
// belongs to the current account.
func describeProcess(pid uint32) (string, bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(handle)
	executable := ""
	name := make([]uint16, windows.MAX_PATH)
	length := uint32(len(name))
	if err := windows.QueryFullProcessImageName(handle, 0, &name[0], &length); err == nil {
		executable = filepath.Base(windows.UTF16ToString(name[:length]))
	}
	return executable, sameUser(handle)
}

// sameUser compares the process token user with the account running this
// program. An unreadable token is treated as a different account so no reclaim
// is ever attempted against a process this account cannot inspect.
func sameUser(process windows.Handle) bool {
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return false
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return false
	}
	current := currentUser()
	return current != nil && current.Equals(user.User.Sid)
}

func currentUser() *windows.SID {
	currentUserOnce.Do(func() {
		user, err := windows.GetCurrentProcessToken().GetTokenUser()
		if err != nil {
			return
		}
		currentUserSID = user.User.Sid
	})
	return currentUserSID
}

//go:build windows

package platform

import (
	"path/filepath"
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

// Loopback addresses a conflict can come from. The delivery server binds
// 127.0.0.1 only, so a port held on another interface is not this program's
// conflict.
const (
	loopbackIPv4        = 0x0100007F // 127.0.0.1 in network byte order, read as a DWORD
	tcpTableOwnerPIDAll = 5
	addressFamilyIPv4   = 2
	tcpStateListen      = 2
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

// PortOwners lists the processes holding a loopback TCP port. Listening sockets
// come first so a caller deciding whether a port is stale sees the listener
// before any transient connection that shares the port number.
func PortOwners(port int) ([]PortOwner, error) {
	var size uint32
	// The sizing call always reports ERROR_INSUFFICIENT_BUFFER; its only useful
	// output is the buffer length.
	_, _, _ = getExtendedTcpTable.Call(0, uintptr(unsafe.Pointer(&size)), 1, addressFamilyIPv4, tcpTableOwnerPIDAll, 0)
	if size == 0 {
		return nil, nil
	}
	buffer := make([]byte, size)
	// LazyProc.Call reports a failure as the error interface holding a
	// syscall.Errno, so a zero errno still compares non-nil against nil.
	if _, _, errno := getExtendedTcpTable.Call(uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&size)),
		1, addressFamilyIPv4, tcpTableOwnerPIDAll, 0); errno != syscall.Errno(0) {
		return nil, errno
	}
	table := (*mibTCPTableOwnerPID)(unsafe.Pointer(&buffer[0]))
	if table.NumEntries == 0 {
		return nil, nil
	}
	rows := unsafe.Slice(&table.Table[0], table.NumEntries)
	owners := make([]PortOwner, 0, len(rows))
	seen := make(map[uint32]bool, len(rows))
	self := uint32(windows.GetCurrentProcessId())
	for _, row := range rows {
		if row.LocalAddr != loopbackIPv4 || swapPort(row.LocalPort) != port {
			continue
		}
		if row.State != tcpStateListen {
			continue
		}
		if seen[row.OwningPID] {
			continue
		}
		seen[row.OwningPID] = true
		executable, sameUser := describeProcess(row.OwningPID)
		owners = append(owners, PortOwner{PID: int(row.OwningPID), Executable: executable, SameUser: sameUser, Self: row.OwningPID == self})
	}
	return owners, nil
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

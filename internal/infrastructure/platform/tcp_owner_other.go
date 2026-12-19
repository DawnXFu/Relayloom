//go:build !windows

package platform

// PortOwner is one process holding a loopback TCP port. Only the Windows build
// can resolve an owner, so on other platforms a conflict is reported without
// process details.
type PortOwner struct {
	PID        int
	Executable string
	SameUser   bool
	Self       bool
}

// PortOwners reports the processes holding a loopback TCP port. Ownership
// lookup is a Windows-only capability: elsewhere the port is simply in use.
func PortOwners(port int) ([]PortOwner, error) { return PortOwnersForScope(port, false) }

// PortOwnersForScope reports the processes holding a TCP port for the requested
// bind scope. Only Windows can resolve an owner, so elsewhere both scopes stay
// empty and the bind failure is reported without process details.
func PortOwnersForScope(int, bool) ([]PortOwner, error) { return nil, nil }

// PortOwnersForHost reports the processes holding a TCP port for one IPv4 bind
// host. Only Windows resolves process owners.
func PortOwnersForHost(int, string) ([]PortOwner, error) { return nil, nil }

// TerminateOwner ends one process by id. Only the Windows build performs it.
func TerminateOwner(int) error { return nil }

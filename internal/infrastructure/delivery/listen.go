package delivery

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"relayloom/internal/infrastructure/platform"
)

// binder is the syscall surface a bind needs. Keeping it a value with injectable
// fields lets a test drive the retry, the conflict report and the reclaim path
// for a scope this machine must not bind for real.
type binder struct {
	listen        func(network, address string) (net.Listener, error)
	owners        func(port int, allIPv4 bool) ([]platform.PortOwner, error)
	ownersForHost func(port int, host string) ([]platform.PortOwner, error)
	terminate     func(pid int) error
}

// makeBinder fills the defaults: a real TCP listener and the platform owner scan.
func makeBinder(
	listen func(network, address string) (net.Listener, error),
	owners func(port int, allIPv4 bool) ([]platform.PortOwner, error),
	ownersForHost func(port int, host string) ([]platform.PortOwner, error),
) binder {
	if listen == nil {
		listen = net.Listen
	}
	if owners == nil && ownersForHost == nil {
		ownersForHost = platform.PortOwnersForHost
	}
	return binder{listen: listen, owners: owners, ownersForHost: ownersForHost, terminate: platform.TerminateOwner}
}

func (b binder) lookupOwners(host string, port int, allIPv4 bool) ([]platform.PortOwner, error) {
	if b.owners != nil {
		return b.owners(port, allIPv4)
	}
	if b.ownersForHost != nil {
		return b.ownersForHost(port, host)
	}
	return platform.PortOwnersForHost(port, host)
}

// listenWithRetry binds host:port, retrying a port conflict a few times. A
// relaunch usually collides with its own previous process, which has already
// stopped accepting but has not yet closed its listener; a short retry wins that
// race without asking the user anything. When the retries are spent and the port
// still belongs to a verified stale instance of this program, that process is
// ended and the bind is tried once more. Any other failure, and a conflict that
// outlives both, is classified and returned.
//
// allIPv4 selects how far the conflict scan looks: the loopback scope sees
// 127.0.0.1 and 0.0.0.0 listeners, the external scope also sees listeners bound
// to a single interface, which block 0.0.0.0 just as surely.
func (b binder) listenWithRetry(host string, port int, allIPv4 bool) (net.Listener, error) {
	address := net.JoinHostPort(host, strconv.Itoa(port))
	var last error
	for attempt := range bindAttempts {
		if attempt > 0 {
			time.Sleep(bindBackoff)
		}
		listener, err := b.listen("tcp4", address)
		if err == nil {
			return listener, nil
		}
		last = classifyListenError(err)
		if last != ErrPortConflict {
			return nil, last
		}
	}
	if reclaimed, err := b.reclaimStaleOwnerForHost(host, port, allIPv4); err == nil && reclaimed {
		for range bindAttempts {
			time.Sleep(bindBackoff)
			listener, err := b.listen("tcp4", address)
			if err == nil {
				return listener, nil
			}
			last = classifyListenError(err)
			if last != ErrPortConflict {
				return nil, last
			}
		}
	}
	return nil, b.describeConflictForHost(host, port, allIPv4, last)
}

// describeConflict names the process holding the port when the platform can
// resolve it. It never changes the sentinel: the result still unwraps to
// ErrPortConflict.
func (b binder) describeConflict(port int, allIPv4 bool, err error) error {
	host := loopbackHost
	if allIPv4 {
		host = "0.0.0.0"
	}
	return b.describeConflictForHost(host, port, allIPv4, err)
}

func (b binder) describeConflictForHost(host string, port int, allIPv4 bool, err error) error {
	owners, lookupErr := b.lookupOwners(host, port, allIPv4)
	if lookupErr != nil || len(owners) == 0 {
		return err
	}
	owner := ""
	for _, candidate := range owners {
		if candidate.Executable == "" {
			continue
		}
		owner = candidate.Executable + " (PID " + strconv.Itoa(candidate.PID) + ")"
		break
	}
	if owner == "" {
		owner = "PID " + strconv.Itoa(owners[0].PID)
	}
	return &ConflictError{Port: port, Owner: owner}
}

// reclaimStaleOwner ends a previous Relayloom process that is still holding the
// port after shutdown. It acts only on a verified match: the same executable
// name as this program, the same account, and not this process. Anything else
// is reported as a conflict for the user to resolve.
//
// It returns true when an owner was ended, so the caller knows to retry the
// bind once.
func (b binder) reclaimStaleOwner(port int, allIPv4 bool) (bool, error) {
	host := loopbackHost
	if allIPv4 {
		host = "0.0.0.0"
	}
	return b.reclaimStaleOwnerForHost(host, port, allIPv4)
}

func (b binder) reclaimStaleOwnerForHost(host string, port int, allIPv4 bool) (bool, error) {
	owners, err := b.lookupOwners(host, port, allIPv4)
	if err != nil {
		return false, err
	}
	self := selfExecutable()
	if self == "" {
		// Without a known own name there is nothing to compare against, so no
		// process may be treated as a stale instance of this program.
		return false, nil
	}
	reclaimed := false
	for _, owner := range owners {
		if owner.Self || !owner.SameUser || owner.Executable == "" {
			continue
		}
		if !strings.EqualFold(owner.Executable, self) {
			continue
		}
		if err := b.terminate(owner.PID); err != nil {
			return reclaimed, err
		}
		reclaimed = true
	}
	return reclaimed, nil
}

// ReclaimStaleOwner ends a previous Relayloom process that still holds the
// loopback port. See ReclaimStaleOwnerForScope.
func ReclaimStaleOwner(port int) (bool, error) {
	return ReclaimStaleOwnerForScope(port, false)
}

// ReclaimStaleOwnerForScope ends a previous Relayloom process that still holds
// the port in the given scope. It returns true when an owner was ended, so the
// caller knows to retry the bind once.
func ReclaimStaleOwnerForScope(port int, allIPv4 bool) (bool, error) {
	return makeBinder(nil, nil, nil).reclaimStaleOwner(port, allIPv4)
}

// selfExecutable is the base name of the running program, used to decide
// whether a port owner is another instance of Relayloom rather than an
// unrelated program.
func selfExecutable() string {
	path, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Base(path)
}

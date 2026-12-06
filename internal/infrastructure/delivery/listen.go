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

// listenWithRetry binds the loopback address, retrying a port conflict a few
// times. A relaunch usually collides with its own previous process, which has
// already stopped accepting but has not yet closed its listener; a short retry
// wins that race without asking the user anything. When the retries are spent
// and the port still belongs to a verified stale instance of this program, that
// process is ended and the bind is tried once more. Any other failure, and a
// conflict that outlives both, is classified and returned.
func listenWithRetry(port int) (net.Listener, error) {
	address := Endpoint(port)
	var last error
	for attempt := range bindAttempts {
		if attempt > 0 {
			time.Sleep(bindBackoff)
		}
		listener, err := net.Listen("tcp4", address)
		if err == nil {
			return listener, nil
		}
		last = classifyListenError(err)
		if last != ErrPortConflict {
			return nil, last
		}
	}
	if reclaimed, err := ReclaimStaleOwner(port); err == nil && reclaimed {
		for range bindAttempts {
			time.Sleep(bindBackoff)
			listener, err := net.Listen("tcp4", address)
			if err == nil {
				return listener, nil
			}
			last = classifyListenError(err)
			if last != ErrPortConflict {
				return nil, last
			}
		}
	}
	return nil, describeConflict(port, last)
}

// describeConflict names the process holding the port when the platform can
// resolve it. It never changes the sentinel: the result still unwraps to
// ErrPortConflict.
func describeConflict(port int, err error) error {
	owners, lookupErr := platform.PortOwners(port)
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

// ReclaimStaleOwner ends a previous Relayloom process that is still holding the
// port after shutdown. It acts only on a verified match: the same executable
// name as this program, the same account, and not this process. Anything else
// is reported as a conflict for the user to resolve.
//
// It returns true when an owner was ended, so the caller knows to retry the
// bind once.
func ReclaimStaleOwner(port int) (bool, error) {
	owners, err := platform.PortOwners(port)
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
		if err := platform.TerminateOwner(owner.PID); err != nil {
			return reclaimed, err
		}
		reclaimed = true
	}
	return reclaimed, nil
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

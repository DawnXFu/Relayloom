//go:build !windows

package delivery

// conflictListenError is the shape a non-Windows bind reports when another
// process already holds the port. classifyListenError is a no-op there, so the
// sentinel is returned directly.
func conflictListenError() error { return ErrPortConflict }

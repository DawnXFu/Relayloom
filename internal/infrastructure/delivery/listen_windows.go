package delivery

import (
	"errors"
	"net"

	"golang.org/x/sys/windows"
)

// classifyListenError maps the Winsock bind failures that have a user-facing
// meaning onto the package sentinels.
func classifyListenError(err error) error {
	var opErr *net.OpError
	if !errors.As(err, &opErr) {
		return err
	}
	switch {
	case errors.Is(opErr.Err, windows.WSAEADDRINUSE):
		return ErrPortConflict
	case errors.Is(opErr.Err, windows.WSAEACCES):
		return ErrPortDenied
	}
	return err
}

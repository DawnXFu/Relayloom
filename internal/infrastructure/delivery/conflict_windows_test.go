//go:build windows

package delivery

import (
	"net"

	"golang.org/x/sys/windows"
)

// conflictListenError is the shape Winsock reports when another process already
// holds the port, so classifyListenError turns it into ErrPortConflict.
func conflictListenError() error {
	return &net.OpError{Op: "listen", Net: "tcp4", Err: windows.WSAEADDRINUSE}
}

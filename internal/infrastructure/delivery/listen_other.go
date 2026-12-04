//go:build !windows

package delivery

// classifyListenError is a no-op outside Windows, where the TCP bind failures
// carry no Windows-specific error codes.
func classifyListenError(err error) error { return err }

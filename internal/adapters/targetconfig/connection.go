package targetconfig

import (
	"relayloom/internal/domain/protocol"
	"relayloom/internal/domain/source"
)

// Protocol-level rules live in the domain layer so input parsing, targets and
// probes share one definition. These wrappers keep the adapter-local call sites
// stable.

func ValidConnection(c source.Connection) bool { return protocol.ValidConnection(c) }

func RealityKey(key string) string { return protocol.RealityKey(key) }

func TLSFingerprint(t source.TLS) string { return protocol.TLSFingerprint(t) }

func validHost(host string) bool { return protocol.ValidHost(host) }

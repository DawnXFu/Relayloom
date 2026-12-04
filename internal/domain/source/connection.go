package source

import (
	"bytes"
	"encoding/json"
)

// Canonical form of Connection.
//
// A connection can be produced by different parsers (subscription bytes, a
// manual node form, a restored workspace payload), so the same logical node may
// arrive with a nil slice where another parser produced an empty one. Equal and
// canonicalBytes therefore treat nil and an empty ALPN list as the same value
// and leave every other distinction (including an unspecified UDP flag versus
// an explicit false) intact.
//
// ConnectionFingerprint keeps hashing json.Marshal(Connection) directly: its
// digests are persisted in workspaces, and re-fingerprinting existing nodes
// would orphan their identities. canonicalBytes is the new, deterministic
// contract for in-process comparisons; a future fingerprint version may switch
// to it behind an explicit migration.

// Equal reports whether two connections describe the same logical node.
func (c Connection) Equal(other Connection) bool {
	left, right := c.canonicalBytes(), other.canonicalBytes()
	defer clear(left)
	defer clear(right)
	return bytes.Equal(left, right)
}

// canonicalBytes returns the deterministic encoding Equal compares. The caller
// owns the returned buffer, which may contain credentials, and must clear it.
func (c Connection) canonicalBytes() []byte {
	normalized := c.normalized()
	encoded, err := json.Marshal(normalized)
	if err != nil {
		// Connection only contains JSON-encodable fields, so a failure is a
		// programming error; an empty encoding then never compares equal.
		return nil
	}
	return encoded
}

// normalized returns a copy whose nil and empty ALPN lists are unified, and
// whose nested pointers are cloned so callers can clear the encoding without
// touching the original.
func (c Connection) normalized() Connection {
	normalized := c
	if normalized.TLS != nil && len(normalized.TLS.ALPN) == 0 {
		tls := *normalized.TLS
		tls.ALPN = nil
		if tls.Reality != nil {
			reality := *tls.Reality
			tls.Reality = &reality
		}
		normalized.TLS = &tls
	}
	if normalized.UDP != nil {
		udp := *normalized.UDP
		normalized.UDP = &udp
	}
	normalized.IdleSessionCheckInterval = cloneInt(normalized.IdleSessionCheckInterval)
	normalized.IdleSessionTimeout = cloneInt(normalized.IdleSessionTimeout)
	normalized.MinIdleSession = cloneInt(normalized.MinIdleSession)
	return normalized
}

func cloneInt(value *int) *int {
	if value == nil {
		return nil
	}
	clone := *value
	return &clone
}

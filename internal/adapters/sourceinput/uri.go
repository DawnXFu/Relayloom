package sourceinput

import (
	"relayloom/internal/domain/source"
	"relayloom/internal/domain/uriwire"
)

// The URI grammar is shared with the URI target compiler through uriwire, so
// this adapter only keeps the input-side helpers it uses elsewhere.

func parseURI(value string) source.Record { return uriwire.Parse(value) }

func canonicalHost(host string) string { return uriwire.CanonicalHost(host) }

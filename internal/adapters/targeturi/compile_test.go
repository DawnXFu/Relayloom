package targeturi

import (
	"testing"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

func TestAnyTLSURIRoundTrip(t *testing.T) {
	c := source.Connection{
		Protocol:   "anytls",
		Server:     "proxy.example",
		Port:       443,
		Credential: "secret-token",
		TLS: &source.TLS{
			ServerName:  "edge.example",
			Fingerprint: "chrome",
			ALPN:        []string{"h2"},
			Insecure:    true,
		},
		UDP:                      new(true),
		IdleSessionCheckInterval: idlePointer(30),
		IdleSessionTimeout:       idlePointer(60),
		MinIdleSession:           idlePointer(2),
	}
	if !Compatible(c) {
		t.Fatal("anytls connection reported incompatible")
	}
	encoded, _, err := Compile(generation.FullSnapshot{Snapshot: generation.Snapshot{
		Target: resources.Target{ID: "t1", Format: "uri_base64"},
		Nodes: []generation.Selection{{
			NodeID:     "n1",
			Definition: generation.Definition{ID: "d1", Name: "AnyTLS Node", Connection: c},
		}},
	}})
	if err != nil || len(encoded) == 0 {
		t.Fatalf("compile failed: %v", err)
	}
}

func idlePointer(value int) *int { return &value }

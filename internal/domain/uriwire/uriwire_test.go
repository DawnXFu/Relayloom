package uriwire

import (
	"strings"
	"testing"

	"relayloom/internal/domain/source"
)

func ssConnection() source.Connection {
	return source.Connection{
		Protocol: "ss", Server: "127.0.0.1", Port: 8443,
		Cipher: "aes-128-gcm", Credential: "p@ss:word + %",
	}
}

func TestEncodeParseRoundTripsFragmentNames(t *testing.T) {
	connection := ssConnection()
	for _, name := range []string{
		"香港 01",
		"space name",
		"plus+name",
		"100% + #tag",
		"combo : 中文 + 50%#tail",
	} {
		t.Run(name, func(t *testing.T) {
			encoded := Encode(connection, name)
			if encoded == "" {
				t.Fatal("connection was not encodable")
			}
			if strings.Contains(name, "+") && !strings.Contains(encoded, "%2B") {
				t.Fatalf("literal plus was not escaped: %q", encoded)
			}
			record := Parse(encoded)
			if record.State != source.Complete {
				t.Fatalf("round trip failed: %+v from %q", record, encoded)
			}
			if record.Name != name {
				t.Fatalf("name = %q, want %q", record.Name, name)
			}
			if record.Connection == nil || !record.Connection.Equal(connection) {
				t.Fatalf("connection changed: %+v", record.Connection)
			}
		})
	}
}

func TestParseKeepsImportedPlusAsSpace(t *testing.T) {
	// External subscriptions use query escaping in fragments, where '+' means
	// a space. Exporting must not change that decoding rule.
	encoded := Encode(ssConnection(), "space name")
	base, _, _ := strings.Cut(encoded, "#")
	record := Parse(base + "#a+b")
	if record.State != source.Complete || record.Name != "a b" {
		t.Fatalf("imported plus semantics changed: %+v", record)
	}
}

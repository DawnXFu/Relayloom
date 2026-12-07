package uri

import (
	"encoding/base64"
	"strings"
	"testing"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
	"relayloom/internal/domain/uriwire"
)

func uriConnection(server string) source.Connection {
	return source.Connection{Protocol: "ss", Server: server, Port: 443, Cipher: "aes-128-gcm", Credential: "fixture"}
}

func compileURINames(t *testing.T, selections []generation.Selection) ([]source.Record, string) {
	t.Helper()
	payload, issues, err := Compile(generation.FullSnapshot{Snapshot: generation.Snapshot{
		Target: resources.Target{ID: "t1", Format: "uri_base64"},
		Nodes:  selections,
	}})
	if err != nil || len(issues) != 0 {
		t.Fatalf("compile failed: %v %v", issues, err)
	}
	decoded, err := base64.StdEncoding.DecodeString(string(payload))
	if err != nil {
		t.Fatal(err)
	}
	var records []source.Record
	for line := range strings.Lines(string(decoded)) {
		line = strings.TrimSuffix(line, "\n")
		if line == "" {
			continue
		}
		records = append(records, uriwire.Parse(line))
	}
	return records, string(payload)
}

func TestURIUsesNativeDisplayNameWithoutInternalID(t *testing.T) {
	selections := []generation.Selection{
		{NodeID: "n1", Definition: generation.Definition{ID: "d1", Name: "香港 01", Connection: uriConnection("one.example")}},
		{NodeID: "n2", Definition: generation.Definition{ID: "d2", Name: "日本, 02 + edge", Connection: uriConnection("two.example")}},
	}
	records, payload := compileURINames(t, selections)
	if len(records) != 2 {
		t.Fatalf("records: %v", records)
	}
	if records[0].Name != "香港 01" || records[0].Connection == nil || !records[0].Connection.Equal(selections[0].Definition.Connection) {
		t.Fatalf("ordinary name or connection did not round-trip: %+v", records[0])
	}
	// Unicode, punctuation and a literal plus are exported exactly as entered.
	if records[1].Name != "日本, 02 + edge" || records[1].Connection == nil || !records[1].Connection.Equal(selections[1].Definition.Connection) {
		t.Fatalf("punctuation or connection did not round-trip: %+v", records[1])
	}
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || !strings.Contains(string(decoded), "%2B") {
		t.Fatalf("literal plus was not escaped in the URI fragment: %v %q", err, decoded)
	}
}

func TestURIDuplicateAndEmptyNamesGetShortStableSuffix(t *testing.T) {
	selections := []generation.Selection{
		{NodeID: "node-a", Definition: generation.Definition{ID: "d1", Name: "Same", Connection: uriConnection("one.example")}},
		{NodeID: "node-b", Definition: generation.Definition{ID: "d2", Name: "Same", Connection: uriConnection("two.example")}},
		{NodeID: "node-c", Definition: generation.Definition{ID: "d3", Connection: uriConnection("three.example")}},
	}
	records, _ := compileURINames(t, selections)
	want := []string{"Same (node-a)", "Same (node-b)", "node-node-c"}
	for i, record := range records {
		if record.Name != want[i] {
			t.Fatalf("record %d name = %q, want %q", i, record.Name, want[i])
		}
		if !record.Connection.Equal(selections[i].Definition.Connection) {
			t.Fatalf("record %d connection changed", i)
		}
	}
	// Reordering nodes must not change the assignment to each connection.
	reordered := []generation.Selection{selections[2], selections[0], selections[1]}
	again, _ := compileURINames(t, reordered)
	wantByServer := map[string]string{"three.example": want[2], "one.example": want[0], "two.example": want[1]}
	for _, record := range again {
		if record.Connection == nil || record.Name != wantByServer[record.Connection.Server] {
			t.Fatalf("name changed after reorder: %+v", record)
		}
	}
}

func TestURIKeepsHistoricalSuffixedNames(t *testing.T) {
	selections := []generation.Selection{
		{NodeID: "n1", Definition: generation.Definition{ID: "d1", Name: "Imported [04e2-old-id]", Connection: uriConnection("one.example")}},
	}
	records, _ := compileURINames(t, selections)
	if records[0].Name != "Imported [04e2-old-id]" {
		t.Fatalf("historical name was not preserved: %q", records[0].Name)
	}
}

func TestURIBoundsUTF8NameLength(t *testing.T) {
	name := strings.Repeat("香港", 400)
	selections := []generation.Selection{
		{NodeID: "n1", Definition: generation.Definition{ID: "d1", Name: name, Connection: uriConnection("one.example")}},
	}
	records, _ := compileURINames(t, selections)
	if len(records[0].Name) > 512 || records[0].Name == "" {
		t.Fatalf("name length = %d bytes", len(records[0].Name))
	}
}

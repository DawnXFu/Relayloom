package uri

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"

	"relayloom/internal/adapters/target/shared"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/source"
	"relayloom/internal/domain/uriwire"
)

func Compatible(connection source.Connection) bool {
	line := uriwire.Encode(connection, "node")
	if line == "" {
		return false
	}
	record := uriwire.Parse(line)
	return record.State == source.Complete && record.Connection != nil && record.Connection.Equal(connection)
}

// uriNameOptions keeps the native display name. "+" is replaced because the
// fragment decoder treats it as a space, so it cannot round-trip; the byte cap
// matches uriwire's accepted name length.
var uriNameOptions = shared.NameOptions{Forbidden: "+", MaxRunes: 512, MaxBytes: 512}

func Compile(full generation.FullSnapshot) ([]byte, []generation.Diagnostic, error) {
	snapshot := full.Snapshot
	if snapshot.Target.Format != "uri_base64" || len(snapshot.Nodes) == 0 {
		return nil, nil, errors.New("invalid URI target snapshot")
	}
	requests := make([]shared.NameRequest, 0, len(snapshot.Nodes))
	for _, node := range snapshot.Nodes {
		requests = append(requests, shared.NameRequest{
			Key: node.NodeID, Raw: node.Definition.Name, Fallback: generation.StableTag("node", node.NodeID),
		})
	}
	names := shared.AllocateNames(requests, uriNameOptions)
	var content strings.Builder
	for _, node := range snapshot.Nodes {
		content.WriteString(uriwire.Encode(node.Definition.Connection, names[node.NodeID]))
		content.WriteByte('\n')
	}
	if base64.StdEncoding.EncodedLen(content.Len()) > uriwire.MaxInputBytes {
		return nil, nil, errors.New("URI subscription exceeds size limit")
	}
	plain := []byte(content.String())
	defer clear(plain)
	encoded := base64.StdEncoding.AppendEncode(nil, plain)
	decoded, err := base64.StdEncoding.Strict().AppendDecode(nil, encoded)
	defer clear(decoded)
	if err != nil || !validSubscription(decoded, snapshot.Nodes, names) {
		clear(encoded)
		return nil, nil, errors.New("invalid compiled URI subscription")
	}
	return encoded, nil, nil
}

func validSubscription(decoded []byte, nodes []generation.Selection, names map[string]string) bool {
	for _, node := range nodes {
		line, remaining, found := bytes.Cut(decoded, []byte{'\n'})
		if !found {
			return false
		}
		record := uriwire.Parse(string(line))
		if record.State != source.Complete || record.Connection == nil ||
			!record.Connection.Equal(node.Definition.Connection) || record.Name != names[node.NodeID] {
			return false
		}
		decoded = remaining
	}
	return len(decoded) == 0
}

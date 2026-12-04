package targeturi

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"unicode/utf8"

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

func Compile(full generation.FullSnapshot) ([]byte, []generation.Diagnostic, error) {
	snapshot := full.Snapshot
	if snapshot.Target.Format != "uri_base64" || len(snapshot.Nodes) == 0 {
		return nil, nil, errors.New("invalid URI target snapshot")
	}
	var content strings.Builder
	for _, node := range snapshot.Nodes {
		connection := node.Definition.Connection
		suffix := " [" + node.NodeID + "]"
		name := node.Definition.Name
		if limit := 512 - len(suffix); len(name) > limit && limit >= 0 {
			for limit > 0 && !utf8.RuneStart(name[limit]) {
				limit--
			}
			name = name[:limit]
		}
		content.WriteString(uriwire.Encode(connection, name+suffix))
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
	if err != nil || !validSubscription(decoded, snapshot.Nodes) {
		clear(encoded)
		return nil, nil, errors.New("invalid compiled URI subscription")
	}
	return encoded, nil, nil
}

func validSubscription(decoded []byte, nodes []generation.Selection) bool {
	for _, node := range nodes {
		line, remaining, found := bytes.Cut(decoded, []byte{'\n'})
		if !found {
			return false
		}
		record := uriwire.Parse(string(line))
		if record.State != source.Complete || record.Connection == nil ||
			!record.Connection.Equal(node.Definition.Connection) {
			return false
		}
		decoded = remaining
	}
	return len(decoded) == 0
}

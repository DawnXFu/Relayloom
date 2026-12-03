package sourceinput

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
	"relayloom/internal/domain/source"
)

func ParseNodeLinks(raw []byte) ([]MihomoNode, *MihomoIssue) {
	if len(raw) > MaxInputBytes {
		return nil, mihomoIssue("INPUT_LIMIT", "nodes")
	}
	body := bytes.TrimSpace(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}))
	if !utf8.Valid(body) {
		return nil, mihomoIssue("INVALID_ENCODING", "nodes")
	}
	if decoded, ok := DecodeURIListBase64(string(body)); ok {
		body = decoded
	}
	if !isURIText(body) {
		return nil, mihomoIssue("INVALID_NODE_LINK_LIST", "nodes")
	}
	var nodes []MihomoNode
	for i, line := range strings.Split(string(body), "\n") {
		link := strings.TrimSpace(line)
		if link == "" || strings.HasPrefix(link, "#") || strings.HasPrefix(link, ";") {
			continue
		}
		path := indexedPath("nodes", i)
		if len(nodes) == maxRecords {
			return nil, mihomoIssue("RECORD_LIMIT", path)
		}
		record := parseURI(link)
		if record.State != source.Complete {
			return nil, mihomoIssue(record.Code, path)
		}
		record.Raw, record.Index = []byte(strings.TrimRight(line, "\r")), i+1
		nodes = append(nodes, MihomoNode{ID: indexedPath("node", len(nodes)), Record: record})
	}
	return nodes, nil
}

func ParseMihomoProvider(raw []byte) ([]MihomoNode, *MihomoIssue) {
	if len(raw) > MaxInputBytes {
		return nil, mihomoIssue("INPUT_LIMIT", "$")
	}
	body := bytes.TrimSpace(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}))
	if isURIText(body) {
		return ParseNodeLinks(raw)
	}
	if _, ok := DecodeURIListBase64(string(body)); ok {
		return ParseNodeLinks(raw)
	}
	root, issue := parseMihomoDocument(raw)
	if issue != nil {
		return nil, issue
	}
	fields, issue := mihomoFields(root, "$")
	if issue != nil {
		return nil, issue
	}
	return parseMihomoProxies(fields["proxies"], "proxies")
}

func parseMihomoDocument(raw []byte) (*yaml.Node, *MihomoIssue) {
	if len(raw) > MaxInputBytes {
		return nil, mihomoIssue("INPUT_LIMIT", "$")
	}
	if !utf8.Valid(raw) {
		return nil, mihomoIssue("INVALID_ENCODING", "$")
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	var document, extra yaml.Node
	if decoder.Decode(&document) != nil || len(document.Content) != 1 || decoder.Decode(&extra) != io.EOF {
		return nil, mihomoIssue("INVALID_MIHOMO_DOCUMENT", "$")
	}
	root := document.Content[0]
	if issue := validateMihomoYAML(root, "$", 0); issue != nil {
		return nil, issue
	}
	if root.Kind != yaml.MappingNode || root.Tag != "!!map" {
		return nil, mihomoIssue("INVALID_MIHOMO_DOCUMENT", "$")
	}
	return root, nil
}

func validateMihomoYAML(node *yaml.Node, path string, depth int) *MihomoIssue {
	if depth > 24 || node.Anchor != "" || node.Kind == yaml.AliasNode {
		return mihomoIssue("UNSUPPORTED_MIHOMO_YAML", path)
	}
	switch node.Kind {
	case yaml.MappingNode:
		if node.Tag != "!!map" {
			return mihomoIssue("UNSUPPORTED_MIHOMO_YAML", path)
		}
		keys := make(map[string]bool, len(node.Content)/2)
		for index := 0; index < len(node.Content); index += 2 {
			key := node.Content[index]
			field := indexedPath(path, index/2)
			if key.Anchor != "" || key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
				return mihomoIssue("UNSUPPORTED_MIHOMO_YAML", field)
			}
			if keys[key.Value] {
				return mihomoIssue("DUPLICATE_MIHOMO_KEY", field)
			}
			keys[key.Value] = true
			if issue := validateMihomoYAML(node.Content[index+1], field, depth+1); issue != nil {
				return issue
			}
		}
	case yaml.SequenceNode:
		if node.Tag != "!!seq" {
			return mihomoIssue("UNSUPPORTED_MIHOMO_YAML", path)
		}
		for index, child := range node.Content {
			if issue := validateMihomoYAML(child, indexedPath(path, index), depth+1); issue != nil {
				return issue
			}
		}
	case yaml.ScalarNode:
		switch node.Tag {
		case "!!str", "!!bool", "!!int", "!!float", "!!null":
		default:
			return mihomoIssue("UNSUPPORTED_MIHOMO_YAML", path)
		}
	default:
		return mihomoIssue("UNSUPPORTED_MIHOMO_YAML", path)
	}
	return nil
}

func parseMihomoProxies(items *yaml.Node, path string) ([]MihomoNode, *MihomoIssue) {
	if items == nil || items.Kind != yaml.SequenceNode {
		return nil, mihomoIssue("INVALID_NODE_LIST", path)
	}
	if len(items.Content) > maxRecords {
		return nil, mihomoIssue("RECORD_LIMIT", path)
	}
	nodes := make([]MihomoNode, 0, len(items.Content))
	for index, row := range items.Content {
		itemPath := indexedPath(path, index)
		if row.Kind != yaml.MappingNode {
			return nil, mihomoIssue("INVALID_RECORD_FIELDS", itemPath)
		}
		value, err := yamlJSON(row, 0)
		if err != nil {
			return nil, mihomoIssue("INVALID_RECORD_FIELDS", itemPath)
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, mihomoIssue("INVALID_RECORD_FIELDS", itemPath)
		}
		record := parseClash(objectFrom(encoded))
		if record.State != source.Complete {
			return nil, mihomoIssue(record.Code, itemPath)
		}
		if record.Name == "" || strings.TrimSpace(record.Name) != record.Name {
			return nil, mihomoIssue("INVALID_MIHOMO_NAME", itemPath+".name")
		}
		record.Raw, _ = yaml.Marshal(row)
		record.Index = index + 1
		nodes = append(nodes, MihomoNode{ID: indexedPath("node", index), UpstreamKey: record.Name, Record: record})
	}
	return nodes, nil
}

func indexedPath(base string, i int) string { return fmt.Sprintf("%s[%d]", base, i) }

func mihomoIssue(code, path string) *MihomoIssue { return &MihomoIssue{Code: code, Path: path} }

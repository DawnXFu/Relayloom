package sourceinput

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"relayloom/internal/domain/source"
)

type object struct {
	fields map[string]json.RawMessage
	bad    bool
}

func objectFrom(raw []byte) object {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	begin, err := decoder.Token()
	if err != nil || begin != json.Delim('{') {
		return object{bad: true}
	}
	result := object{fields: make(map[string]json.RawMessage)}
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return object{bad: true}
		}
		var value json.RawMessage
		if _, duplicate := result.fields[key]; duplicate || decoder.Decode(&value) != nil {
			return object{bad: true}
		}
		result.fields[key] = value
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') {
		return object{bad: true}
	}
	if _, err := decoder.Token(); err != io.EOF {
		return object{bad: true}
	}
	return result
}

func (o *object) take(key string, value any) bool {
	field, found := o.fields[key]
	if found {
		delete(o.fields, key)
		// A YAML null means "not set". Treating it as a type error made every
		// node with an empty optional field fail the whole record.
		if bytes.Equal(field, []byte("null")) {
			return false
		}
		o.bad = o.bad || json.Unmarshal(field, value) != nil
	}
	return found
}

func (o *object) text(key string) string {
	var value string
	o.take(key, &value)
	return value
}

func (o *object) child(key string) (object, bool) {
	raw, found := o.fields[key]
	delete(o.fields, key)
	if !found || bytes.Equal(raw, []byte("null")) {
		return object{}, false
	}
	return objectFrom(raw), true
}

// duration reads an optional whole-second value that may be written either as
// an integer or as a Go/Clash duration string ("30s", "1m").
func (o *object) duration(key string) (value int, present, ok bool) {
	field, found := o.fields[key]
	if !found {
		return 0, false, true
	}
	delete(o.fields, key)
	if bytes.Equal(field, []byte("null")) {
		return 0, false, true
	}
	var number int64
	if json.Unmarshal(field, &number) == nil {
		return int(number), true, number >= 0 && int64(int(number)) == number
	}
	var text string
	if json.Unmarshal(field, &text) != nil {
		return 0, true, false
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, true, true
	}
	if span, err := time.ParseDuration(text); err == nil {
		return int(span / time.Second), true, span >= 0
	}
	if seconds, err := strconv.Atoi(text); err == nil {
		return seconds, true, seconds >= 0
	}
	return 0, true, false
}

// alpn accepts both the YAML sequence form and the comma separated string some
// providers emit.
func (o *object) alpn(key string, query url.Values) (present, ok bool) {
	field, found := o.fields[key]
	if !found {
		return false, true
	}
	delete(o.fields, key)
	if bytes.Equal(field, []byte("null")) {
		return false, true
	}
	var list []string
	if json.Unmarshal(field, &list) == nil {
		return true, setALPN(list, query)
	}
	var text string
	if json.Unmarshal(field, &text) != nil {
		return true, false
	}
	list = list[:0]
	for _, item := range strings.Split(text, ",") {
		if item = strings.TrimSpace(item); item != "" {
			list = append(list, item)
		}
	}
	return true, setALPN(list, query)
}

func (o object) finish() string {
	if o.bad {
		return "INVALID_RECORD_FIELDS"
	}
	if len(o.fields) != 0 {
		return "UNSUPPORTED_RECORD_FIELDS"
	}
	return ""
}

func rejected(issue string) source.Record {
	if issue == "INVALID_RECORD_FIELDS" {
		return invalid(issue)
	}
	return unsupported(issue)
}

func parseJSON(data []byte) (string, []source.Record, string) {
	root := objectFrom(data)
	var rows []json.RawMessage
	if !root.take("outbounds", &rows) || root.bad {
		return "json", nil, "INVALID_JSON_SUBSCRIPTION"
	}
	if len(rows) > maxRecords {
		return "json", nil, "RECORD_LIMIT"
	}
	format := "json"
	var records []source.Record
	for _, raw := range rows {
		row := objectFrom(raw)
		var record source.Record
		switch {
		case row.bad:
			record = invalid("INVALID_RECORD_FIELDS")
		case row.fields["type"] != nil && row.fields["protocol"] == nil:
			format = updateJSONFormat(format, "singbox_json")
			record = parseSingBox(row)
		case row.fields["protocol"] != nil && row.fields["type"] == nil:
			format = updateJSONFormat(format, "xray_json")
			record = parseXray(row)
		default:
			record = invalid("UNRECOGNIZED_JSON_RECORD")
		}
		record.Raw = raw
		records = append(records, record)
	}
	if len(root.fields) > 0 {
		records = append(records, nonNode(len(root.fields)))
	}
	return format, records, ""
}

func updateJSONFormat(current, rowFormat string) string {
	if current == "json" || current == rowFormat {
		return rowFormat
	}
	return "mixed_json"
}

func parseYAML(data []byte) (string, []source.Record, string) {
	const format = "clash_yaml"
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var document, extra yaml.Node
	if decoder.Decode(&document) != nil || len(document.Content) != 1 || decoder.Decode(&extra) != io.EOF {
		return format, nil, "INVALID_YAML_SUBSCRIPTION"
	}
	root := document.Content[0]
	if root.Kind != yaml.MappingNode || root.Anchor != "" || root.Tag != "!!map" {
		return format, nil, "INVALID_YAML_SUBSCRIPTION"
	}
	var proxies *yaml.Node
	topLevel := make(map[string]bool)
	for i := 0; i < len(root.Content); i += 2 {
		key := root.Content[i]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || key.Anchor != "" || topLevel[key.Value] {
			return format, nil, "INVALID_YAML_SUBSCRIPTION"
		}
		topLevel[key.Value] = true
		if key.Value == "proxies" {
			proxies = root.Content[i+1]
		}
	}
	if proxies == nil || proxies.Kind != yaml.SequenceNode || proxies.Tag != "!!seq" || proxies.Anchor != "" {
		return format, nil, "INVALID_YAML_SUBSCRIPTION"
	}
	if len(proxies.Content) > maxRecords {
		return format, nil, "RECORD_LIMIT"
	}
	var records []source.Record
	for _, node := range proxies.Content {
		record := invalid("INVALID_RECORD_FIELDS")
		if value, err := yamlJSON(node, 0); err == nil {
			if encoded, err := json.Marshal(value); err == nil {
				record = parseClash(objectFrom(encoded))
			}
		}
		record.Raw, _ = yaml.Marshal(node)
		records = append(records, record)
	}
	if len(topLevel) > 1 {
		records = append(records, nonNode(len(topLevel)-1))
	}
	return format, records, ""
}

func yamlJSON(node *yaml.Node, depth int) (any, error) {
	invalid := errors.New("unsupported YAML node")
	if depth > 24 || node.Anchor != "" || node.Kind == yaml.AliasNode {
		return nil, invalid
	}
	switch node.Kind {
	case yaml.MappingNode:
		if node.Tag != "!!map" {
			return nil, invalid
		}
		result := make(map[string]any)
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if _, exists := result[key.Value]; key.Kind != yaml.ScalarNode || key.Tag != "!!str" || key.Anchor != "" || exists {
				return nil, invalid
			}
			value, err := yamlJSON(node.Content[i+1], depth+1)
			if err != nil {
				return nil, err
			}
			result[key.Value] = value
		}
		return result, nil
	case yaml.SequenceNode:
		if node.Tag != "!!seq" {
			return nil, invalid
		}
		result := make([]any, 0, len(node.Content))
		for _, child := range node.Content {
			value, err := yamlJSON(child, depth+1)
			if err != nil {
				return nil, err
			}
			result = append(result, value)
		}
		return result, nil
	case yaml.ScalarNode:
		switch node.Tag {
		case "!!str":
			return node.Value, nil
		case "!!bool":
			return strconv.ParseBool(node.Value)
		case "!!int":
			var value int64
			err := node.Decode(&value)
			return value, err
		case "!!float":
			var value float64
			err := node.Decode(&value)
			return value, err
		case "!!null":
			// Empty optional keys are common in hand-written and exported
			// Clash configs; they stay "unset" rather than failing the node.
			return nil, nil
		}
	}
	return nil, invalid
}

func parseClash(row object) source.Record {
	kind, name, server := row.text("type"), row.text("name"), row.text("server")
	var port uint16
	row.take("port", &port)
	var udp bool
	specifiedUDP := row.take("udp", &udp)
	link := url.URL{Scheme: kind, Host: endpoint(server, port), Fragment: name}
	query := make(url.Values)
	switch kind {
	case "ss":
		link.User = url.UserPassword(row.text("cipher"), row.text("password"))
	case "vless":
		link.User = url.User(row.text("uuid"))
		var tls, insecure bool
		row.take("tls", &tls)
		row.take("skip-cert-verify", &insecure)
		if tls {
			query.Set("security", "tls")
		}
		if insecure {
			query.Set("allowInsecure", "1")
		}
		copyText(&row, query, "servername", "sni")
		copyText(&row, query, "client-fingerprint", "fp")
		copyText(&row, query, "network", "type")
		copyText(&row, query, "flow", "flow")
		if reality, present := row.child("reality-opts"); present {
			if !tls {
				return unsupported("INCOMPATIBLE_TLS_OPTIONS")
			}
			query.Set("security", "reality")
			copyText(&reality, query, "public-key", "pbk")
			copyText(&reality, query, "short-id", "sid")
			if issue := reality.finish(); issue != "" {
				return rejected(issue)
			}
		}
		if issue := clashTransport(&row, query); issue != "" {
			return rejected(issue)
		}
	case "trojan", "hysteria2":
		link.User = url.User(row.text("password"))
		var insecure bool
		row.take("skip-cert-verify", &insecure)
		copyText(&row, query, "sni", "sni")
		if kind == "trojan" {
			copyText(&row, query, "network", "type")
			if insecure {
				query.Set("allowInsecure", "1")
			}
		} else {
			copyText(&row, query, "obfs", "obfs")
			copyText(&row, query, "obfs-password", "obfs-password")
			if insecure {
				query.Set("insecure", "1")
			}
		}
	case "anytls":
		link.User = url.User(row.text("password"))
		var insecure, tlsEnabled bool
		row.take("skip-cert-verify", &insecure)
		if row.take("tls", &tlsEnabled) && !tlsEnabled {
			return unsupported("UNSUPPORTED_TLS_OPTIONS")
		}
		copyText(&row, query, "sni", "sni")
		if !query.Has("sni") {
			copyText(&row, query, "servername", "sni")
		}
		copyText(&row, query, "client-fingerprint", "fp")
		if !query.Has("fp") {
			copyText(&row, query, "fingerprint", "fp")
		}
		if present, ok := row.alpn("alpn", query); present && !ok {
			return invalid("INVALID_RECORD_FIELDS")
		}
		if insecure {
			query.Set("insecure", "1")
		}
		for _, field := range []string{"idle-session-check-interval", "idle-session-timeout", "min-idle-session"} {
			value, present, ok := row.duration(field)
			if !ok {
				return invalid("INVALID_RECORD_FIELDS")
			}
			if present {
				query.Set(field, strconv.Itoa(value))
			}
		}
		if issue := ignoreDisabledClashDefaults(&row); issue != "" {
			return rejected(issue)
		}
	default:
		if row.bad || kind == "" {
			return invalid("INVALID_RECORD_FIELDS")
		}
		return unsupported("UNSUPPORTED_PROTOCOL")
	}
	if issue := row.finish(); issue != "" {
		return rejected(issue)
	}
	link.RawQuery = query.Encode()
	record := parseURI(link.String())
	if record.Connection != nil && specifiedUDP {
		record.Connection.UDP = &udp
	}
	return record
}

func clashTransport(row *object, query url.Values) string {
	if ws, present := row.child("ws-opts"); present {
		if query.Get("type") != "ws" {
			return "INCOMPATIBLE_TRANSPORT_OPTIONS"
		}
		copyText(&ws, query, "path", "path")
		if headers, present := ws.child("headers"); present {
			copyText(&headers, query, "Host", "host")
			if issue := headers.finish(); issue != "" {
				return issue
			}
		}
		if issue := ws.finish(); issue != "" {
			return issue
		}
	}
	if grpc, present := row.child("grpc-opts"); present {
		if query.Get("type") != "grpc" {
			return "INCOMPATIBLE_TRANSPORT_OPTIONS"
		}
		copyText(&grpc, query, "grpc-service-name", "serviceName")
		return grpc.finish()
	}
	return ""
}

// ignoreDisabledClashDefaults accepts the explicitly-disabled tuning flags
// Clash writes by default, but still rejects enabled features Relayloom cannot
// carry into every target.
func ignoreDisabledClashDefaults(row *object) string {
	var enabled bool
	if row.take("tfo", &enabled) && enabled {
		return "UNSUPPORTED_RECORD_FIELDS"
	}
	if row.take("mptcp", &enabled) && enabled {
		return "UNSUPPORTED_RECORD_FIELDS"
	}
	if smux, present := row.child("smux"); present {
		smux.take("enabled", &enabled)
		if issue := smux.finish(); issue != "" {
			return issue
		}
		if enabled {
			return "UNSUPPORTED_RECORD_FIELDS"
		}
	}
	return ""
}

func copyText(row *object, query url.Values, field, key string) {
	var value string
	if row.take(field, &value) {
		query.Set(key, value)
	}
}

func endpoint(host string, port uint16) string {
	if canonicalHost(host) == "" || port == 0 {
		return ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return host + ":" + strconv.FormatUint(uint64(port), 10)
}

package sourceinput

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"relayloom/internal/domain/source"
)

func parseSingBox(row object) source.Record {
	kind, name := row.text("type"), row.text("tag")
	if row.bad || kind == "" {
		return invalid("INVALID_RECORD_FIELDS")
	}
	switch kind {
	case "direct", "block", "dns", "selector", "urltest":
		return failed(source.NonNode, "NON_NODE_OUTBOUND")
	}
	server := row.text("server")
	var port uint16
	row.take("server_port", &port)
	link := url.URL{Scheme: kind, Host: endpoint(server, port), Fragment: name}
	query := make(url.Values)
	switch kind {
	case "shadowsocks":
		link.Scheme = "ss"
		link.User = url.UserPassword(row.text("method"), row.text("password"))
	case "vless":
		link.User = url.User(row.text("uuid"))
		copyText(&row, query, "flow", "flow")
		if issue := singBoxTransport(&row, query); issue != "" {
			return rejected(issue)
		}
	case "trojan", "hysteria2", "anytls":
		link.User = url.User(row.text("password"))
		if kind == "hysteria2" {
			if obfs, present := row.child("obfs"); present {
				copyText(&obfs, query, "type", "obfs")
				copyText(&obfs, query, "password", "obfs-password")
				if issue := obfs.finish(); issue != "" {
					return rejected(issue)
				}
			}
		}
		if kind == "anytls" {
			for _, field := range []string{"idle_session_check_interval", "idle_session_timeout", "min_idle_session"} {
				value, present, ok := row.duration(field)
				if !ok {
					return invalid("INVALID_RECORD_FIELDS")
				}
				if present {
					query.Set(strings.ReplaceAll(field, "_", "-"), strconv.Itoa(value))
				}
			}
		}
	default:
		return unsupported("UNSUPPORTED_PROTOCOL")
	}
	if kind != "shadowsocks" {
		if issue := singBoxTLS(&row, query, kind); issue != "" {
			return rejected(issue)
		}
	}
	if issue := row.finish(); issue != "" {
		return rejected(issue)
	}
	link.RawQuery = query.Encode()
	return parseURI(link.String())
}

func singBoxTLS(row *object, query url.Values, kind string) string {
	tls, present := row.child("tls")
	var enabled, insecure bool
	tls.take("enabled", &enabled)
	if tls.bad {
		return "INVALID_RECORD_FIELDS"
	}
	if !present || !enabled {
		return "UNSUPPORTED_TLS_OPTIONS"
	}
	copyText(&tls, query, "server_name", "sni")
	tls.take("insecure", &insecure)
	var alpn []string
	if tls.take("alpn", &alpn) {
		if kind == "hysteria2" {
			return "UNSUPPORTED_TLS_OPTIONS"
		}
		if setALPN(alpn, query) == false {
			return "INVALID_RECORD_FIELDS"
		}
	}
	if kind == "vless" {
		query.Set("security", "tls")
		if reality, present := tls.child("reality"); present {
			var active bool
			reality.take("enabled", &active)
			copyText(&reality, query, "public_key", "pbk")
			copyText(&reality, query, "short_id", "sid")
			if issue := reality.finish(); issue != "" {
				return issue
			}
			if !active {
				return "UNSUPPORTED_TLS_OPTIONS"
			}
			query.Set("security", "reality")
		}
	}
	if kind == "vless" || kind == "anytls" {
		if utls, present := tls.child("utls"); present {
			var active bool
			utls.take("enabled", &active)
			if active {
				copyText(&utls, query, "fingerprint", "fp")
			} else {
				// Disabled uTLS is the sing-box default; its fingerprint is
				// irrelevant and must not make the node look unsupported.
				utls.text("fingerprint")
			}
			if issue := utls.finish(); issue != "" {
				return issue
			}
			if active && query.Get("fp") == "" {
				return "UNSUPPORTED_TLS_OPTIONS"
			}
		}
	}
	if insecure {
		key := "allowInsecure"
		if kind == "hysteria2" || kind == "anytls" {
			key = "insecure"
		}
		query.Set(key, "1")
	}
	return tls.finish()
}

func singBoxTransport(row *object, query url.Values) string {
	transport, present := row.child("transport")
	if !present {
		return ""
	}
	kind := transport.text("type")
	query.Set("type", kind)
	switch kind {
	case "ws":
		copyText(&transport, query, "path", "path")
		if headers, present := transport.child("headers"); present {
			copyText(&headers, query, "Host", "host")
			if issue := headers.finish(); issue != "" {
				return issue
			}
		}
	case "grpc":
		copyText(&transport, query, "service_name", "serviceName")
	default:
		return "UNSUPPORTED_VLESS_TRANSPORT"
	}
	return transport.finish()
}

func parseXray(row object) source.Record {
	kind, name := row.text("protocol"), row.text("tag")
	if row.bad || kind == "" {
		return invalid("INVALID_RECORD_FIELDS")
	}
	switch kind {
	case "freedom", "blackhole", "dns", "loopback":
		return failed(source.NonNode, "NON_NODE_OUTBOUND")
	case "vless", "shadowsocks":
	default:
		return unsupported("UNSUPPORTED_PROTOCOL")
	}
	settings, ok := row.child("settings")
	if !ok || settings.bad {
		return invalid("INVALID_RECORD_FIELDS")
	}
	var nodes []json.RawMessage
	serverKey := "vnext"
	if kind == "shadowsocks" {
		serverKey = "servers"
	}
	settings.take(serverKey, &nodes)
	if issue := settings.finish(); issue != "" {
		return rejected(issue)
	}
	if len(nodes) != 1 {
		return unsupported("UNSUPPORTED_XRAY_SERVER_COUNT")
	}
	node := objectFrom(nodes[0])
	server := node.text("address")
	var port uint16
	node.take("port", &port)
	link := url.URL{Scheme: kind, Host: endpoint(server, port), Fragment: name}
	query := make(url.Values)
	if kind == "shadowsocks" {
		link.Scheme = "ss"
		link.User = url.UserPassword(node.text("method"), node.text("password"))
	} else {
		var users []json.RawMessage
		node.take("users", &users)
		if len(users) != 1 {
			return unsupported("UNSUPPORTED_XRAY_USER_COUNT")
		}
		user := objectFrom(users[0])
		link.User = url.User(user.text("id"))
		copyText(&user, query, "encryption", "encryption")
		copyText(&user, query, "flow", "flow")
		if issue := user.finish(); issue != "" {
			return rejected(issue)
		}
		stream, present := row.child("streamSettings")
		if !present || stream.bad {
			return invalid("INVALID_RECORD_FIELDS")
		}
		if issue := xrayStream(&stream, query); issue != "" {
			return rejected(issue)
		}
	}
	if issue := node.finish(); issue != "" {
		return rejected(issue)
	}
	if issue := row.finish(); issue != "" {
		return rejected(issue)
	}
	link.RawQuery = query.Encode()
	return parseURI(link.String())
}

func xrayStream(stream *object, query url.Values) string {
	copyText(stream, query, "network", "type")
	copyText(stream, query, "security", "security")
	switch query.Get("security") {
	case "tls":
		if tls, present := stream.child("tlsSettings"); present {
			copyText(&tls, query, "serverName", "sni")
			copyText(&tls, query, "fingerprint", "fp")
			var insecure bool
			if tls.take("allowInsecure", &insecure) && insecure {
				query.Set("allowInsecure", "1")
			}
			var alpn []string
			if tls.take("alpn", &alpn) && !setALPN(alpn, query) {
				return "INVALID_RECORD_FIELDS"
			}
			if issue := tls.finish(); issue != "" {
				return issue
			}
		}
	case "reality":
		reality, present := stream.child("realitySettings")
		if !present {
			return "INVALID_RECORD_FIELDS"
		}
		copyText(&reality, query, "serverName", "sni")
		copyText(&reality, query, "publicKey", "pbk")
		copyText(&reality, query, "shortId", "sid")
		copyText(&reality, query, "spiderX", "spx")
		copyText(&reality, query, "fingerprint", "fp")
		if issue := reality.finish(); issue != "" {
			return issue
		}
	}
	switch query.Get("type") {
	case "ws":
		ws, present := stream.child("wsSettings")
		if !present {
			return "INVALID_RECORD_FIELDS"
		}
		copyText(&ws, query, "path", "path")
		copyText(&ws, query, "host", "host")
		if issue := ws.finish(); issue != "" {
			return issue
		}
	case "grpc":
		grpc, present := stream.child("grpcSettings")
		if !present {
			return "INVALID_RECORD_FIELDS"
		}
		copyText(&grpc, query, "serviceName", "serviceName")
		if issue := grpc.finish(); issue != "" {
			return issue
		}
	}
	return stream.finish()
}

func setALPN(alpn []string, query url.Values) bool {
	for _, protocol := range alpn {
		if strings.Contains(protocol, ",") {
			return false
		}
	}
	query.Set("alpn", strings.Join(alpn, ","))
	return true
}

// Package uriwire implements the node URI codec shared by the subscription
// input parser and the URI target compiler. It depends only on the source
// domain so adapters never need to import one another for URI handling.
package uriwire

import (
	"encoding/base64"
	"encoding/hex"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"relayloom/internal/domain/protocol"
	"relayloom/internal/domain/source"
)

// MaxInputBytes caps a subscription body in both directions.
const MaxInputBytes = 8 << 20

// Parse decodes one protocol URI line into a source record.
func Parse(value string) source.Record {
	// Split the display name before parsing so a literal '%' in it (for
	// example "ChatGPT 50%") cannot fail the whole URI as an escape error.
	base, rawName, hasName := strings.Cut(value, "#")
	name := rawName
	if hasName {
		if decoded, err := url.QueryUnescape(rawName); err == nil {
			name = decoded
		}
	}
	value = base
	scheme, authority, found := strings.Cut(value, "://")
	if !found {
		return invalid("INVALID_URI")
	}
	scheme = strings.ToLower(scheme)
	switch scheme {
	case "ss", "vless", "hy2", "hysteria2", "trojan", "anytls":
	default:
		return unsupported("UNSUPPORTED_PROTOCOL")
	}
	if scheme == "ss" && !strings.Contains(authority, "@") {
		decoded, ok := DecodeBase64(authority, false)
		separator := strings.LastIndexByte(string(decoded), '@')
		if !ok || separator < 0 {
			return invalid("INVALID_SHADOWSOCKS_CREDENTIAL")
		}
		userinfo, address := string(decoded[:separator]), string(decoded[separator+1:])
		method, secret, hasSecret := strings.Cut(userinfo, ":")
		if !hasSecret {
			return invalid("INVALID_SHADOWSOCKS_CREDENTIAL")
		}
		value = "ss://" + url.UserPassword(method, secret).String() + "@" + address
	}
	u, err := url.Parse(value)
	if err != nil || u.User == nil || u.Opaque != "" || (u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return invalid("INVALID_URI")
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return invalid("INVALID_URI_QUERY")
	}
	for key, values := range query {
		// Repeated alpn parameters are merged below; every other repeated key
		// stays ambiguous.
		if len(values) != 1 && !(scheme == "anytls" && key == "alpn") {
			return invalid("AMBIGUOUS_URI_QUERY")
		}
	}
	address := CanonicalHost(u.Hostname())
	port := u.Port()
	if port == "" && (scheme == "hy2" || scheme == "hysteria2" || scheme == "anytls") && !strings.HasSuffix(u.Host, ":") {
		port = "443"
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if address == "" || err != nil || number == 0 {
		return invalid("INVALID_ENDPOINT")
	}
	connection := source.Connection{Protocol: scheme, Server: address, Port: uint16(number), Credential: u.User.Username()}
	password, hasPassword := u.User.Password()
	switch scheme {
	case "ss":
		if len(query) != 0 {
			return unsupported("UNSUPPORTED_SHADOWSOCKS_OPTIONS")
		}
		if hasPassword {
			connection.Cipher, connection.Credential = connection.Credential, password
		} else {
			decoded, ok := DecodeBase64(connection.Credential, false)
			method, secret, complete := strings.Cut(string(decoded), ":")
			if !ok || !complete {
				return invalid("INVALID_SHADOWSOCKS_CREDENTIAL")
			}
			connection.Cipher, connection.Credential = method, secret
		}
		if !supportedCipher(connection.Cipher) {
			return unsupported("UNSUPPORTED_SHADOWSOCKS_CIPHER")
		}
	case "vless":
		id, ok := protocol.ParseUUID(connection.Credential)
		if hasPassword || !ok {
			return invalid("INVALID_VLESS_UUID")
		}
		connection.Credential = id
		if issue := parseVLESS(query, &connection); issue != "" {
			return unsupported(issue)
		}
	case "hy2", "hysteria2":
		connection.Protocol = "hysteria2"
		if !onlyQuery(query, "obfs", "obfs-password", "sni", "insecure") {
			return unsupported("UNSUPPORTED_HYSTERIA2_OPTIONS")
		}
		if hasPassword {
			connection.Credential += ":" + password
		}
		tls, ok := parseTLS(query.Get("sni"), query.Get("insecure"), "", "")
		if !ok {
			return invalid("INVALID_TLS_OPTIONS")
		}
		connection.TLS, connection.Obfs, connection.ObfsSecret = tls, query.Get("obfs"), query.Get("obfs-password")
		if (connection.Obfs != "" && connection.Obfs != "salamander") ||
			(connection.Obfs == "") != (connection.ObfsSecret == "") {
			return unsupported("UNSUPPORTED_HYSTERIA2_OBFS")
		}
	case "trojan":
		if hasPassword || !onlyQuery(query, "sni", "allowInsecure", "alpn", "type", "security") ||
			!emptyOr(query.Get("type"), "tcp") || !emptyOr(query.Get("security"), "tls") {
			return unsupported("UNSUPPORTED_TROJAN_OPTIONS")
		}
		tls, ok := parseTLS(query.Get("sni"), query.Get("allowInsecure"), query.Get("alpn"), "")
		if !ok {
			return invalid("INVALID_TLS_OPTIONS")
		}
		connection.TLS = tls
		connection.Transport.Kind = "tcp"
	case "anytls":
		if !onlyQuery(query, "sni", "peer", "insecure", "allowInsecure", "alpn", "fp", "client-fingerprint",
			"udp", "security", "type", "idle-session-check-interval", "idle-session-timeout", "min-idle-session") ||
			!emptyOr(strings.ToLower(query.Get("security")), "tls") || !emptyOr(strings.ToLower(query.Get("type")), "tcp") {
			return unsupported("UNSUPPORTED_ANYTLS_OPTIONS")
		}
		if hasPassword {
			connection.Credential += ":" + password
		}
		serverName := query.Get("sni")
		if serverName == "" {
			serverName = query.Get("peer")
		}
		fingerprint := query.Get("fp")
		if fingerprint == "" {
			fingerprint = query.Get("client-fingerprint")
		}
		insecure := query.Get("insecure")
		if allow := query.Get("allowInsecure"); allow != "" {
			first, ok := parseInsecure(insecure)
			second, allowed := parseInsecure(allow)
			if insecure != "" && (!ok || !allowed || first != second) {
				return invalid("INVALID_TLS_OPTIONS")
			}
			insecure = allow
		}
		tls, ok := parseTLS(serverName, insecure, joinALPN(query["alpn"]), fingerprint)
		if !ok {
			return invalid("INVALID_TLS_OPTIONS")
		}
		if value := strings.ToLower(strings.TrimSpace(query.Get("udp"))); value != "" {
			var udp bool
			switch value {
			case "1", "true":
				udp = true
			case "0", "false":
				udp = false
			default:
				return invalid("INVALID_ANYTLS_OPTIONS")
			}
			connection.UDP = &udp
		}
		for key, target := range map[string]**int{
			"idle-session-check-interval": &connection.IdleSessionCheckInterval,
			"idle-session-timeout":        &connection.IdleSessionTimeout,
			"min-idle-session":            &connection.MinIdleSession,
		} {
			raw := strings.TrimSpace(query.Get(key))
			if raw == "" {
				continue
			}
			seconds, ok := parseSeconds(raw)
			if !ok {
				return invalid("INVALID_ANYTLS_OPTIONS")
			}
			value := seconds
			*target = &value
		}
		connection.TLS = tls
	}
	return validateConnection(connection, name)
}

// Encode serializes one connection as a protocol URI. It returns "" when the
// connection cannot be represented by the URI format.
func Encode(connection source.Connection, name string) string {
	uri := url.URL{Scheme: connection.Protocol, Host: joinHostPort(connection.Server, int(connection.Port)),
		User: url.User(connection.Credential)}
	query := url.Values{}
	set := func(key, value string) {
		if value != "" {
			query.Set(key, value)
		}
	}
	tls := connection.TLS
	if tls != nil {
		set("sni", tls.ServerName)
	}
	switch connection.Protocol {
	case "ss":
		uri.User = url.User(base64.RawURLEncoding.EncodeToString([]byte(connection.Cipher + ":" + connection.Credential)))
	case "vless":
		if tls == nil {
			return ""
		}
		query.Set("security", "tls")
		if tls.Reality != nil {
			query.Set("security", "reality")
			set("pbk", tls.Reality.PublicKey)
			set("sid", tls.Reality.ShortID)
			set("spx", tls.Reality.SpiderX)
		}
		set("type", connection.Transport.Kind)
		set("path", connection.Transport.Path)
		set("host", connection.Transport.Host)
		set("serviceName", connection.Transport.ServiceName)
		set("flow", connection.Flow)
		set("fp", tls.Fingerprint)
		fallthrough
	case "trojan":
		if tls == nil {
			return ""
		}
		set("alpn", strings.Join(tls.ALPN, ","))
		if tls.Insecure {
			query.Set("allowInsecure", "1")
		}
	case "hysteria2":
		if tls == nil {
			return ""
		}
		set("obfs", connection.Obfs)
		set("obfs-password", connection.ObfsSecret)
		if tls.Insecure {
			query.Set("insecure", "1")
		}
	case "anytls":
		if tls == nil {
			return ""
		}
		set("alpn", strings.Join(tls.ALPN, ","))
		set("fp", tls.Fingerprint)
		if tls.Insecure {
			query.Set("insecure", "1")
		}
		if connection.UDP != nil {
			if *connection.UDP {
				query.Set("udp", "1")
			} else {
				query.Set("udp", "0")
			}
		}
		if connection.IdleSessionCheckInterval != nil {
			query.Set("idle-session-check-interval", strconv.Itoa(*connection.IdleSessionCheckInterval))
		}
		if connection.IdleSessionTimeout != nil {
			query.Set("idle-session-timeout", strconv.Itoa(*connection.IdleSessionTimeout))
		}
		if connection.MinIdleSession != nil {
			query.Set("min-idle-session", strconv.Itoa(*connection.MinIdleSession))
		}
	default:
		return ""
	}
	uri.RawQuery = query.Encode()
	encoded := uri.String()
	if name == "" {
		return encoded
	}
	// net/url leaves '+' literal in a fragment, but Parse (and real clients,
	// which treat the fragment as query-escaped) decode '+' as a space. Emit
	// the unambiguous %2B form so a literal plus round-trips while imported
	// subscriptions keep their existing plus-as-space meaning.
	fragment := strings.ReplaceAll((&url.URL{Fragment: name}).EscapedFragment(), "+", "%2B")
	return encoded + "#" + fragment
}

// DecodeBase64 decodes any of the base64 variants used by subscriptions.
func DecodeBase64(input string, whitespace bool) ([]byte, bool) {
	if whitespace {
		input = strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
				return -1
			}
			return r
		}, input)
	}
	for _, encoding := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if decoded, err := encoding.Strict().DecodeString(input); err == nil {
			return decoded, true
		}
	}
	return nil, false
}

func joinALPN(values []string) string {
	var protocols []string
	for _, value := range values {
		for _, item := range strings.Split(value, ",") {
			if item = strings.TrimSpace(item); item != "" {
				protocols = append(protocols, item)
			}
		}
	}
	return strings.Join(protocols, ",")
}

func parseSeconds(value string) (int, bool) {
	if seconds, err := strconv.Atoi(value); err == nil {
		return seconds, seconds >= 0
	}
	if span, err := time.ParseDuration(value); err == nil && span >= 0 {
		return int(span / time.Second), true
	}
	return 0, false
}

func parseInsecure(value string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "0", "false":
		return false, true
	case "1", "true":
		return true, true
	}
	return false, false
}

func parseVLESS(query url.Values, connection *source.Connection) string {
	if !onlyQuery(query, "security", "type", "sni", "allowInsecure", "alpn", "fp", "flow",
		"pbk", "sid", "spx", "path", "host", "serviceName", "encryption", "headerType") ||
		!emptyOr(query.Get("encryption"), "none") || !emptyOr(query.Get("headerType"), "none") {
		return "UNSUPPORTED_VLESS_OPTIONS"
	}
	security := query.Get("security")
	if security != "tls" && security != "reality" {
		return "UNSUPPORTED_VLESS_SECURITY"
	}
	tls, ok := parseTLS(query.Get("sni"), query.Get("allowInsecure"), query.Get("alpn"), query.Get("fp"))
	if !ok {
		return "INVALID_TLS_OPTIONS"
	}
	network := query.Get("type")
	switch network {
	case "", "tcp", "raw":
		network = "tcp"
		if query.Has("path") || query.Has("host") || query.Has("serviceName") {
			return "INCOMPATIBLE_TRANSPORT_OPTIONS"
		}
	case "ws":
		if !strings.HasPrefix(query.Get("path"), "/") || query.Has("serviceName") {
			return "INCOMPATIBLE_TRANSPORT_OPTIONS"
		}
	case "grpc":
		if query.Get("serviceName") == "" || query.Has("path") || query.Has("host") {
			return "INCOMPATIBLE_TRANSPORT_OPTIONS"
		}
	default:
		return "UNSUPPORTED_VLESS_TRANSPORT"
	}
	flow := query.Get("flow")
	if flow == "none" {
		flow = ""
	}
	if flow != "" && (flow != "xtls-rprx-vision" || network != "tcp") {
		return "UNSUPPORTED_VLESS_FLOW"
	}
	if security == "reality" {
		public, ok := DecodeBase64(query.Get("pbk"), false)
		short := query.Get("sid")
		_, err := hex.DecodeString(short)
		if !ok || len(public) != 32 || len(short) > 16 || err != nil || tls.ServerName == "" ||
			tls.Insecure || network == "ws" || (network == "tcp" && flow == "") {
			return "INVALID_REALITY_OPTIONS"
		}
		tls.Reality = &source.Reality{PublicKey: query.Get("pbk"), ShortID: strings.ToLower(short), SpiderX: query.Get("spx")}
	} else if query.Has("pbk") || query.Has("sid") || query.Has("spx") {
		return "INCOMPATIBLE_TLS_OPTIONS"
	}
	connection.TLS, connection.Flow = tls, flow
	connection.Transport = source.Transport{
		Kind: network, Path: query.Get("path"), Host: query.Get("host"), ServiceName: query.Get("serviceName"),
	}
	return ""
}

func parseTLS(serverName, insecure, alpn, fingerprint string) (*source.TLS, bool) {
	skipVerify, ok := parseInsecure(insecure)
	if !ok || (serverName != "" && CanonicalHost(serverName) == "") {
		return nil, false
	}
	switch fingerprint {
	case "", "chrome", "firefox", "safari", "edge", "ios", "android", "random", "randomized":
	default:
		return nil, false
	}
	var protocols []string
	if alpn != "" {
		protocols = strings.Split(alpn, ",")
		for _, protocol := range protocols {
			if protocol == "" || len(protocol) > 255 || strings.ContainsFunc(protocol, unicode.IsSpace) {
				return nil, false
			}
		}
	}
	return &source.TLS{ServerName: CanonicalHost(serverName), Insecure: skipVerify, ALPN: protocols, Fingerprint: fingerprint}, true
}

// CanonicalHost normalizes an IP literal or domain, returning "" when invalid.
func CanonicalHost(host string) string {
	if address, err := netip.ParseAddr(host); err == nil && address.Zone() == "" {
		return address.String()
	}
	if len(host) > 253 {
		return ""
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return ""
		}
		for _, c := range label {
			if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return ""
			}
		}
	}
	return strings.ToLower(host)
}

func supportedCipher(cipher string) bool {
	switch cipher {
	case "aes-128-gcm", "aes-256-gcm", "chacha20-ietf-poly1305":
		return true
	default:
		return false
	}
}

func onlyQuery(query url.Values, keys ...string) bool {
	for key := range query {
		found := false
		for _, allowed := range keys {
			found = found || key == allowed
		}
		if !found {
			return false
		}
	}
	return true
}

func emptyOr(value, allowed string) bool { return value == "" || value == allowed }

func failed(state source.ParseState, code string) source.Record {
	return source.Record{State: state, Code: code}
}

func invalid(code string) source.Record { return failed(source.Invalid, code) }

func unsupported(code string) source.Record { return failed(source.Unsupported, code) }

func safeName(value string) bool {
	return len(value) <= 512 && !strings.ContainsFunc(value, unicode.IsControl)
}

func validateConnection(connection source.Connection, name string) source.Record {
	if !safeName(name) || connection.Server == "" || connection.Port == 0 ||
		connection.Credential == "" || !utf8.ValidString(connection.Credential) ||
		strings.ContainsFunc(connection.Credential, unicode.IsControl) {
		return invalid("INVALID_CONNECTION")
	}
	return source.Record{State: source.Complete, Name: name, Connection: &connection}
}

// joinHostPort renders a host and port the way net.JoinHostPort does, without
// pulling the net package into the domain layer.
func joinHostPort(host string, port int) string {
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return host + ":" + strconv.Itoa(port)
}

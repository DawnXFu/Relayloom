package targeturi

import (
	"bytes"
	"encoding/base64"
	"errors"
	"net"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/source"
)

func Compatible(connection source.Connection) bool {
	line := encode(connection, "node")
	if line == "" {
		return false
	}
	parsed := sourceinput.Parse([]byte(line))
	return len(parsed.Records) == 1 && parsed.Records[0].State == source.Complete &&
		reflect.DeepEqual(parsed.Records[0].Connection, &connection)
}

func Compile(snapshot generation.Snapshot) ([]byte, error) {
	if snapshot.Target.Format != "uri_base64" || len(snapshot.Nodes) == 0 {
		return nil, errors.New("invalid URI target snapshot")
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
		content.WriteString(encode(connection, name+suffix))
		content.WriteByte('\n')
	}
	if base64.StdEncoding.EncodedLen(content.Len()) > sourceinput.MaxInputBytes {
		return nil, errors.New("URI subscription exceeds size limit")
	}
	plain := []byte(content.String())
	defer clear(plain)
	encoded := base64.StdEncoding.AppendEncode(nil, plain)
	decoded, err := base64.StdEncoding.Strict().AppendDecode(nil, encoded)
	defer clear(decoded)
	if err != nil || !validSubscription(decoded, snapshot.Nodes) {
		clear(encoded)
		return nil, errors.New("invalid compiled URI subscription")
	}
	return encoded, nil
}

func validSubscription(decoded []byte, nodes []generation.Selection) bool {
	for _, node := range nodes {
		line, remaining, found := bytes.Cut(decoded, []byte{'\n'})
		if !found {
			return false
		}
		parsed := sourceinput.Parse(line)
		if len(parsed.Records) != 1 || parsed.Records[0].State != source.Complete ||
			!reflect.DeepEqual(parsed.Records[0].Connection, &node.Definition.Connection) {
			return false
		}
		decoded = remaining
	}
	return len(decoded) == 0
}

func encode(connection source.Connection, name string) string {
	uri := url.URL{Scheme: connection.Protocol, Host: net.JoinHostPort(connection.Server, strconv.Itoa(int(connection.Port))),
		User: url.User(connection.Credential), Fragment: name}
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
	return uri.String()
}

package sourceinput

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"relayloom/internal/domain/source"
)

const (
	ssURI    = "ss://YWVzLTEyOC1nY206c3ludGhldGlj@proxy.example:443#fixture"
	vlessURI = "vless://9d3c67ca-47af-4fa8-b7c1-491120a4de0d@proxy.example:443?security=tls&type=ws&path=%2Fsynthetic&sni=front.example#fixture"
)

func TestInputPreservesPartialFailuresAndOriginalBytes(t *testing.T) {
	badURI := strings.Replace(vlessURI, "#fixture", "&unknown=1#fixture", 1)
	raw := []byte(ssURI + "\n" + badURI + "\nnot-a-uri\n")
	input := Parse(raw)
	if !input.Usable || input.Code != "" || len(input.Records) != 3 ||
		input.Records[0].State != source.Complete || input.Records[1].State != source.Unsupported ||
		input.Records[1].Connection != nil || input.Records[2].State != source.Invalid ||
		!bytes.Equal(input.Raw, raw) || !bytes.Contains(input.Records[1].Raw, []byte("unknown=1")) {
		t.Fatalf("unexpected parse states: %s, %d entries", input.Code, len(input.Records))
	}
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawURLEncoding} {
		text := encoding.EncodeToString(raw)
		input := Parse([]byte(text[:10] + "\r\n" + text[10:]))
		if input.Format != "base64" || !input.Usable || len(input.Records) != 3 {
			t.Fatal("base64 input lost records")
		}
	}
}

func TestStructuredFormatsNormalizeWithoutDroppingSemantics(t *testing.T) {
	for _, fixture := range []struct {
		name, raw, format, protocol string
		nonNode                     bool
	}{
		{"mihomo", "proxies:\n  - {name: fixture, type: ss, server: PROXY.example, port: 443, cipher: aes-128-gcm, password: synthetic, udp: true}\nproxy-groups: []\n", "clash_yaml", "ss", true},
		{"sing-box", `{"outbounds":[{"type":"shadowsocks","tag":"fixture","server":"proxy.example","server_port":443,"method":"aes-128-gcm","password":"synthetic"},{"type":"direct","tag":"direct"}]}`, "singbox_json", "ss", true},
		{"xray", `{"outbounds":[{"protocol":"vless","tag":"fixture","settings":{"vnext":[{"address":"proxy.example","port":443,"users":[{"id":"9d3c67ca-47af-4fa8-b7c1-491120a4de0d","encryption":"none"}]}]},"streamSettings":{"network":"ws","security":"tls","tlsSettings":{"serverName":"front.example"},"wsSettings":{"path":"/synthetic"}}}]}`, "xray_json", "vless", false},
		{"hysteria2", "hy2://synthetic@PROXY.example/?obfs=salamander&obfs-password=fixture&sni=front.example#fixture", "uri", "hysteria2", false},
		{"anytls uri", "anytls://secret@PROXY.example/?sni=front.example&alpn=h2&fp=chrome&insecure=1&udp=1#fixture", "uri", "anytls", false},
		{"anytls mihomo", "proxies:\n  - {name: fixture, type: anytls, server: PROXY.example, port: 443, password: secret, sni: front.example, client-fingerprint: chrome, alpn: [h2], skip-cert-verify: true, udp: true}\n", "clash_yaml", "anytls", false},
		{"anytls sing-box", `{"outbounds":[{"type":"anytls","tag":"fixture","server":"proxy.example","server_port":443,"password":"secret","tls":{"enabled":true,"server_name":"front.example","insecure":true,"alpn":["h2"],"utls":{"enabled":true,"fingerprint":"chrome"}}}]}`, "singbox_json", "anytls", false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			input := Parse([]byte(fixture.raw))
			if !input.Usable || input.Format != fixture.format || len(input.Records) == 0 {
				t.Fatalf("format %q, failure %q", input.Format, input.Code)
			}
			record := input.Records[0]
			connection := record.Connection
			if connection == nil || record.Name != "fixture" || connection.Protocol != fixture.protocol ||
				connection.Server != "proxy.example" || connection.Port != 443 {
				t.Fatal("connection fields did not survive input")
			}
			if fixture.nonNode && (len(input.Records) != 2 || input.Records[1].State != source.NonNode) {
				t.Fatal("non-node content lost")
			}
			if fixture.protocol == "vless" {
				uri := Parse([]byte(vlessURI)).Records[0].Connection
				if connection.Transport != uri.Transport || connection.TLS.ServerName != uri.TLS.ServerName {
					t.Fatal("Xray TLS or WebSocket parameters changed")
				}
			}
		})
	}
}

func TestInputRejectsWholeFailuresAndAmbiguousFields(t *testing.T) {
	for _, fixture := range []struct{ raw, code string }{
		{"", "EMPTY_INPUT"},
		{"<!doctype html><title>Expired</title>", "NON_SUBSCRIPTION_PAGE"},
		{`{"outbounds":[`, "INVALID_JSON_SUBSCRIPTION"},
		{`{"outbounds":[],"outbounds":[]}`, "INVALID_JSON_SUBSCRIPTION"},
		{"proxies: [", "INVALID_YAML_SUBSCRIPTION"},
		{"proxies:\n  - {name: one, name: two, type: ss}\n", "NO_COMPLETE_RECORDS"},
		{"proxies: []\n---\nproxies: []", "INVALID_YAML_SUBSCRIPTION"},
		{"proxies:\n  - &node {name: one, type: ss}\n  - *node\n", "NO_COMPLETE_RECORDS"},
		{strings.Replace(ssURI, "#fixture", "?plugin=unknown#fixture", 1), "NO_COMPLETE_RECORDS"},
		{strings.Replace(vlessURI, "#fixture", "&security=tls#fixture", 1), "NO_COMPLETE_RECORDS"},
		{`{"outbounds":[{"type":"shadowsocks","server":"a","server":"b","server_port":443,"method":"aes-128-gcm","password":"synthetic"}]}`, "NO_COMPLETE_RECORDS"},
	} {
		if input := Parse([]byte(fixture.raw)); input.Usable || input.Code != fixture.code {
			t.Fatalf("unexpected failure: %s, expected %s", input.Code, fixture.code)
		}
	}
}

func TestURITextOnlyLooksAtFirstMeaningfulLine(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{"# comment\nss://YWVzLTEyOC1nY206c3ludGhldGlj@proxy.example:443#fixture\n", true},
		{"proxies:\n  - {type: ss, dns: [tls://1.1.1.1]}\n", false},
		{"https://example.com/subscription", false},
		{"", false},
	}
	for _, c := range cases {
		if got := isURIText([]byte(c.raw)); got != c.want {
			t.Fatalf("isURIText(%q) = %v, want %v", c.raw, got, c.want)
		}
	}
}

func TestAnyTLSOptionsSurviveEveryFormat(t *testing.T) {
	for _, fixture := range []struct {
		name, raw string
	}{
		{"uri", "anytls://secret@proxy.example:443?sni=front.example&client-fingerprint=chrome&alpn=h2%2Ch3&udp=1&idle-session-check-interval=30&idle-session-timeout=60&min-idle-session=2#50%节点"},
		{"clash", "proxies:\n  - {name: fixture, type: anytls, server: proxy.example, port: 443, password: secret, sni: front.example, client-fingerprint: chrome, alpn: \"h2,h3\", skip-cert-verify: true, udp: true, tfo: false, mptcp: false, smux: {enabled: false}, idle-session-check-interval: 30s, idle-session-timeout: 60, min-idle-session: 2}\n"},
		{"sing-box", `{"outbounds":[{"type":"anytls","tag":"fixture","server":"proxy.example","server_port":443,"password":"secret","idle_session_check_interval":"30s","idle_session_timeout":"60s","min_idle_session":2,"tls":{"enabled":true,"server_name":"front.example","alpn":["h2","h3"],"utls":{"enabled":false,"fingerprint":"chrome"}}}]}`},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			input := Parse([]byte(fixture.raw))
			if !input.Usable || len(input.Records) != 1 || input.Records[0].State != source.Complete {
				t.Fatalf("unexpected parse result: %#v", input)
			}
			connection := input.Records[0].Connection
			if connection == nil || connection.Protocol != "anytls" || connection.TLS == nil {
				t.Fatalf("anytls connection missing: %#v", connection)
			}
			if connection.IdleSessionCheckInterval == nil || *connection.IdleSessionCheckInterval != 30 ||
				connection.IdleSessionTimeout == nil || *connection.IdleSessionTimeout != 60 ||
				connection.MinIdleSession == nil || *connection.MinIdleSession != 2 {
				t.Fatalf("idle settings lost: %#v", connection)
			}
			if strings.Join(connection.TLS.ALPN, ",") != "h2,h3" {
				t.Fatalf("ALPN lost: %#v", connection.TLS.ALPN)
			}
		})
	}
	if name := Parse([]byte("anytls://secret@proxy.example:443#50%节点")).Records[0].Name; name != "50%节点" {
		t.Fatalf("name with bare percent mangled: %q", name)
	}
}

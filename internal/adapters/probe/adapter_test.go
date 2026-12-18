package probe

import (
	"encoding/json"
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"

	detectionapp "relayloom/internal/application/detection"
	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/source"
)

func testConnections() map[string]source.Connection {
	return map[string]source.Connection{
		"ss": {
			Protocol:   "ss",
			Server:     "ss.example.com",
			Port:       443,
			Cipher:     "aes-128-gcm",
			Credential: "secret",
		},
		"trojan": {
			Protocol:   "trojan",
			Server:     "trojan.example.com",
			Port:       443,
			Credential: "pass",
			TLS:        &source.TLS{ServerName: "trojan.example.com"},
		},
		"vless_reality": {
			Protocol:   "vless",
			Server:     "vless.example.com",
			Port:       443,
			Credential: "11111111-1111-1111-1111-111111111111",
			Flow:       "xtls-rprx-vision",
			TLS: &source.TLS{
				ServerName:  "www.example.com",
				Fingerprint: "chrome",
				Reality:     &source.Reality{PublicKey: "aGVsbG8td29ybGQtMTIzNDU2Nzg5MDEyMzQ1Njc4OTA", ShortID: "abcd"},
			},
		},
		"vless_ws": {
			Protocol:   "vless",
			Server:     "ws.example.com",
			Port:       443,
			Credential: "11111111-1111-1111-1111-111111111111",
			TLS:        &source.TLS{ServerName: "ws.example.com", ALPN: []string{"http/1.1"}},
			Transport:  source.Transport{Kind: "ws", Path: "/ws", Host: "cdn.example.com"},
		},
		"hysteria2": {
			Protocol:   "hysteria2",
			Server:     "hy2.example.com",
			Port:       443,
			Credential: "hy2pass",
			TLS:        &source.TLS{ServerName: "hy2.example.com"},
		},
		"anytls": {
			Protocol:   "anytls",
			Server:     "anytls.example.com",
			Port:       443,
			Credential: "anypass",
			TLS:        &source.TLS{ServerName: "anytls.example.com"},
		},
		"tuic": {
			Protocol:   "tuic",
			Server:     "tuic.example.com",
			Port:       443,
			Credential: "tuicpass",
			TLS:        &source.TLS{ServerName: "tuic.example.com"},
		},
	}
}

func TestAdapterSupportsMatrix(t *testing.T) {
	conns := testConnections()
	sb := AdapterForID("singbox")
	mh := AdapterForID("mihomo")
	xr := AdapterForID("xray")

	if sb.ID() != "singbox" || mh.ID() != "mihomo" || xr.ID() != "xray" {
		t.Fatalf("unexpected adapter IDs: %q %q %q", sb.ID(), mh.ID(), xr.ID())
	}

	for _, proto := range []string{"ss", "trojan", "vless_reality", "vless_ws", "hysteria2", "anytls"} {
		if ok, reason := sb.Supports(conns[proto]); !ok {
			t.Errorf("singbox should support %s, got reason=%q", proto, reason)
		}
		if ok, reason := mh.Supports(conns[proto]); !ok {
			t.Errorf("mihomo should support %s, got reason=%q", proto, reason)
		}
	}

	for _, proto := range []string{"ss", "trojan", "vless_reality", "vless_ws"} {
		if ok, reason := xr.Supports(conns[proto]); !ok {
			t.Errorf("xray should support %s, got reason=%q", proto, reason)
		}
	}
	for _, proto := range []string{"hysteria2", "anytls", "tuic"} {
		ok, reason := xr.Supports(conns[proto])
		if ok || reason != UnsupportedProtocolCode {
			t.Errorf("xray should reject %s with %s, got ok=%v reason=%q", proto, UnsupportedProtocolCode, ok, reason)
		}
	}
}

func TestSingboxAdapterBuildProbeConfig(t *testing.T) {
	conns := testConnections()
	adapter := AdapterForID("singbox")
	name, data, args, err := adapter.BuildProbeConfig(conns["ss"], 10808, "u1", "p1")
	if err != nil {
		t.Fatalf("BuildProbeConfig failed: %v", err)
	}
	if name != "probe.json" || !slices.Equal(args, []string{"run", "-c"}) {
		t.Fatalf("unexpected filename=%q args=%v", name, args)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	inbounds := doc["inbounds"].([]any)
	in := inbounds[0].(map[string]any)
	if in["type"] != "mixed" || in["listen"] != "127.0.0.1" || int(in["listen_port"].(float64)) != 10808 {
		t.Fatalf("unexpected singbox inbound: %+v", in)
	}
}

func TestMihomoAdapterBuildProbeConfig(t *testing.T) {
	conns := testConnections()
	adapter := AdapterForID("mihomo")
	name, data, args, err := adapter.BuildProbeConfig(conns["hysteria2"], 10809, "u2", "p2")
	if err != nil {
		t.Fatalf("BuildProbeConfig failed: %v", err)
	}
	if name != "probe.yaml" || !slices.Equal(args, []string{"-d", ".", "-f"}) {
		t.Fatalf("unexpected filename=%q args=%v", name, args)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if _, hasMixed := doc["mixed-port"]; hasMixed {
		t.Fatal("mihomo probe config should not set mixed-port")
	}
	// A probe instance runs beside the live one, so it must own no inbound
	// listener other than its own socks port, no controller API, and no sniffer.
	for _, key := range []string{"port", "redir-port", "tproxy-port", "external-controller", "external-ui", "sniffer"} {
		if _, present := doc[key]; present {
			t.Fatalf("mihomo probe config should not set %s", key)
		}
	}
	if doc["socks-port"] != 10809 || doc["bind-address"] != "127.0.0.1" || doc["log-level"] != "silent" {
		t.Fatalf("unexpected mihomo settings: %+v", doc)
	}
	auth := doc["authentication"].([]any)
	if len(auth) != 1 || auth[0] != "u2:p2" {
		t.Fatalf("unexpected authentication: %+v", auth)
	}
	proxies := doc["proxies"].([]any)
	if len(proxies) != 1 {
		t.Fatalf("expected 1 proxy, got %d", len(proxies))
	}
	rules := doc["rules"].([]any)
	if len(rules) != 1 {
		t.Fatalf("expected 1 MATCH rule, got %v", rules)
	}

	// Non-hysteria2 connections with unspecified UDP should enable UDP by
	// default in Mihomo probe configs and still strip sniffer.
	_, ssData, _, err := adapter.BuildProbeConfig(conns["ss"], 10811, "u2", "p2")
	if err != nil {
		t.Fatalf("BuildProbeConfig(ss) failed: %v", err)
	}
	var ssDoc map[string]any
	if err := yaml.Unmarshal(ssData, &ssDoc); err != nil {
		t.Fatal(err)
	}
	if _, hasSniffer := ssDoc["sniffer"]; hasSniffer {
		t.Fatal("mihomo ss probe config should not set sniffer")
	}
	ssProxy := ssDoc["proxies"].([]any)[0].(map[string]any)
	if ssProxy["udp"] != true {
		t.Fatalf("expected ss probe proxy udp=true, got %v", ssProxy)
	}
	if ssRules := ssDoc["rules"].([]any); len(ssRules) != 1 {
		t.Fatalf("expected 1 MATCH rule for UDP-enabled ss probe, got %v", ssRules)
	}
}

func TestXrayAdapterBuildProbeConfig(t *testing.T) {
	conns := testConnections()
	adapter := AdapterForID("xray")
	for _, key := range []string{"ss", "trojan", "vless_reality", "vless_ws"} {
		name, data, args, err := adapter.BuildProbeConfig(conns[key], 10810, "u3", "p3")
		if err != nil {
			t.Fatalf("BuildProbeConfig(%s) failed: %v", key, err)
		}
		if name != "probe.json" || !slices.Equal(args, []string{"run", "-c"}) {
			t.Fatalf("unexpected filename=%q args=%v", name, args)
		}
		var doc map[string]any
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		inbounds := doc["inbounds"].([]any)
		in := inbounds[0].(map[string]any)
		if in["protocol"] != "socks" || in["listen"] != "127.0.0.1" || int(in["port"].(float64)) != 10810 {
			t.Fatalf("unexpected xray inbound: %+v", in)
		}
		outbounds := doc["outbounds"].([]any)
		if len(outbounds) != 1 {
			t.Fatalf("expected 1 outbound, got %d", len(outbounds))
		}
	}
}

func TestProbeTargetRejectsUnsupportedProtocolBeforeSpawn(t *testing.T) {
	conns := testConnections()
	res := probeTarget(t.Context(), nil, "", "", AdapterForID("xray"), detectionapp.ProbeTarget{
		Connection: conns["hysteria2"],
		Endpoint:   detection.Endpoint{ID: "default", TCPURL: "https://www.gstatic.com/generate_204"},
	})
	if res.Reason != UnsupportedProtocolCode || res.TCPState != detection.Indeterminate {
		t.Fatalf("expected %s, got %+v", UnsupportedProtocolCode, res)
	}
	// Ensure Runner defaults to singbox when Adapter is nil
	r := Runner{Stager: stubStager{}}
	if r.adapter().ID() != "singbox" {
		t.Fatalf("expected default adapter singbox, got %q", r.adapter().ID())
	}
}

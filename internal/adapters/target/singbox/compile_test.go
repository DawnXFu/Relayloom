package singbox

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

var direct = resources.Ref{Kind: "builtin", ID: "DIRECT"}
var reject = resources.Ref{Kind: "builtin", ID: "REJECT"}

func singFixture() generation.FullSnapshot {
	return generation.FullSnapshot{
		Snapshot: generation.Snapshot{Target: resources.Target{ID: "target", Format: "singbox"}},
		Routes:   []generation.Route{{ID: "final", Outbound: reject, Final: true}},
	}
}

func decodeSingbox(t *testing.T, s generation.FullSnapshot) map[string]any {
	t.Helper()
	data, issues, err := Compile(s)
	if err != nil || len(issues) != 0 {
		t.Fatalf("compile failed: %v %v", issues, err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func wantSingIssue(t *testing.T, s generation.FullSnapshot, code string) {
	t.Helper()
	if data, issues, err := Compile(s); len(data) != 0 || err != nil || !slices.ContainsFunc(issues, func(i generation.Diagnostic) bool { return i.Code == code }) {
		t.Fatalf("expected %s with no artifact, got %v %v", code, issues, err)
	}
}

func TestSingboxProtocols(t *testing.T) {
	const uuid = "04e21f9e-b9c9-4b1b-a2fe-2ad8cf996305"
	reality := &source.Reality{PublicKey: strings.Repeat("A", 43), ShortID: "abcd"}
	cases := []struct {
		name       string
		connection source.Connection
		kind       string
		fields     map[string]any
	}{
		{"ss", source.Connection{Protocol: "ss", Cipher: "chacha20-ietf-poly1305", UDP: new(false)}, "shadowsocks", map[string]any{"method": "chacha20-ietf-poly1305", "password": uuid, "network": "tcp"}},
		{"vless tls", source.Connection{Protocol: "vless", TLS: &source.TLS{ServerName: "edge.example", Fingerprint: "firefox", ALPN: []string{"h2", "http/1.1"}, Insecure: true}, Transport: source.Transport{Kind: "tcp"}, Flow: "xtls-rprx-vision"}, "vless", map[string]any{"uuid": uuid, "flow": "xtls-rprx-vision", "tls": map[string]any{"enabled": true, "server_name": "edge.example", "insecure": true, "alpn": []any{"h2", "http/1.1"}, "utls": map[string]any{"enabled": true, "fingerprint": "firefox"}}}},
		{"vless ws", source.Connection{Protocol: "vless", TLS: &source.TLS{}, Transport: source.Transport{Kind: "ws", Path: "/v?x=1", Host: "ws.example"}}, "vless", map[string]any{"transport": map[string]any{"type": "ws", "path": "/v?x=1", "headers": map[string]any{"Host": "ws.example"}}}},
		{"vless grpc", source.Connection{Protocol: "vless", TLS: &source.TLS{}, Transport: source.Transport{Kind: "grpc", ServiceName: "fixture"}}, "vless", map[string]any{"transport": map[string]any{"type": "grpc", "service_name": "fixture"}}},
		{"vless reality", source.Connection{Protocol: "vless", TLS: &source.TLS{ServerName: "edge.example", Fingerprint: "chrome", Reality: reality}, Transport: source.Transport{Kind: "tcp"}, Flow: "xtls-rprx-vision"}, "vless", map[string]any{"tls": map[string]any{"enabled": true, "server_name": "edge.example", "utls": map[string]any{"enabled": true, "fingerprint": "chrome"}, "reality": map[string]any{"enabled": true, "public_key": reality.PublicKey, "short_id": "abcd"}}}},
		{"vless reality grpc", source.Connection{Protocol: "vless", TLS: &source.TLS{ServerName: "edge.example", Fingerprint: "chrome", Reality: reality}, Transport: source.Transport{Kind: "grpc", ServiceName: "fixture"}}, "vless", map[string]any{"transport": map[string]any{"type": "grpc", "service_name": "fixture"}}},
		{"trojan", source.Connection{Protocol: "trojan", TLS: &source.TLS{ServerName: "edge.example", Insecure: true, ALPN: []string{"h2"}}, Transport: source.Transport{Kind: "tcp"}}, "trojan", map[string]any{"password": uuid, "tls": map[string]any{"enabled": true, "server_name": "edge.example", "alpn": []any{"h2"}, "insecure": true}}},
		{"hysteria2", source.Connection{Protocol: "hysteria2", TLS: &source.TLS{ServerName: "edge.example", Insecure: true}, Obfs: "salamander", ObfsSecret: "{{SECRET_cj6lqtis}}"}, "hysteria2", map[string]any{"password": uuid, "obfs": map[string]any{"type": "salamander", "password": "{{SECRET_cj6lqtis}}"}, "tls": map[string]any{"enabled": true, "server_name": "edge.example", "insecure": true}}},
		{"anytls", source.Connection{Protocol: "anytls", TLS: &source.TLS{ServerName: "edge.example", Fingerprint: "chrome", ALPN: []string{"h2"}, Insecure: true}}, "anytls", map[string]any{"password": uuid, "tls": map[string]any{"enabled": true, "server_name": "edge.example", "alpn": []any{"h2"}, "insecure": true, "utls": map[string]any{"enabled": true, "fingerprint": "chrome"}}}},
		{"anytls idle", source.Connection{Protocol: "anytls", TLS: &source.TLS{}, IdleSessionCheckInterval: secondsPointer(30), IdleSessionTimeout: secondsPointer(60), MinIdleSession: secondsPointer(2)}, "anytls", map[string]any{"idle_session_check_interval": "30s", "idle_session_timeout": "60s", "min_idle_session": float64(2)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.connection
			c.Server, c.Port, c.Credential = "2001:db8::1", 443, uuid
			s := singFixture()
			s.Nodes = []generation.Selection{{NodeID: "n,\n", Definition: generation.Definition{ID: "d", Name: "DIRECT", Connection: c}}}
			s.Routes[0].Outbound = resources.Ref{Kind: "node", ID: s.Nodes[0].NodeID}
			cfg := decodeSingbox(t, s)
			ob := cfg["outbounds"].([]any)[1].(map[string]any)
			if ob["server"] != c.Server || ob["server_port"] != float64(c.Port) || ob["type"] != tc.kind {
				t.Fatal("outbound endpoint changed")
			}
			tag := ob["tag"].(string)
			if tag == "" || tag == "DIRECT" || strings.ContainsRune(tag, '\n') || cfg["route"].(map[string]any)["final"] != tag {
				t.Fatal("unsafe or inconsistent outbound identity")
			}
			for field, want := range tc.fields {
				if !reflect.DeepEqual(ob[field], want) {
					t.Errorf("field %s: got %v, want %v", field, ob[field], want)
				}
			}
		})
	}
}

func TestSingboxRejectsFieldsItCannotPreserve(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*source.Connection)
	}{
		{"spiderX", func(c *source.Connection) { c.TLS.Reality.SpiderX = "/custom" }},
		{"Reality WS", func(c *source.Connection) { c.Flow = ""; c.Transport = source.Transport{Kind: "ws", Path: "/v"} }},
		{"transport stray field", func(c *source.Connection) { c.Transport.Path = "/ignored" }},
		{"invalid flow", func(c *source.Connection) { c.Flow = "something-else" }},
		{"ignored credential field", func(c *source.Connection) { c.ObfsSecret = "{{SECRET_me4kc72u}}" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := source.Connection{Protocol: "vless", Server: "127.0.0.1", Port: 443, Credential: "04e21f9e-b9c9-4b1b-a2fe-2ad8cf996305",
				TLS:       &source.TLS{ServerName: "edge.example", Fingerprint: "chrome", Reality: &source.Reality{PublicKey: strings.Repeat("A", 43)}},
				Transport: source.Transport{Kind: "tcp"}, Flow: "xtls-rprx-vision"}
			tc.change(&c)
			if Compatible(c) {
				t.Fatal("incompatible connection selected")
			}
			s := singFixture()
			s.Nodes = []generation.Selection{{NodeID: "n", Definition: generation.Definition{ID: "d", Connection: c}}}
			wantSingIssue(t, s, "TARGET_INCOMPATIBLE")
		})
	}
}

func TestSingboxGroupsAndRouting(t *testing.T) {
	s := singFixture()
	autoRef := resources.Ref{Kind: "group", ID: "auto"}
	manual := resources.Ref{Kind: "group", ID: "manual"}
	s.Groups = []resources.Group{
		{ID: "fixed", Mode: "fixed", Members: []resources.Ref{direct, manual}, Selected: &manual},
		{ID: "manual", Mode: "select", Members: []resources.Ref{autoRef, direct}},
		{ID: "auto", Mode: "urltest", Members: []resources.Ref{direct}},
	}
	rule := resources.RuleSet{ID: "provider", Remote: &resources.RemoteRule{URL: "http://127.0.0.1:8765/rules", Format: "singbox_source", MatchKind: "mixed"}}
	atoms := []resources.RuleAtom{{Kind: "domain", Value: "one.example"}, {Kind: "suffix", Value: "example"}, {Kind: "keyword", Value: "key"}, {Kind: "cidr", Value: "192.0.2.0/24"}, {Kind: "cidr", Value: "2001:db8::/32"}}
	s.Routes = append([]generation.Route{
		{ID: "route1", Outbound: direct, Conditions: append(generation.InlineConditions(atoms...), generation.RemoteCondition(rule))},
		{ID: "route2", Outbound: manual, Conditions: generation.InlineConditions(resources.RuleAtom{Kind: "domain", Value: "two.example"})},
	}, s.Routes...)
	cfg := decodeSingbox(t, s)
	if _, exists := cfg["dns"]; exists {
		t.Fatal("native default overridden")
	}
	route := cfg["route"].(map[string]any)
	rules := route["rules"].([]any)
	fields := []string{"domain", "domain_suffix", "domain_keyword", "ip_cidr", "ip_cidr"}
	for i, field := range fields {
		rule := rules[i+1].(map[string]any)
		if !reflect.DeepEqual(rule[field], []any{atoms[i].Value}) || rule["outbound"] != "DIRECT" {
			t.Fatalf("classification order or OR semantics changed: %v", rules)
		}
	}
	if !reflect.DeepEqual(rules[6].(map[string]any)["rule_set"], []any{providerTag("ruleset-provider", "provider")}) || rules[7].(map[string]any)["outbound"] != "group-manual" ||
		!reflect.DeepEqual(rules[8], map[string]any{"action": "reject"}) {
		t.Fatalf("provider, second classification or reject final missing: %v", rules)
	}
	provider := route["rule_set"].([]any)[0].(map[string]any)
	if provider["type"] != "remote" || provider["format"] != "source" || provider["http_client"] == nil {
		t.Fatal("missing explicit remote client")
	}
	groups := cfg["outbounds"].([]any)[1:]
	fixed, selectGroup, auto := groups[0].(map[string]any), groups[1].(map[string]any), groups[2].(map[string]any)
	if fixed["type"] != "selector" || !reflect.DeepEqual(fixed["outbounds"], []any{"group-manual"}) ||
		!reflect.DeepEqual(selectGroup["outbounds"], []any{"group-auto", "DIRECT"}) || auto["type"] != "urltest" || auto["url"] == nil || auto["interval"] == nil || auto["tolerance"] == nil {
		t.Fatalf("group semantics changed: %v", groups)
	}
	s.Groups[0].Selected = nil
	wantSingIssue(t, s, "AMBIGUOUS_FIXED_MEMBER")
	s.Groups[0].Selected = &manual
	s.Groups[2].Members = nil
	wantSingIssue(t, s, "EMPTY_GROUP")
	s.Groups[2].Members = []resources.Ref{{Kind: "source", ID: "empty"}}
	wantSingIssue(t, s, "EMPTY_SOURCE")
	s.Groups[2].Members = []resources.Ref{reject}
	wantSingIssue(t, s, "TARGET_GROUP_MEMBER_INCOMPATIBLE")
}

func TestSingboxDoesNotInferDirectForRejectRemote(t *testing.T) {
	s := singFixture()
	rule := resources.RuleSet{ID: "remote", Remote: &resources.RemoteRule{
		URL: "http://127.0.0.1/rules", Format: "singbox_binary", MatchKind: "domain",
	}}
	s.Routes = append([]generation.Route{{ID: "deny", Outbound: reject, Conditions: []generation.RouteCondition{generation.RemoteCondition(rule)}}}, s.Routes...)
	wantSingIssue(t, s, "REMOTE_RULE_DOWNLOAD_OUTBOUND_REQUIRED")
	s.Routes[1].Outbound = direct
	if _, issues, err := Compile(s); err != nil || len(issues) != 0 {
		t.Fatalf("expected reject-routed remote set to fall back to dialable final outbound, got err=%v issues=%+v", err, issues)
	}
}

func TestSingboxDNSAndRemoteBootstrap(t *testing.T) {
	s := singFixture()
	s.Resolvers = []generation.Resolver{
		{DNSResolver: resources.DNSResolver{ID: "root", Protocol: "udp", Address: "127.0.0.1:5300"}, Outbound: direct},
		{DNSResolver: resources.DNSResolver{ID: "tcp", Protocol: "tcp", Address: "[::1]:5301"}, Outbound: direct},
		{DNSResolver: resources.DNSResolver{ID: "tls", Protocol: "tls", Address: "dot.example", BootstrapID: "root"}, Outbound: direct},
		{DNSResolver: resources.DNSResolver{ID: "web", Protocol: "https", Address: "doh.example/dns%2Fquery", BootstrapID: "tls"}, Outbound: direct},
	}
	s.DefaultResolverID = "web"
	s.DNSMatches = []generation.DNSMatch{
		{ResolverID: "tcp", Conditions: generation.InlineConditions(resources.RuleAtom{Kind: "suffix", Value: "example"})},
		{ResolverID: "tls", Conditions: generation.InlineConditions(resources.RuleAtom{Kind: "domain", Value: "other.example"})},
	}
	dns := decodeSingbox(t, s)["dns"].(map[string]any)
	servers := dns["servers"].([]any)
	for i, kind := range []string{"udp", "tcp", "tls", "https"} {
		if servers[i].(map[string]any)["type"] != kind {
			t.Fatalf("wrong resolver type: %v", servers)
		}
	}
	tls, web := servers[2].(map[string]any), servers[3].(map[string]any)
	if tls["domain_resolver"] != servers[0].(map[string]any)["tag"] || web["domain_resolver"] != tls["tag"] ||
		dns["final"] != web["tag"] || web["path"] != "/dns%2Fquery" {
		t.Fatalf("bootstrap or default changed: %v", dns)
	}
	rules := dns["rules"].([]any)
	if !reflect.DeepEqual(rules[0].(map[string]any)["domain_suffix"], []any{"example"}) || !reflect.DeepEqual(rules[1].(map[string]any)["domain"], []any{"other.example"}) {
		t.Fatal("DNS rule order changed")
	}
	s.Resolvers[0].BootstrapID = "web"
	wantSingIssue(t, s, "DNS_BOOTSTRAP_CYCLE")
	rule := resources.RuleSet{ID: "remote", Remote: &resources.RemoteRule{URL: "https://rules.example/set.srs", Format: "singbox_binary", MatchKind: "domain"}}
	s.Routes = append([]generation.Route{{ID: "r", Outbound: direct, Conditions: []generation.RouteCondition{generation.RemoteCondition(rule)}}}, s.Routes...)
	wantSingIssue(t, s, "REMOTE_RULE_BOOTSTRAP_CYCLE")
	s.Resolvers[0].BootstrapID = ""
	rule.Remote.Format = "mihomo_yaml"
	wantSingIssue(t, s, "REMOTE_RULE_INCOMPATIBLE")
	s.DNSMatches[0].Conditions[0].Atom.Kind = "cidr"
	wantSingIssue(t, s, "TARGET_DNS_INCOMPATIBLE")
}

func secondsPointer(value int) *int { return &value }

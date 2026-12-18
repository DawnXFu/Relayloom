package mihomo

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

const fixtureUUID = "04e21f9e-b9c9-4b1b-a2fe-2ad8cf996305"

var direct = resources.Ref{Kind: "builtin", ID: "DIRECT"}
var reject = resources.Ref{Kind: "builtin", ID: "REJECT"}

func TestSelectedRoutingUpstreamMatchesGeneratedOrder(t *testing.T) {
	original := resources.Ref{Kind: "group", ID: "source-group"}
	snapshot := resources.ImportedRoutingSnapshot{
		Rules: []resources.RoutingRule{
			{ID: "upstream-rule", RuleSetIDs: []string{"upstream-set"}, Outbound: original},
			{ID: "final", Final: true, Outbound: reject},
		},
	}
	policy := resources.RoutingPolicy{
		ID: "policy", Mode: resources.RoutingOverlay,
		Origin:            &resources.PolicyOrigin{SourceConfigID: "B"},
		LocalRules:        []resources.RoutingRule{{ID: "local-rule", RuleSetIDs: []string{"local-set"}, Outbound: reject}},
		SubscriptionRules: resources.ProjectImportedRouting(snapshot, []resources.RoutingOutboundMapping{{Source: original, Target: direct}}),
	}
	preview, err := policy.EffectiveRules()
	if err != nil {
		t.Fatal(err)
	}
	sets := map[string]resources.RuleSet{
		"local-set":    {ID: "local-set", SourceKind: "manual", Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "local.example"}}},
		"upstream-set": {ID: "upstream-set", SourceKind: "manual", Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "upstream.example"}}},
	}
	full, issues := generation.ResolvePolicies(
		resources.Configuration{RoutingPolicyRef: policy.ID}, &policy, nil, sets,
		generation.Snapshot{Target: resources.Target{ID: "test", Format: "mihomo"}},
		resources.Scope{}, resources.WorkspaceCatalog{},
	)
	if len(issues) != 0 {
		t.Fatalf("resolve failed: %+v", issues)
	}
	if len(full.Routes) != len(preview) {
		t.Fatalf("expected %d generated routes, got %d", len(preview), len(full.Routes))
	}
	for i, rule := range preview {
		if full.Routes[i].ID != rule.ID || full.Routes[i].Outbound != rule.Outbound || full.Routes[i].Final != rule.Final {
			t.Fatalf("route %d disagrees with preview: %+v / %+v", i, full.Routes[i], rule)
		}
	}
	doc := decodeMihomo(t, full)
	want := []any{"DOMAIN-SUFFIX,local.example,REJECT", "DOMAIN-SUFFIX,upstream.example,DIRECT", "MATCH,REJECT"}
	if !reflect.DeepEqual(doc["rules"], want) {
		t.Fatalf("generated rules = %v, want %v", doc["rules"], want)
	}
}

func mihomoFixture() generation.FullSnapshot {
	return generation.FullSnapshot{
		Snapshot: generation.Snapshot{Target: resources.Target{ID: "test", Format: "mihomo"}},
		Routes:   []generation.Route{{ID: "final", Outbound: reject, Final: true}},
	}
}

func decodeMihomo(t *testing.T, snapshot generation.FullSnapshot) map[string]any {
	t.Helper()
	payload, issues, err := Compile(snapshot)
	if err != nil || len(issues) != 0 {
		t.Fatalf("compile failed: %v %v", issues, err)
	}
	var result map[string]any
	if err := yaml.Unmarshal(payload, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func wantMihomoIssue(t *testing.T, snapshot generation.FullSnapshot, code string) {
	t.Helper()
	if data, issues, err := Compile(snapshot); len(data) != 0 || err != nil || !slices.ContainsFunc(issues, func(i generation.Diagnostic) bool { return i.Code == code }) {
		t.Fatalf("expected %s with no artifact, got %v %v", code, issues, err)
	}
}

func TestMihomoProtocols(t *testing.T) {
	cases := []struct {
		name       string
		connection source.Connection
		fields     map[string]any
	}{
		{"ss", source.Connection{Protocol: "ss", Cipher: "aes-128-gcm", UDP: new(true)}, map[string]any{"cipher": "aes-128-gcm", "password": fixtureUUID, "udp": true}},
		{"vless tls", source.Connection{Protocol: "vless", TLS: &source.TLS{ServerName: "edge.example", Fingerprint: "chrome", ALPN: []string{"h2", "http/1.1"}, Insecure: true}, Transport: source.Transport{Kind: "tcp"}, Flow: "xtls-rprx-vision"}, map[string]any{"uuid": fixtureUUID, "tls": true, "flow": "xtls-rprx-vision", "servername": "edge.example", "client-fingerprint": "chrome", "skip-cert-verify": true, "alpn": []any{"h2", "http/1.1"}}},
		{"vless ws", source.Connection{Protocol: "vless", TLS: &source.TLS{}, Transport: source.Transport{Kind: "ws", Path: "/v?x=1", Host: "ws.example"}}, map[string]any{"network": "ws", "ws-opts": map[string]any{"path": "/v?x=1", "headers": map[string]any{"Host": "ws.example"}}}},
		{"vless grpc", source.Connection{Protocol: "vless", TLS: &source.TLS{}, Transport: source.Transport{Kind: "grpc", ServiceName: "fixture"}}, map[string]any{"network": "grpc", "grpc-opts": map[string]any{"grpc-service-name": "fixture"}}},
		{"vless reality", source.Connection{Protocol: "vless", TLS: fixtureReality(), Transport: source.Transport{Kind: "tcp"}, Flow: "xtls-rprx-vision"}, map[string]any{"reality-opts": map[string]any{"public-key": strings.Repeat("A", 43), "short-id": "abcd"}, "client-fingerprint": "chrome"}},
		{"vless reality grpc", source.Connection{Protocol: "vless", TLS: fixtureReality(), Transport: source.Transport{Kind: "grpc", ServiceName: "fixture"}}, map[string]any{"network": "grpc", "reality-opts": map[string]any{"public-key": strings.Repeat("A", 43), "short-id": "abcd"}}},
		{"trojan", source.Connection{Protocol: "trojan", TLS: &source.TLS{ServerName: "edge.example", Insecure: true, ALPN: []string{"h2"}}, Transport: source.Transport{Kind: "tcp"}}, map[string]any{"sni": "edge.example", "skip-cert-verify": true, "alpn": []any{"h2"}, "password": fixtureUUID}},
		{"hysteria2", source.Connection{Protocol: "hysteria2", TLS: &source.TLS{ServerName: "edge.example", Insecure: true}, Obfs: "salamander", ObfsSecret: "synthetic"}, map[string]any{"sni": "edge.example", "skip-cert-verify": true, "obfs": "salamander", "obfs-password": "synthetic", "password": fixtureUUID}},
		{"anytls", source.Connection{Protocol: "anytls", TLS: &source.TLS{ServerName: "edge.example", Fingerprint: "chrome", ALPN: []string{"h2"}, Insecure: true}, UDP: new(true)}, map[string]any{"sni": "edge.example", "client-fingerprint": "chrome", "skip-cert-verify": true, "alpn": []any{"h2"}, "password": fixtureUUID, "udp": true}},
		{"anytls idle", source.Connection{Protocol: "anytls", TLS: &source.TLS{}, IdleSessionCheckInterval: intPointer(30), IdleSessionTimeout: intPointer(60), MinIdleSession: intPointer(2)}, map[string]any{"idle-session-check-interval": 30, "idle-session-timeout": 60, "min-idle-session": 2}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.connection
			c.Server, c.Port, c.Credential = "2001:db8::1", 443, fixtureUUID
			snapshot := mihomoFixture()
			snapshot.Nodes = []generation.Selection{{NodeID: "n,\"\nMATCH", Definition: generation.Definition{ID: "d", Name: "DIRECT", Connection: c}}}
			snapshot.Routes[0].Outbound = resources.Ref{Kind: "node", ID: snapshot.Nodes[0].NodeID}
			config := decodeMihomo(t, snapshot)
			proxy := config["proxies"].([]any)[0].(map[string]any)
			if proxy["server"] != c.Server || proxy["port"] != int(c.Port) || proxy["type"] != c.Protocol {
				t.Fatal("proxy endpoint changed")
			}
			tag := proxy["name"].(string)
			if tag == "" || tag == "DIRECT" || strings.ContainsAny(tag, ",\n\"") || config["rules"].([]any)[0] != "MATCH,"+tag {
				t.Fatal("unsafe or inconsistent proxy identity")
			}
			for field, expected := range tc.fields {
				if !reflect.DeepEqual(proxy[field], expected) {
					t.Errorf("field %s: got %v, want %v", field, proxy[field], expected)
				}
			}
		})
	}
}

func fixtureReality() *source.TLS {
	return &source.TLS{ServerName: "edge.example", Fingerprint: "chrome", Reality: &source.Reality{PublicKey: strings.Repeat("A", 43), ShortID: "abcd"}}
}

func TestMihomoRejectsFieldsItCannotPreserve(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*source.Connection)
	}{
		{"spiderX", func(c *source.Connection) { c.TLS.Reality.SpiderX = "/custom" }},
		{"Reality WS", func(c *source.Connection) { c.Flow = ""; c.Transport = source.Transport{Kind: "ws", Path: "/v"} }},
		{"transport stray field", func(c *source.Connection) { c.Transport.Host = "ignored.example" }},
		{"invalid flow", func(c *source.Connection) { c.Flow = "something-else" }},
		{"unrepresentable Reality ALPN", func(c *source.Connection) { c.TLS.ALPN = []string{"custom"} }},
		{"ignored credential field", func(c *source.Connection) { c.Cipher = "aes-128-gcm" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := source.Connection{Protocol: "vless", Server: "127.0.0.1", Port: 443, Credential: fixtureUUID, TLS: fixtureReality(), Transport: source.Transport{Kind: "tcp"}, Flow: "xtls-rprx-vision"}
			tc.change(&c)
			if Compatible(c) {
				t.Fatal("incompatible connection selected")
			}
			s := mihomoFixture()
			s.Nodes = []generation.Selection{{NodeID: "n", Definition: generation.Definition{ID: "d", Connection: c}}}
			wantMihomoIssue(t, s, "TARGET_INCOMPATIBLE")
		})
	}
}

func TestMihomoGroupsAndRouting(t *testing.T) {
	s := mihomoFixture()
	selected := resources.Ref{Kind: "group", ID: "manual"}
	s.Groups = []resources.Group{
		{ID: "fixed", Mode: "fixed", Members: []resources.Ref{reject, selected}, Selected: &selected},
		{ID: "manual", Mode: "select", Members: []resources.Ref{reject, {Kind: "group", ID: "auto"}, direct}},
		{ID: "auto", Mode: "urltest", Members: []resources.Ref{direct}},
	}
	provider := resources.RuleSet{ID: "provider", Remote: &resources.RemoteRule{URL: "http://127.0.0.1:8765/rules", Format: "mihomo_yaml", MatchKind: "mixed"}}
	s.Routes = append([]generation.Route{
		{ID: "route1", Outbound: direct, Conditions: append(generation.InlineConditions(
			resources.RuleAtom{Kind: "domain", Value: "one.example"},
			resources.RuleAtom{Kind: "suffix", Value: "example"},
			resources.RuleAtom{Kind: "keyword", Value: "key"},
			resources.RuleAtom{Kind: "cidr", Value: "192.0.2.0/24"},
			resources.RuleAtom{Kind: "cidr", Value: "2001:db8::/32"},
		), generation.RemoteCondition(provider))},
		{ID: "route2", Outbound: selected, Conditions: generation.InlineConditions(resources.RuleAtom{Kind: "domain", Value: "two.example"})},
	}, s.Routes...)
	config := decodeMihomo(t, s)
	if !reflect.DeepEqual(config["rules"], []any{"DOMAIN,one.example,DIRECT", "DOMAIN-SUFFIX,example,DIRECT", "DOMAIN-KEYWORD,key,DIRECT", "IP-CIDR,192.0.2.0/24,DIRECT,no-resolve", "IP-CIDR6,2001:db8::/32,DIRECT,no-resolve", "RULE-SET,rule-provider,DIRECT,no-resolve", "DOMAIN,two.example,group-manual", "MATCH,REJECT"}) {
		t.Fatalf("route order or matching changed: %v", config["rules"])
	}
	if _, exists := config["dns"]; exists {
		t.Fatal("native default overridden")
	}
	providers := config["rule-providers"].(map[string]any)
	if providers["rule-provider"].(map[string]any)["proxy"] != "DIRECT" {
		t.Fatal("provider has no independent download path")
	}
	groups := config["proxy-groups"].([]any)
	fixed := groups[0].(map[string]any)
	manual := groups[1].(map[string]any)
	auto := groups[2].(map[string]any)
	if !reflect.DeepEqual(fixed["proxies"], []any{"group-manual"}) || !reflect.DeepEqual(manual["proxies"], []any{"REJECT", "group-auto", "DIRECT"}) ||
		auto["type"] != "url-test" || auto["url"] == nil || auto["interval"] == nil || auto["tolerance"] == nil {
		t.Fatalf("group semantics changed: %v", groups)
	}
	s.Groups[0].Selected = nil
	wantMihomoIssue(t, s, "AMBIGUOUS_FIXED_MEMBER")
	s.Groups[0].Selected = &selected
	s.Groups[2].Members = nil
	wantMihomoIssue(t, s, "EMPTY_GROUP")
	s.Groups[2].Members = []resources.Ref{{Kind: "source", ID: "empty"}}
	wantMihomoIssue(t, s, "EMPTY_SOURCE")
}

func TestMihomoDNS(t *testing.T) {
	s := mihomoFixture()
	s.Resolvers = []generation.Resolver{
		{DNSResolver: resources.DNSResolver{ID: "root", Protocol: "udp", Address: "127.0.0.1:5300"}, Outbound: direct},
		{DNSResolver: resources.DNSResolver{ID: "tcp", Protocol: "tcp", Address: "[::1]:5301"}, Outbound: direct},
		{DNSResolver: resources.DNSResolver{ID: "tls", Protocol: "tls", Address: "127.0.0.1:853"}, Outbound: direct},
		{DNSResolver: resources.DNSResolver{ID: "web", Protocol: "https", Address: "doh.example/dns-query", BootstrapID: "root"}, Outbound: direct},
	}
	s.DefaultResolverID = "web"
	s.DNSMatches = []generation.DNSMatch{
		{ResolverID: "tcp", Conditions: generation.InlineConditions(resources.RuleAtom{Kind: "domain", Value: "example"})},
		{ResolverID: "tls", Conditions: generation.InlineConditions(resources.RuleAtom{Kind: "suffix", Value: "example"})},
		{ResolverID: "root", Conditions: generation.InlineConditions(resources.RuleAtom{Kind: "suffix", Value: "other.example.net"})},
	}
	config := decodeMihomo(t, s)["dns"].(map[string]any)
	if !reflect.DeepEqual(config["nameserver"], []any{"https://doh.example/dns-query#DIRECT"}) ||
		!reflect.DeepEqual(config["default-nameserver"], []any{"udp://127.0.0.1:5300#DIRECT"}) {
		t.Fatal("wrong resolver or bootstrap")
	}
	policy := config["nameserver-policy"].(map[string]any)
	for name, server := range map[string]string{"example": "tcp://[::1]:5301#DIRECT", ".example": "tls://127.0.0.1:853#DIRECT", "+.other.example.net": "udp://127.0.0.1:5300#DIRECT"} {
		if policy[name] != server {
			t.Errorf("wrong DNS matching for %s: %v", name, policy)
		}
	}
	s.DNSMatches[0], s.DNSMatches[1] = s.DNSMatches[1], s.DNSMatches[0]
	wantMihomoIssue(t, s, "DNS_MATCH_ORDER_INCOMPATIBLE")
	s.DNSMatches = nil
	s.Resolvers[0].BootstrapID = "web"
	wantMihomoIssue(t, s, "DNS_BOOTSTRAP_CYCLE")
	s.Routes = append([]generation.Route{{ID: "remote", Outbound: direct, Conditions: []generation.RouteCondition{
		generation.RemoteCondition(resources.RuleSet{ID: "provider", Remote: &resources.RemoteRule{URL: "https://rules.example/file", Format: "mihomo_text", MatchKind: "domain"}}),
	}}}, s.Routes...)
	wantMihomoIssue(t, s, "REMOTE_RULE_BOOTSTRAP_CYCLE")
	s.Resolvers[0].BootstrapID = ""
	s.Routes[0].Conditions[0].Set.Remote.Format = "singbox_source"
	wantMihomoIssue(t, s, "REMOTE_RULE_INCOMPATIBLE")
}

func TestMihomoRejectsBootstrapThatWouldUseProxyDNS(t *testing.T) {
	s := mihomoFixture()
	proxy := resources.Ref{Kind: "node", ID: "hop"}
	s.Nodes = []generation.Selection{{NodeID: proxy.ID, Definition: generation.Definition{Connection: source.Connection{
		Protocol: "ss", Server: "127.0.0.1", Port: 443, Cipher: "aes-128-gcm", Credential: "fixture", UDP: new(true),
	}}}}
	s.Resolvers = []generation.Resolver{
		{DNSResolver: resources.DNSResolver{ID: "root", Protocol: "udp", Address: "127.0.0.1"}, Outbound: direct},
		{DNSResolver: resources.DNSResolver{ID: "web", Protocol: "https", Address: "dns.example/query", BootstrapID: "root"}, Outbound: proxy},
	}
	s.DefaultResolverID = "web"
	wantMihomoIssue(t, s, "TARGET_DNS_BOOTSTRAP_INCOMPATIBLE")
	s.Resolvers[1].Outbound = reject
	wantMihomoIssue(t, s, "TARGET_DNS_INCOMPATIBLE")
}

func TestMihomoGuardsUDPAndRemoteDownload(t *testing.T) {
	s := mihomoFixture()
	proxy := resources.Ref{Kind: "node", ID: "tcp"}
	s.Nodes = []generation.Selection{{NodeID: proxy.ID, Definition: generation.Definition{Connection: source.Connection{
		Protocol: "ss", Server: "127.0.0.1", Port: 443, Cipher: "aes-128-gcm", Credential: "fixture", UDP: new(false),
	}}}}
	s.Routes = []generation.Route{
		{ID: "one", Outbound: proxy, Conditions: generation.InlineConditions(resources.RuleAtom{Kind: "domain", Value: "One.Example"})},
		{ID: "final", Outbound: direct, Final: true},
	}
	config := decodeMihomo(t, s)
	if !reflect.DeepEqual(config["rules"], []any{"DOMAIN,one.example,node-tcp", "DOMAIN,one.example,REJECT", "MATCH,DIRECT"}) {
		t.Fatal("UDP could escape its first matching classification")
	}
	s.Routes[0].Outbound = reject
	s.Routes[0].Conditions = append(s.Routes[0].Conditions, generation.RemoteCondition(resources.RuleSet{
		ID: "remote", Remote: &resources.RemoteRule{URL: "http://127.0.0.1/rules", Format: "mihomo_text", MatchKind: "domain"},
	}))
	// With a dialable final outbound (DIRECT), a remote set on a REJECT route
	// falls back to that dialable outbound for downloading the rule payload.
	if _, issues, err := Compile(s); err != nil || len(issues) != 0 {
		t.Fatalf("expected reject-routed remote set to fall back to dialable final outbound, got err=%v issues=%+v", err, issues)
	}
	// When no route in the configuration is dialable at all, downloading is impossible.
	for i := range s.Routes {
		s.Routes[i].Outbound = reject
	}
	wantMihomoIssue(t, s, "REMOTE_RULE_DOWNLOAD_OUTBOUND_REQUIRED")
}

func intPointer(value int) *int { return &value }

func TestMihomoReadableSanitizedAndDeduplicatedNames(t *testing.T) {
	c := source.Connection{Protocol: "trojan", Server: "2001:db8::1", Port: 443, Credential: fixtureUUID, UDP: new(true), TLS: &source.TLS{ServerName: "edge.example"}, Transport: source.Transport{Kind: "tcp"}}
	s := mihomoFixture()
	s.Nodes = []generation.Selection{
		{NodeID: "n1", Definition: generation.Definition{ID: "d1", Name: "香港 01", Connection: c}},
		{NodeID: "n2", Definition: generation.Definition{ID: "d2", Name: "香港 01", Connection: c}},
		{NodeID: "n3", Definition: generation.Definition{ID: "d3", Name: "日本,02#test&x\nline", Connection: c}},
	}
	s.Groups = []resources.Group{
		{ID: "g1", Name: "自动选择", Mode: "urltest", Members: []resources.Ref{{Kind: "node", ID: "n1"}, {Kind: "node", ID: "n2"}, {Kind: "node", ID: "n3"}}},
	}
	s.Routes = []generation.Route{{ID: "final", Final: true, Outbound: resources.Ref{Kind: "group", ID: "g1"}}}
	config := decodeMihomo(t, s)
	groups := config["proxy-groups"].([]any)
	group := groups[0].(map[string]any)
	if group["name"] != "自动选择" {
		t.Fatalf("unexpected group name: %v", group["name"])
	}
	wantMembers := []any{"香港 01 (n1)", "香港 01 (n2)", "日本 02 test x line"}
	if !reflect.DeepEqual(group["proxies"], wantMembers) {
		t.Fatalf("unexpected group members: got %v, want %v", group["proxies"], wantMembers)
	}
	if !reflect.DeepEqual(config["rules"], []any{"MATCH,自动选择"}) {
		t.Fatalf("unexpected rules: %v", config["rules"])
	}
}

func TestMihomoSnifferAndDefaultUDPTakeover(t *testing.T) {
	t.Run("output-version", func(t *testing.T) {
		if got := (Compiler{}).Version(); got != 3 {
			t.Fatalf("Compiler.Version() = %d, want 3 to republish stored Mihomo artifacts", got)
		}
	})
	unspecifiedCases := []struct {
		name       string
		connection source.Connection
		expectUDP  bool
	}{
		{"ss", source.Connection{Protocol: "ss", Cipher: "aes-128-gcm"}, true},
		{"vless", source.Connection{Protocol: "vless", TLS: &source.TLS{ServerName: "edge.example"}, Transport: source.Transport{Kind: "tcp"}}, true},
		{"trojan", source.Connection{Protocol: "trojan", TLS: &source.TLS{ServerName: "edge.example"}, Transport: source.Transport{Kind: "tcp"}}, true},
		{"anytls", source.Connection{Protocol: "anytls", TLS: &source.TLS{ServerName: "edge.example"}}, true},
		{"hysteria2", source.Connection{Protocol: "hysteria2", TLS: &source.TLS{ServerName: "edge.example"}}, false},
	}
	for _, tc := range unspecifiedCases {
		t.Run("default-udp/"+tc.name, func(t *testing.T) {
			c := tc.connection
			c.Server, c.Port, c.Credential = "127.0.0.1", 443, fixtureUUID
			node := resources.Ref{Kind: "node", ID: "n1"}
			s := mihomoFixture()
			s.Nodes = []generation.Selection{{NodeID: node.ID, Definition: generation.Definition{ID: "d1", Name: "Edge", Connection: c}}}
			s.Routes = []generation.Route{
				{ID: "r1", Outbound: node, Conditions: generation.InlineConditions(resources.RuleAtom{Kind: "domain", Value: "claude.ai"})},
				{ID: "final", Outbound: node, Final: true},
			}
			s.Resolvers = []generation.Resolver{
				{DNSResolver: resources.DNSResolver{ID: "dns1", Protocol: "udp", Address: "1.1.1.1:53"}, Outbound: node},
			}
			s.DefaultResolverID = "dns1"
			config := decodeMihomo(t, s)
			p := config["proxies"].([]any)[0].(map[string]any)
			if tc.expectUDP {
				if p["udp"] != true {
					t.Fatalf("%s proxy omitted udp: true: %v", tc.name, p)
				}
			} else if _, exists := p["udp"]; exists {
				t.Fatalf("hysteria2 should not emit explicit udp field: %v", p)
			}
			wantRules := []any{"DOMAIN,claude.ai,Edge", "MATCH,Edge"}
			if !reflect.DeepEqual(config["rules"], wantRules) {
				t.Fatalf("unexpected rules for UDP-enabled %s: got %v, want %v", tc.name, config["rules"], wantRules)
			}
			wantSniffer := map[string]any{
				"enable":               true,
				"force-dns-mapping":    true,
				"parse-pure-ip":        true,
				"override-destination": true,
				"sniff": map[string]any{
					"HTTP": map[string]any{
						"ports":                []any{80, "8080-8880"},
						"override-destination": true,
					},
					"TLS": map[string]any{
						"ports": []any{443, 8443},
					},
					"QUIC": map[string]any{
						"ports": []any{443, 8443},
					},
				},
				"skip-domain": []any{"+.local"},
			}
			if !reflect.DeepEqual(config["sniffer"], wantSniffer) {
				t.Fatalf("sniffer mismatch:\ngot:  %#v\nwant: %#v", config["sniffer"], wantSniffer)
			}
		})
	}

	t.Run("explicit-udp-false-guards-anytls-from-direct-leak", func(t *testing.T) {
		node := resources.Ref{Kind: "node", ID: "n1"}
		s := mihomoFixture()
		s.Nodes = []generation.Selection{{NodeID: node.ID, Definition: generation.Definition{ID: "d1", Name: "NoUDP", Connection: source.Connection{
			Protocol: "anytls", Server: "127.0.0.1", Port: 443, Credential: fixtureUUID, TLS: &source.TLS{ServerName: "edge.example"}, UDP: new(false),
		}}}}
		s.Routes = []generation.Route{
			{ID: "r1", Outbound: node, Conditions: generation.InlineConditions(resources.RuleAtom{Kind: "domain", Value: "claude.ai"})},
			{ID: "final", Outbound: node, Final: true},
		}
		config := decodeMihomo(t, s)
		p := config["proxies"].([]any)[0].(map[string]any)
		if p["udp"] != false {
			t.Fatalf("explicit udp: false was lost: %v", p)
		}
		wantRules := []any{"DOMAIN,claude.ai,NoUDP", "DOMAIN,claude.ai,REJECT", "MATCH,NoUDP", "MATCH,REJECT"}
		if !reflect.DeepEqual(config["rules"], wantRules) {
			t.Fatalf("TCP-only anytls must guard both routes and MATCH: got %v, want %v", config["rules"], wantRules)
		}
		s.Resolvers = []generation.Resolver{
			{DNSResolver: resources.DNSResolver{ID: "dns1", Protocol: "udp", Address: "1.1.1.1:53"}, Outbound: node},
		}
		s.DefaultResolverID = "dns1"
		wantMihomoIssue(t, s, "TARGET_DNS_INCOMPATIBLE")
	})

	t.Run("mixed-group-guards-when-any-member-disables-udp", func(t *testing.T) {
		udpNode := resources.Ref{Kind: "node", ID: "n-udp"}
		tcpNode := resources.Ref{Kind: "node", ID: "n-tcp"}
		group := resources.Ref{Kind: "group", ID: "g-mix"}
		s := mihomoFixture()
		s.Nodes = []generation.Selection{
			{NodeID: udpNode.ID, Definition: generation.Definition{ID: "d1", Name: "AutoUDP", Connection: source.Connection{
				Protocol: "anytls", Server: "127.0.0.1", Port: 443, Credential: fixtureUUID, TLS: &source.TLS{ServerName: "edge.example"},
			}}},
			{NodeID: tcpNode.ID, Definition: generation.Definition{ID: "d2", Name: "NoUDP", Connection: source.Connection{
				Protocol: "anytls", Server: "127.0.0.2", Port: 443, Credential: fixtureUUID, TLS: &source.TLS{ServerName: "edge.example"}, UDP: new(false),
			}}},
		}
		s.Groups = []resources.Group{{ID: group.ID, Name: "Mixed", Mode: "select", Members: []resources.Ref{udpNode, tcpNode}}}
		s.Routes = []generation.Route{
			{ID: "r1", Outbound: group, Conditions: generation.InlineConditions(resources.RuleAtom{Kind: "domain", Value: "claude.ai"})},
			{ID: "final", Outbound: direct, Final: true},
		}
		config := decodeMihomo(t, s)
		wantRules := []any{"DOMAIN,claude.ai,Mixed", "DOMAIN,claude.ai,REJECT", "MATCH,DIRECT"}
		if !reflect.DeepEqual(config["rules"], wantRules) {
			t.Fatalf("mixed group with one udp:false member must guard UDP: got %v, want %v", config["rules"], wantRules)
		}
	})
}

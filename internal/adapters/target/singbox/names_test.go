package singbox

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

func TestSingboxReadableTagsStayConsistentAcrossReferences(t *testing.T) {
	s := singFixture()
	c := source.Connection{Protocol: "ss", Server: "127.0.0.1", Port: 443, Cipher: "aes-128-gcm", Credential: "fixture", UDP: new(true)}
	n1 := resources.Ref{Kind: "node", ID: "n1"}
	n2 := resources.Ref{Kind: "node", ID: "n2"}
	group := resources.Ref{Kind: "group", ID: "g1"}
	s.Nodes = []generation.Selection{
		{NodeID: n1.ID, Definition: generation.Definition{ID: "d1", Name: "香港 01", Connection: c}},
		{NodeID: n2.ID, Definition: generation.Definition{ID: "d2", Name: "香港 01", Connection: c}},
	}
	s.Groups = []resources.Group{{ID: group.ID, Name: "自动选择", Mode: "select", Members: []resources.Ref{n1, n2, direct}}}
	setA := resources.RuleSet{ID: "ads-a", Name: "广告", Remote: &resources.RemoteRule{
		URL: "http://rules.example/a", Format: "singbox_source", MatchKind: "domain",
	}}
	setB := resources.RuleSet{ID: "ads-b", Name: "广告", Remote: &resources.RemoteRule{
		URL: "http://rules.example/b", Format: "singbox_source", MatchKind: "domain",
	}}
	geo := resources.RuleSet{ID: "geo", Name: "国内", Geo: &resources.GeoRule{Kind: "geosite", Code: "cn"}}
	s.Routes = []generation.Route{
		{ID: "r", Outbound: direct, Remote: []resources.RuleSet{setA, setB}, Geo: []resources.RuleSet{geo}},
		{ID: "final", Outbound: group, Final: true},
	}
	s.Geo = generation.DefaultGeoSettings()
	s.Resolvers = []generation.Resolver{
		{DNSResolver: resources.DNSResolver{ID: "root", Name: "解析", Protocol: "udp", Address: "127.0.0.1:5300"}, Outbound: direct},
		{DNSResolver: resources.DNSResolver{ID: "web", Name: "解析", Protocol: "https", Address: "resolver.example:8543/dns-query", BootstrapID: "root"}, Outbound: direct},
	}
	s.DefaultResolverID = "web"
	s.DNSMatches = []generation.DNSMatch{{ResolverID: "web", Remote: []resources.RuleSet{setA}}}

	cfg := decodeSingbox(t, s)
	outbounds := map[string]map[string]any{}
	for _, item := range cfg["outbounds"].([]any) {
		outbound := item.(map[string]any)
		outbounds[outbound["tag"].(string)] = outbound
	}
	for _, tag := range []string{"香港 01 (n1)", "香港 01 (n2)", "自动选择"} {
		if _, exists := outbounds[tag]; !exists {
			t.Fatalf("readable outbound tag %q missing: %v", tag, outbounds)
		}
	}
	if !reflect.DeepEqual(outbounds["自动选择"]["outbounds"], []any{"香港 01 (n1)", "香港 01 (n2)", "DIRECT"}) {
		t.Fatalf("group members did not use outbound tags: %v", outbounds["自动选择"])
	}
	route := cfg["route"].(map[string]any)
	if route["final"] != "自动选择" {
		t.Fatalf("final route lost readable tag: %v", route["final"])
	}
	sets := map[string]map[string]any{}
	for _, item := range route["rule_set"].([]any) {
		set := item.(map[string]any)
		sets[set["tag"].(string)] = set
	}
	wantSets := []string{"广告 (ads-a)", "广告 (ads-b)", "国内"}
	for _, tag := range wantSets {
		if _, exists := sets[tag]; !exists {
			t.Fatalf("rule set tag %q missing: %v", tag, sets)
		}
	}
	var ruleSets []any
	for _, item := range route["rules"].([]any) {
		rule := item.(map[string]any)
		if values, ok := rule["rule_set"].([]any); ok {
			ruleSets = append(ruleSets, values...)
		}
	}
	for _, tag := range []string{"广告 (ads-a)", "广告 (ads-b)", "国内"} {
		if !slices.ContainsFunc(ruleSets, func(value any) bool { return value == tag }) {
			t.Fatalf("route reference to %q missing: %v", tag, ruleSets)
		}
	}
	if sets["广告 (ads-a)"]["http_client"].(map[string]any)["domain_resolver"] != "解析 (web)" {
		t.Fatalf("remote download client did not use the resolver tag: %v", sets["广告 (ads-a)"])
	}

	dns := cfg["dns"].(map[string]any)
	servers := map[string]map[string]any{}
	for _, item := range dns["servers"].([]any) {
		server := item.(map[string]any)
		servers[server["tag"].(string)] = server
	}
	if servers["解析 (web)"]["domain_resolver"] != "解析 (root)" || dns["final"] != "解析 (web)" {
		t.Fatalf("DNS bootstrap or final tag changed: %v", dns)
	}
	if route["default_domain_resolver"] != "解析 (root)" {
		t.Fatalf("node default resolver tag changed: %v", route["default_domain_resolver"])
	}
	dnsRules := dns["rules"].([]any)
	if len(dnsRules) != 1 || dnsRules[0].(map[string]any)["server"] != "解析 (web)" ||
		!reflect.DeepEqual(dnsRules[0].(map[string]any)["rule_set"], []any{"广告 (ads-a)"}) {
		t.Fatalf("DNS rule references changed: %v", dnsRules)
	}

	cachePath := cfg["experimental"].(map[string]any)["cache_file"].(map[string]any)["path"].(string)
	if !strings.Contains(cachePath, generation.StableTag("relayloom-rules", s.Target.ID)) {
		t.Fatalf("cache DB is not isolated by target: %q", cachePath)
	}
	s.Target.ID = "another-target"
	other := decodeSingbox(t, s)["experimental"].(map[string]any)["cache_file"].(map[string]any)["path"].(string)
	if other == cachePath {
		t.Fatalf("two targets share one rule-set cache: %q", cachePath)
	}

	// Reordering rule sets must not reallocate tags.
	s.Target.ID = "target"
	reordered := slices.Clone(s.Routes)
	reordered[0].Remote = []resources.RuleSet{setB, setA}
	s.Routes = reordered
	again := map[string]bool{}
	for _, item := range decodeSingbox(t, s)["route"].(map[string]any)["rule_set"].([]any) {
		again[item.(map[string]any)["tag"].(string)] = true
	}
	for _, tag := range wantSets {
		if !again[tag] {
			t.Fatalf("tag %q changed when rule-set order changed: %v", tag, again)
		}
	}
}

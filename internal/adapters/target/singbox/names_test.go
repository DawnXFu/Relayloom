package singbox

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"relayloom/internal/adapters/target/shared"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

// providerTag mirrors the identity suffix every sing-box rule-set tag carries.
func providerTag(name, id string) string { return name + " (" + shared.IdentitySuffix(id) + ")" }

// TestSingboxProviderTagsIsolateCacheIdentity treats a rule-set tag as the
// cache key it is: a human name reused by another object, a rename, or the
// historical rule-<id> fallback must never address the previous object's
// cached bytes, while the cache DB stays scoped to this target.
func TestSingboxProviderTagsIsolateCacheIdentity(t *testing.T) {
	s := singFixture()
	provider := func(id, name string) resources.RuleSet {
		return resources.RuleSet{ID: id, Name: name, Remote: &resources.RemoteRule{
			URL: "http://127.0.0.1:8765/rules", Format: "singbox_source", MatchKind: "domain",
		}}
	}
	state := func(set resources.RuleSet) (tag, cachePath string) {
		t.Helper()
		s.Routes = []generation.Route{
			{ID: "r", Outbound: direct, Conditions: []generation.RouteCondition{generation.RemoteCondition(set)}},
			{ID: "final", Outbound: direct, Final: true},
		}
		cfg := decodeSingbox(t, s)
		sets := cfg["route"].(map[string]any)["rule_set"].([]any)
		if len(sets) != 1 {
			t.Fatalf("rule sets: %v", sets)
		}
		tag = sets[0].(map[string]any)["tag"].(string)
		cachePath = cfg["experimental"].(map[string]any)["cache_file"].(map[string]any)["path"].(string)
		return tag, cachePath
	}

	// Unicode stays in the human-readable body; distinct keys keep distinct
	// tags even when their names are identical.
	first, cache := state(provider("first", "共享规则"))
	if first != providerTag("共享规则", "first") || !strings.HasPrefix(first, "共享规则 (") {
		t.Fatalf("readable Unicode name is not the tag body: %q", first)
	}
	if first == "rule-first" {
		t.Fatal("historical fallback shape was reused")
	}

	// Replacing the resource with another object of the same name must move to
	// a new cache key instead of inheriting the old tag.
	replacement, replacementCache := state(provider("second", "共享规则"))
	if replacement == first || !strings.HasPrefix(replacement, "共享规则 (") {
		t.Fatal("a same-name replacement reused the previous object's cache key")
	}
	if replacementCache != cache {
		t.Fatalf("cache DB is not scoped to the target: %q vs %q", cache, replacementCache)
	}

	// Renaming the same identity also changes the tag; old cached bytes stay
	// under the old key and are never read by the renamed resource.
	renamed, renamedCache := state(provider("second", "共享规则 改名"))
	if renamed == replacement {
		t.Fatal("rename reused the previous cache key")
	}
	if renamedCache != cache {
		t.Fatalf("rename moved the cache DB: %q vs %q", cache, renamedCache)
	}

	// An unnamed set used to fall back to rule-<id>; the identity marker keeps
	// that legacy key unavailable to the new object.
	unnamed, _ := state(provider("legacy", ""))
	if unnamed == "rule-legacy" || unnamed == "ruleset-legacy" ||
		unnamed != providerTag("ruleset-legacy", "legacy") {
		t.Fatalf("legacy fallback tag was reused: %q", unnamed)
	}
}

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
		{ID: "r", Outbound: direct, Conditions: []generation.RouteCondition{
			generation.RemoteCondition(setA), generation.RemoteCondition(setB), generation.GeoCondition(geo),
		}},
		{ID: "final", Outbound: group, Final: true},
	}
	s.Geo = generation.DefaultGeoSettings()
	s.Resolvers = []generation.Resolver{
		{DNSResolver: resources.DNSResolver{ID: "root", Name: "解析", Protocol: "udp", Address: "127.0.0.1:5300"}, Outbound: direct},
		{DNSResolver: resources.DNSResolver{ID: "web", Name: "解析", Protocol: "https", Address: "resolver.example:8543/dns-query", BootstrapID: "root"}, Outbound: direct},
	}
	s.DefaultResolverID = "web"
	s.DNSMatches = []generation.DNSMatch{{ResolverID: "web", Conditions: []generation.RouteCondition{generation.RemoteCondition(setA)}}}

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
	wantSets := []string{providerTag("广告", "ads-a"), providerTag("广告", "ads-b"), providerTag("国内", "geo")}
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
	for _, tag := range wantSets {
		if !slices.ContainsFunc(ruleSets, func(value any) bool { return value == tag }) {
			t.Fatalf("route reference to %q missing: %v", tag, ruleSets)
		}
	}
	if sets[providerTag("广告", "ads-a")]["http_client"].(map[string]any)["domain_resolver"] != "解析 (web)" {
		t.Fatalf("remote download client did not use the resolver tag: %v", sets[providerTag("广告", "ads-a")])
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
		!reflect.DeepEqual(dnsRules[0].(map[string]any)["rule_set"], []any{providerTag("广告", "ads-a")}) {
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
	reordered[0].Conditions = []generation.RouteCondition{
		generation.RemoteCondition(setB), generation.RemoteCondition(setA), generation.GeoCondition(geo),
	}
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

package mihomo

import (
	"reflect"
	"slices"
	"testing"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
)

func TestMihomoReadableProviderNamesStayConsistent(t *testing.T) {
	s := mihomoFixture()
	refresh := 3600
	providerA := resources.RuleSet{ID: "ads-a", Name: "广告", RefreshSeconds: &refresh, Remote: &resources.RemoteRule{
		URL: "http://127.0.0.1:8765/a", Format: "mihomo_text", MatchKind: "domain",
	}}
	providerB := resources.RuleSet{ID: "ads-b", Name: "广告", Remote: &resources.RemoteRule{
		URL: "http://127.0.0.1:8765/b", Format: "mihomo_yaml", MatchKind: "ip",
	}}
	unnamed := resources.RuleSet{ID: "unnamed", Remote: &resources.RemoteRule{
		URL: "http://127.0.0.1:8765/c", Format: "mihomo_text", MatchKind: "domain",
	}}
	inlineLookalike := resources.RuleSet{ID: "kw", Name: "dns-keyword-1", Remote: &resources.RemoteRule{
		URL: "http://127.0.0.1:8765/d", Format: "mihomo_text", MatchKind: "domain",
	}}
	s.Routes = []generation.Route{
		{ID: "r", Outbound: direct, Conditions: []generation.RouteCondition{
			generation.RemoteCondition(providerA),
			generation.RemoteCondition(providerB),
			generation.RemoteCondition(unnamed),
			generation.RemoteCondition(inlineLookalike),
		}},
		{ID: "final", Outbound: direct, Final: true},
	}
	s.Resolvers = []generation.Resolver{
		{DNSResolver: resources.DNSResolver{ID: "root", Protocol: "udp", Address: "127.0.0.1:5300"}, Outbound: direct},
	}
	s.DefaultResolverID = "root"
	s.DNSMatches = []generation.DNSMatch{{
		ResolverID: "root",
		Conditions: append(
			generation.InlineConditions(resources.RuleAtom{Kind: "keyword", Value: "track"}),
			generation.RemoteCondition(providerA),
		),
	}}

	want := map[string]string{
		"ads-a":   "广告 (ads-a)",
		"ads-b":   "广告 (ads-b)",
		"unnamed": "rule-unnamed",
		"kw":      "dns-keyword-1 (kw)",
	}
	config := decodeMihomo(t, s)
	providers := config["rule-providers"].(map[string]any)
	for id, name := range want {
		if _, exists := providers[name]; !exists {
			t.Fatalf("provider %s missing readable tag %q: %v", id, name, providers)
		}
	}
	provider := providers["广告 (ads-a)"].(map[string]any)
	if provider["url"] != "http://127.0.0.1:8765/a" || provider["format"] != "text" ||
		provider["behavior"] != "domain" || provider["proxy"] != "DIRECT" || provider["interval"] != 3600 {
		t.Fatalf("provider fields changed: %v", provider)
	}
	if _, exists := providers["dns-keyword-0"]; !exists {
		t.Fatalf("inline DNS provider space was overwritten: %v", providers)
	}
	wantRules := []any{"RULE-SET,广告 (ads-a),DIRECT", "RULE-SET,广告 (ads-b),DIRECT,no-resolve", "RULE-SET,rule-unnamed,DIRECT", "RULE-SET,dns-keyword-1 (kw),DIRECT", "MATCH,DIRECT"}
	if !reflect.DeepEqual(config["rules"], wantRules) {
		t.Fatalf("route references did not use provider tags: %v", config["rules"])
	}
	policy := config["dns"].(map[string]any)["nameserver-policy"].(map[string]any)
	if policy["rule-set:广告 (ads-a)"] != "udp://127.0.0.1:5300#DIRECT" || policy["rule-set:dns-keyword-0"] != "udp://127.0.0.1:5300#DIRECT" {
		t.Fatalf("DNS rule-set references changed: %v", policy)
	}

	// Reordering routing references must not reallocate any name.
	reordered := slices.Clone(s.Routes)
	reordered[0].Conditions = []generation.RouteCondition{
		generation.RemoteCondition(inlineLookalike),
		generation.RemoteCondition(unnamed),
		generation.RemoteCondition(providerB),
		generation.RemoteCondition(providerA),
	}
	s.Routes = reordered
	again := decodeMihomo(t, s)["rule-providers"].(map[string]any)
	for name := range providers {
		if _, exists := again[name]; !exists {
			t.Fatalf("name %q changed when routing order changed: %v", name, again)
		}
	}
}

package generation_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"
	"relayloom/internal/adapters/target/mihomo"
	"relayloom/internal/adapters/target/singbox"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
)

func TestGamingPresetIncludesChunkHostOnBothTargets(t *testing.T) {
	const download = "category-game-platforms-download"
	const platform = "category-games"
	const chunk = "egs-cloudfront-chunks.epicgamescdn.com"
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	policy := &resources.RoutingPolicy{
		ID: "gaming", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{
			{ID: "downloads", RuleSetIDs: []string{download}, Outbound: direct},
			{ID: "services", RuleSetIDs: []string{platform}, Outbound: resources.Ref{Kind: "builtin", ID: "REJECT"}},
			{ID: "final", Final: true, Outbound: direct},
		},
	}
	for _, pack := range resources.BuiltinRulePacks() {
		sets := map[string]resources.RuleSet{}
		for _, item := range pack.RuleSets {
			if item.Category == "pack.group.games" {
				set := item.RuleSet()
				set.ID, set.Name, set.BuiltinKey = item.Key, item.Key, item.Key
				sets[item.Key] = set
			}
		}
		if len(sets) != 2 {
			t.Fatalf("%s: expected two shared gaming sets", pack.Pack.ID)
		}
		for _, format := range []string{"mihomo", "singbox"} {
			t.Run(pack.Pack.ID+"/"+format, func(t *testing.T) {
				snapshot := generation.Snapshot{Target: resources.Target{ID: "t", Format: format}}
				full, issues := generation.ResolvePolicies(resources.Configuration{RoutingPolicyRef: policy.ID},
					policy, nil, sets, snapshot, resources.Scope{}, resources.WorkspaceCatalog{})
				if len(issues) != 0 || len(full.Routes) != 3 || full.Routes[0].Outbound != direct {
					t.Fatalf("unexpected game routes: %v", issues)
				}
				full.Geo = generation.DefaultGeoSettings()
				compile := mihomo.Compile
				if format == "singbox" {
					compile = singbox.Compile
				}
				payload, issues, err := compile(full)
				if err != nil || len(issues) != 0 || bytes.Count(payload, []byte(chunk)) != 1 {
					t.Fatalf("expected one chunk host in compiled rules: %v %v", issues, err)
				}
			})
		}
	}
}

// orderedPolicy builds one replace policy whose saved rule-set order is
// remote -> inline -> geo -> (duplicate remote ignored) -> remote. The two
// targets must encode that same relative order, the inline set's own atom
// order, and exactly one occurrence of the first duplicate reference.
func orderedPolicyFixture(t *testing.T) (*resources.RoutingPolicy, map[string]resources.RuleSet) {
	t.Helper()
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	ruleSets := map[string]resources.RuleSet{
		"remote-first": {
			ID: "remote-first", Name: "通用",
			SourceKind: "remote",
			RemoteVariants: &resources.RemoteVariants{
				Mihomo:  &resources.RemoteRule{URL: "http://127.0.0.1:8765/first", Format: "mihomo_text", MatchKind: "domain"},
				Singbox: &resources.RemoteRule{URL: "http://127.0.0.1:8765/first", Format: "singbox_source", MatchKind: "domain"},
			},
		},
		"inline-lan": {
			ID: "inline-lan", Name: "内网", SourceKind: "manual",
			Atoms: []resources.RuleAtom{
				{Kind: "suffix", Value: "lan.example"},
				{Kind: "cidr", Value: "192.168.0.0/16"},
			},
		},
		"geo-cn": {
			ID: "geo-cn", Name: "国内", SourceKind: "geo",
			Geo: &resources.GeoRule{Kind: "geosite", Code: "cn"},
		},
		"remote-second": {
			ID: "remote-second", Name: "备用",
			SourceKind: "remote",
			RemoteVariants: &resources.RemoteVariants{
				Mihomo:  &resources.RemoteRule{URL: "http://127.0.0.1:8765/second", Format: "mihomo_text", MatchKind: "domain"},
				Singbox: &resources.RemoteRule{URL: "http://127.0.0.1:8765/second", Format: "singbox_source", MatchKind: "domain"},
			},
		},
	}
	policy := &resources.RoutingPolicy{
		ID: "rp-1", Name: "Ordered", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{
			{ID: "route", RuleSetIDs: []string{"remote-first", "inline-lan", "geo-cn", "remote-first", "remote-second"}, Outbound: direct},
			{ID: "final", Final: true, Outbound: direct},
		},
	}
	return policy, ruleSets
}

func resolveForTarget(t *testing.T, format string, policy *resources.RoutingPolicy, ruleSets map[string]resources.RuleSet) generation.FullSnapshot {
	t.Helper()
	full, issues := generation.ResolvePolicies(
		resources.Configuration{RoutingPolicyRef: policy.ID}, policy, nil, ruleSets,
		generation.Snapshot{Target: resources.Target{ID: "target", Format: format}},
		resources.Scope{}, resources.WorkspaceCatalog{},
	)
	if len(issues) != 0 {
		t.Fatalf("resolve %s failed: %+v", format, issues)
	}
	if len(full.Routes) != 2 || len(full.Routes[0].Conditions) != 5 {
		t.Fatalf("unexpected resolved conditions for %s: %+v", format, full.Routes)
	}
	wantKinds := []generation.RouteConditionKind{
		generation.ConditionRemote,
		generation.ConditionAtom,
		generation.ConditionAtom,
		generation.ConditionGeo,
		generation.ConditionRemote,
	}
	for i, condition := range full.Routes[0].Conditions {
		if condition.Kind != wantKinds[i] {
			t.Fatalf("%s condition %d kind = %s, want %s", format, i, condition.Kind, wantKinds[i])
		}
	}
	if full.Routes[0].Conditions[1].Atom.Value != "lan.example" || full.Routes[0].Conditions[2].Atom.Value != "192.168.0.0/16" {
		t.Fatalf("inline atom order changed: %+v", full.Routes[0].Conditions)
	}
	if full.Routes[0].Conditions[0].Set.ID != "remote-first" || full.Routes[0].Conditions[4].Set.ID != "remote-second" {
		t.Fatalf("the first duplicate reference must keep its first position: %+v", full.Routes[0].Conditions)
	}
	return full
}

func TestOrderedRoutingConditionsFeedBothTargets(t *testing.T) {
	policy, ruleSets := orderedPolicyFixture(t)

	mihomoFull := resolveForTarget(t, "mihomo", policy, ruleSets)
	mihomoFull.Geo = generation.DefaultGeoSettings()
	payload, issues, err := mihomo.Compile(mihomoFull)
	if err != nil || len(issues) != 0 {
		t.Fatalf("mihomo compile failed: %v %v", issues, err)
	}
	var mihomoDoc struct {
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal(payload, &mihomoDoc); err != nil {
		t.Fatal(err)
	}
	wantMihomo := []string{
		"RULE-SET,通用,DIRECT",
		"DOMAIN-SUFFIX,lan.example,DIRECT",
		"IP-CIDR,192.168.0.0/16,DIRECT,no-resolve",
		"GEOSITE,cn,DIRECT",
		"RULE-SET,备用,DIRECT",
		"MATCH,DIRECT",
	}
	if !reflect.DeepEqual(mihomoDoc.Rules, wantMihomo) {
		t.Fatalf("mihomo encoded a different order: %v", mihomoDoc.Rules)
	}

	singboxFull := resolveForTarget(t, "singbox", policy, ruleSets)
	singboxFull.Geo = generation.DefaultGeoSettings()
	payload, issues, err = singbox.Compile(singboxFull)
	if err != nil || len(issues) != 0 {
		t.Fatalf("sing-box compile failed: %v %v", issues, err)
	}
	var singboxDoc struct {
		Route struct {
			Rules []map[string]any `json:"rules"`
			Final string           `json:"final"`
		} `json:"route"`
	}
	if err := json.Unmarshal(payload, &singboxDoc); err != nil {
		t.Fatal(err)
	}
	rules := singboxDoc.Route.Rules
	if len(rules) != 6 || rules[0]["action"] != "sniff" {
		t.Fatalf("unexpected sing-box rule skeleton: %v", rules)
	}
	if _, ok := rules[1]["rule_set"]; !ok {
		t.Fatalf("first saved reference was not encoded first: %v", rules)
	}
	if !reflect.DeepEqual(rules[2]["domain_suffix"], []any{"lan.example"}) ||
		!reflect.DeepEqual(rules[3]["ip_cidr"], []any{"192.168.0.0/16"}) {
		t.Fatalf("inline atoms left their saved position: %v", rules)
	}
	geoSet, ok := rules[4]["rule_set"]
	if !ok || len(geoSet.([]any)) != 1 {
		t.Fatalf("geo set left its saved position: %v", rules)
	}
	if _, ok := rules[5]["rule_set"]; !ok {
		t.Fatalf("last saved reference missing: %v", rules)
	}
	if singboxDoc.Route.Final != "DIRECT" {
		t.Fatalf("final fallback changed: %q", singboxDoc.Route.Final)
	}
}

func TestOrderedRoutingChangesDependencyHash(t *testing.T) {
	policy, ruleSets := orderedPolicyFixture(t)
	for _, format := range []string{"mihomo", "singbox"} {
		t.Run(format, func(t *testing.T) {
			full := resolveForTarget(t, format, policy, ruleSets)
			config := resources.Configuration{RoutingPolicyRef: policy.ID}
			before, err := generation.DependencyHash(full, config, nil, 1)
			if err != nil {
				t.Fatal(err)
			}
			conditions := slices.Clone(full.Routes[0].Conditions)
			conditions[0], conditions[3] = conditions[3], conditions[0]
			full.Routes[0].Conditions = conditions
			after, err := generation.DependencyHash(full, config, nil, 1)
			if err != nil {
				t.Fatal(err)
			}
			if before == after {
				t.Fatal("changing rule-set priority must invalidate the target artifact")
			}
		})
	}
}

func TestOverlayKeepsLocalRulesBeforeSubscription(t *testing.T) {
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	sets := map[string]resources.RuleSet{
		"local-inline": {ID: "local-inline", SourceKind: "manual", Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "lan.example"}}},
		"sub-remote": {ID: "sub-remote", SourceKind: "remote", Remote: &resources.RemoteRule{
			URL: "http://127.0.0.1:8765/sub", Format: "mihomo_text", MatchKind: "domain",
		}},
	}
	policy := &resources.RoutingPolicy{
		ID: "rp-overlay", Name: "Overlay", Mode: resources.RoutingOverlay,
		Origin:     &resources.PolicyOrigin{SourceConfigID: "source"},
		LocalRules: []resources.RoutingRule{{ID: "local", RuleSetIDs: []string{"local-inline"}, Outbound: direct}},
		SubscriptionRules: []resources.RoutingRule{
			{ID: "sub", RuleSetIDs: []string{"sub-remote"}, Outbound: direct},
			{ID: "final", Final: true, Outbound: direct},
		},
	}
	full, issues := generation.ResolvePolicies(
		resources.Configuration{RoutingPolicyRef: policy.ID}, policy, nil, sets,
		generation.Snapshot{Target: resources.Target{ID: "target", Format: "mihomo"}},
		resources.Scope{}, resources.WorkspaceCatalog{},
	)
	if len(issues) != 0 {
		t.Fatalf("resolve failed: %+v", issues)
	}
	var ids []string
	for _, route := range full.Routes {
		ids = append(ids, route.ID)
	}
	if !reflect.DeepEqual(ids, []string{"local", "sub", "final"}) {
		t.Fatalf("overlay order changed: %v", ids)
	}
	if full.Routes[0].Conditions[0].Kind != generation.ConditionAtom ||
		full.Routes[1].Conditions[0].Kind != generation.ConditionRemote {
		t.Fatalf("overlay layers were not encoded in order: %+v", full.Routes)
	}
}

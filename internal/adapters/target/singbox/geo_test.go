package singbox

import (
	"testing"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
)

func geoSnapshot() generation.FullSnapshot {
	s := singFixture()
	s.Routes = []generation.Route{
		{ID: "geo", Outbound: direct, Conditions: []generation.RouteCondition{
			generation.GeoCondition(resources.RuleSet{ID: "site", Name: "国内域名", Geo: &resources.GeoRule{Kind: "geosite", Code: "cn"}}),
			generation.GeoCondition(resources.RuleSet{ID: "ip", Name: "国内地址", Geo: &resources.GeoRule{Kind: "geoip", Code: "cn"}}),
		}},
		{ID: "final", Outbound: direct, Final: true},
	}
	s.Geo = generation.DefaultGeoSettings()
	return s
}

func TestSingboxExpandsGeoRuleSets(t *testing.T) {
	s := geoSnapshot()
	cfg := decodeSingbox(t, s)
	sets := cfg["route"].(map[string]any)["rule_set"].([]any)
	if len(sets) != 2 {
		t.Fatalf("rule sets: %v", sets)
	}
	urls := map[string]string{}
	for _, item := range sets {
		set := item.(map[string]any)
		urls[set["tag"].(string)] = set["url"].(string)
		if set["format"] != "binary" || set["type"] != "remote" {
			t.Fatalf("set: %v", set)
		}
	}
	if urls[providerTag("国内域名", "site")] != "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-cn.srs" ||
		urls[providerTag("国内地址", "ip")] != "https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-cn.srs" {
		t.Fatalf("urls: %v", urls)
	}
}

func TestSingboxGeoOverrideURLAndMissingTemplate(t *testing.T) {
	s := geoSnapshot()
	s.Routes[0].Conditions[0].Set.Geo.SingboxURL = "https://geo.example/custom.srs"
	cfg := decodeSingbox(t, s)
	sets := cfg["route"].(map[string]any)["rule_set"].([]any)
	if sets[0].(map[string]any)["url"] != "https://geo.example/custom.srs" {
		t.Fatalf("override ignored: %v", sets[0])
	}
	s.Routes[0].Conditions[0].Set.Geo.SingboxURL = ""
	s.Geo.SingboxGeoSiteTemplate = ""
	wantSingIssue(t, s, "TARGET_RULE_INCOMPATIBLE")
}

func TestSingboxGeositeDNSAndGeoIPRejection(t *testing.T) {
	s := geoSnapshot()
	s.Resolvers = []generation.Resolver{
		{DNSResolver: resources.DNSResolver{ID: "root", Protocol: "udp", Address: "127.0.0.1:5300"}, Outbound: direct},
	}
	s.DefaultResolverID = "root"
	s.Routes = []generation.Route{{ID: "final", Outbound: direct, Final: true}}
	s.DNSMatches = []generation.DNSMatch{{ResolverID: "root", Conditions: []generation.RouteCondition{
		generation.GeoCondition(resources.RuleSet{ID: "site", Geo: &resources.GeoRule{Kind: "geosite", Code: "cn"}}),
	}}}
	cfg := decodeSingbox(t, s)
	rules := cfg["dns"].(map[string]any)["rules"].([]any)
	if len(rules) != 1 || rules[0].(map[string]any)["rule_set"].([]any)[0] != providerTag("ruleset-site", "site") {
		t.Fatalf("dns rules: %v", rules)
	}
	s.DNSMatches[0].Conditions[0].Set.Geo.Kind = "geoip"
	wantSingIssue(t, s, "TARGET_DNS_INCOMPATIBLE")
	s.DNSMatches[0].Conditions[0].Set.Geo.Kind = "geosite"
	s.Geo.SingboxGeoSiteTemplate = ""
	wantSingIssue(t, s, "TARGET_DNS_INCOMPATIBLE")
}

func TestSingboxUsesTargetSpecificRemoteVariant(t *testing.T) {
	s := singFixture()
	node := resources.RuleSet{ID: "dual", Name: "Dual", RemoteVariants: &resources.RemoteVariants{
		Mihomo:  &resources.RemoteRule{URL: "https://rules.example/dual.mrs", Format: "mihomo_mrs", MatchKind: "domain"},
		Singbox: &resources.RemoteRule{URL: "https://rules.example/dual.srs", Format: "singbox_binary", MatchKind: "domain"},
	}}
	s.Routes = []generation.Route{
		{ID: "rules", Outbound: direct, Conditions: []generation.RouteCondition{generation.RemoteCondition(node)}},
		{ID: "final", Outbound: direct, Final: true},
	}
	cfg := decodeSingbox(t, s)
	sets := cfg["route"].(map[string]any)["rule_set"].([]any)
	if sets[0].(map[string]any)["url"] != node.RemoteVariants.Singbox.URL {
		t.Fatalf("wrong variant: %v", sets[0])
	}
	node.RemoteVariants.Singbox = nil
	s.Routes[0].Conditions[0] = generation.RemoteCondition(node)
	wantSingIssue(t, s, "REMOTE_RULE_INCOMPATIBLE")
}

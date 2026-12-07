package mihomo

import (
	"reflect"
	"testing"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
)

func TestMihomoCompilesGeoRoutingAndDatabaseSettings(t *testing.T) {
	s := mihomoFixture()
	s.Routes = []generation.Route{
		{ID: "geo", Outbound: direct, Conditions: []generation.RouteCondition{
			generation.GeoCondition(resources.RuleSet{ID: "site", Name: "境外", Geo: &resources.GeoRule{Kind: "geosite", Code: "geolocation-!cn"}}),
			generation.GeoCondition(resources.RuleSet{ID: "ip", Name: "国内地址", Geo: &resources.GeoRule{Kind: "geoip", Code: "cn"}}),
		}},
		{ID: "final", Outbound: direct, Final: true},
	}
	geo := generation.DefaultGeoSettings()
	geo.MihomoGeoAutoUpdate = false
	geo.MihomoGeoUpdateInterval = 48
	geo.MihomoASNURL = "https://geo.example/asn.mmdb"
	s.Geo = geo
	config := decodeMihomo(t, s)
	if !reflect.DeepEqual(config["rules"], []any{"GEOSITE,geolocation-!cn,DIRECT", "GEOIP,cn,DIRECT,no-resolve", "MATCH,DIRECT"}) {
		t.Fatalf("rules: %v", config["rules"])
	}
	if config["geodata-mode"] != true || config["geo-auto-update"] != false || config["geo-update-interval"] != 48 {
		t.Fatalf("geo settings: %v", config)
	}
	urls := config["geox-url"].(map[string]any)
	for _, key := range []string{"geoip", "geosite", "mmdb", "asn"} {
		if urls[key] == "" || urls[key] == nil {
			t.Errorf("missing %s url: %v", key, urls)
		}
	}
}

func TestMihomoMRSProviderUsesMRSFormatAndRejectsMixed(t *testing.T) {
	s := mihomoFixture()
	s.Routes = []generation.Route{
		{ID: "rules", Outbound: direct, Conditions: []generation.RouteCondition{
			generation.RemoteCondition(resources.RuleSet{ID: "mrs", Name: "MRS", Remote: &resources.RemoteRule{
				URL: "https://rules.example/set.mrs", Format: "mihomo_mrs", MatchKind: "domain",
			}}),
		}},
		{ID: "final", Outbound: direct, Final: true},
	}
	config := decodeMihomo(t, s)
	provider := config["rule-providers"].(map[string]any)["MRS"].(map[string]any)
	if provider["format"] != "mrs" || provider["behavior"] != "domain" {
		t.Fatalf("provider: %v", provider)
	}
	s.Routes[0].Conditions[0].Set.Remote.MatchKind = "mixed"
	wantMihomoIssue(t, s, "REMOTE_RULE_INCOMPATIBLE")
}

func TestMihomoGeositeDNSAndGeoIPRejection(t *testing.T) {
	s := mihomoFixture()
	s.Resolvers = []generation.Resolver{
		{DNSResolver: resources.DNSResolver{ID: "root", Protocol: "udp", Address: "127.0.0.1:5300"}, Outbound: direct},
	}
	s.DefaultResolverID = "root"
	s.DNSMatches = []generation.DNSMatch{{ResolverID: "root", Conditions: []generation.RouteCondition{
		generation.GeoCondition(resources.RuleSet{ID: "site", Geo: &resources.GeoRule{Kind: "geosite", Code: "cn"}}),
	}}}
	config := decodeMihomo(t, s)["dns"].(map[string]any)
	policy := config["nameserver-policy"].(map[string]any)
	if policy["geosite:cn"] != "udp://127.0.0.1:5300#DIRECT" {
		t.Fatalf("policy: %v", policy)
	}
	s.DNSMatches[0].Conditions[0].Set.Geo.Kind = "geoip"
	wantMihomoIssue(t, s, "TARGET_DNS_INCOMPATIBLE")
}

func TestMihomoUsesTargetSpecificRemoteVariant(t *testing.T) {
	s := mihomoFixture()
	node := resources.RuleSet{ID: "dual", Name: "Dual", RemoteVariants: &resources.RemoteVariants{
		Mihomo:  &resources.RemoteRule{URL: "https://rules.example/dual.mrs", Format: "mihomo_mrs", MatchKind: "domain"},
		Singbox: &resources.RemoteRule{URL: "https://rules.example/dual.srs", Format: "singbox_binary", MatchKind: "domain"},
	}}
	s.Routes = []generation.Route{
		{ID: "rules", Outbound: direct, Conditions: []generation.RouteCondition{generation.RemoteCondition(node)}},
		{ID: "final", Outbound: direct, Final: true},
	}
	config := decodeMihomo(t, s)
	provider := config["rule-providers"].(map[string]any)["Dual"].(map[string]any)
	if provider["url"] != node.RemoteVariants.Mihomo.URL || provider["format"] != "mrs" {
		t.Fatalf("wrong variant: %v", provider)
	}
}

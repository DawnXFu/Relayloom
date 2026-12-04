package resources

import "testing"

func TestRemoteMRSRequiresDomainOrIP(t *testing.T) {
	base := RuleSet{Name: "MRS", SourceKind: "remote", Remote: &RemoteRule{
		URL: "https://rules.example/set.mrs", Format: "mihomo_mrs", MatchKind: "domain",
	}}
	if result := ValidateRuleSet(base); !result.OK() {
		t.Fatalf("valid mrs rejected: %+v", result)
	}
	mixed := base
	rule := *base.Remote
	rule.MatchKind = "mixed"
	mixed.Remote = &rule
	if result := ValidateRuleSet(mixed); result.Code() != "UNSUPPORTED_CAPABILITY" {
		t.Fatalf("mrs mixed: %+v", result)
	}
}

func TestRemoteVariantsSelectPerTargetAndStayConservativeForDNS(t *testing.T) {
	set := RuleSet{Name: "Dual", SourceKind: "remote", RemoteVariants: &RemoteVariants{
		Mihomo:  &RemoteRule{URL: "https://rules.example/mihomo.mrs", Format: "mihomo_mrs", MatchKind: "domain"},
		Singbox: &RemoteRule{URL: "https://rules.example/singbox.srs", Format: "singbox_binary", MatchKind: "ip"},
	}}
	if result := ValidateRuleSet(set); !result.OK() {
		t.Fatalf("dual variants rejected: %+v", result)
	}
	if set.RemoteFor("mihomo").Format != "mihomo_mrs" || set.RemoteFor("singbox").Format != "singbox_binary" {
		t.Fatal("target variant not selected")
	}
	if set.RemoteDNSApplicable() {
		t.Fatal("an ip variant must make the set DNS-inapplicable")
	}
	set.RemoteVariants.Singbox.MatchKind = "domain"
	if !set.RemoteDNSApplicable() {
		t.Fatal("domain-only variants should be DNS-applicable")
	}
	bad := set
	bad.RemoteVariants = &RemoteVariants{Mihomo: &RemoteRule{URL: "https://rules.example/a", Format: "singbox_binary", MatchKind: "domain"}}
	if result := ValidateRuleSet(bad); result.Code() != "UNSUPPORTED_CAPABILITY" {
		t.Fatalf("wrong target format: %+v", result)
	}
	if result := ValidateRuleSet(RuleSet{Name: "Empty", SourceKind: "remote", RemoteVariants: &RemoteVariants{}}); result.Code() != "INVALID_INPUT" {
		t.Fatalf("empty variants: %+v", result)
	}
}

func TestGeoRulesValidateAndOnlyGeoSiteIsDNSApplicable(t *testing.T) {
	geosite := RuleSet{ID: "site", Name: "境外", SourceKind: "geo", Geo: &GeoRule{Kind: "geosite", Code: "geolocation-!cn"}}
	geoip := RuleSet{ID: "ip", Name: "国内地址", SourceKind: "geo", Geo: &GeoRule{Kind: "geoip", Code: "cn"}}
	for _, set := range []RuleSet{geosite, geoip} {
		if result := ValidateRuleSet(set); !result.OK() {
			t.Fatalf("%s rejected: %s", set.Name, result)
		}
	}
	for _, code := range []string{"", "cn,us", "cn us", "cn/us", "cn\"", "a:b"} {
		bad := geosite
		bad.Geo = &GeoRule{Kind: "geosite", Code: code}
		if got := ValidateRuleSet(bad); got.Code() != "INVALID_INPUT" {
			t.Errorf("code %q: %s", code, got)
		}
	}
	bad := geosite
	bad.Geo = &GeoRule{Kind: "geosite", Code: "cn", SingboxURL: "ftp://example/set.srs"}
	if got := ValidateRuleSet(bad); got.Code() != "INVALID_INPUT" {
		t.Fatalf("bad override: %s", got)
	}
	if !geosite.DNSApplicable() {
		t.Fatal("geosite should be DNS-applicable")
	}
	if geoip.DNSApplicable() {
		t.Fatal("geoip must not be DNS-applicable")
	}
}

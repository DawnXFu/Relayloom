package resources

import "testing"

func TestRemoteMRSRequiresDomainOrIP(t *testing.T) {
	base := RuleSet{Name: "MRS", SourceKind: "remote", Remote: &RemoteRule{
		URL: "https://rules.example/set.mrs", Format: "mihomo_mrs", MatchKind: "domain",
	}}
	if code := ValidateRuleSet(base); code != "" {
		t.Fatalf("valid mrs rejected: %s", code)
	}
	mixed := base
	rule := *base.Remote
	rule.MatchKind = "mixed"
	mixed.Remote = &rule
	if code := ValidateRuleSet(mixed); code != "UNSUPPORTED_CAPABILITY" {
		t.Fatalf("mrs mixed: %s", code)
	}
}

func TestRemoteVariantsSelectPerTargetAndStayConservativeForDNS(t *testing.T) {
	set := RuleSet{Name: "Dual", SourceKind: "remote", RemoteVariants: &RemoteVariants{
		Mihomo:  &RemoteRule{URL: "https://rules.example/mihomo.mrs", Format: "mihomo_mrs", MatchKind: "domain"},
		Singbox: &RemoteRule{URL: "https://rules.example/singbox.srs", Format: "singbox_binary", MatchKind: "ip"},
	}}
	if code := ValidateRuleSet(set); code != "" {
		t.Fatalf("dual variants rejected: %s", code)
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
	if code := ValidateRuleSet(bad); code != "UNSUPPORTED_CAPABILITY" {
		t.Fatalf("wrong target format: %s", code)
	}
	if code := ValidateRuleSet(RuleSet{Name: "Empty", SourceKind: "remote", RemoteVariants: &RemoteVariants{}}); code != "INVALID_INPUT" {
		t.Fatalf("empty variants: %s", code)
	}
}

func TestGeoRulesValidateAndOnlyGeoSiteIsDNSApplicable(t *testing.T) {
	geosite := RuleSet{ID: "site", Name: "境外", SourceKind: "geo", Geo: &GeoRule{Kind: "geosite", Code: "geolocation-!cn"}}
	geoip := RuleSet{ID: "ip", Name: "国内地址", SourceKind: "geo", Geo: &GeoRule{Kind: "geoip", Code: "cn"}}
	for _, set := range []RuleSet{geosite, geoip} {
		if code := ValidateRuleSet(set); code != "" {
			t.Fatalf("%s rejected: %s", set.Name, code)
		}
	}
	for _, code := range []string{"", "cn,us", "cn us", "cn/us", "cn\"", "a:b"} {
		bad := geosite
		bad.Geo = &GeoRule{Kind: "geosite", Code: code}
		if got := ValidateRuleSet(bad); got != "INVALID_INPUT" {
			t.Errorf("code %q: %s", code, got)
		}
	}
	bad := geosite
	bad.Geo = &GeoRule{Kind: "geosite", Code: "cn", SingboxURL: "ftp://example/set.srs"}
	if got := ValidateRuleSet(bad); got != "INVALID_INPUT" {
		t.Fatalf("bad override: %s", got)
	}
	if !geosite.DNSApplicable() {
		t.Fatal("geosite should be DNS-applicable")
	}
	if geoip.DNSApplicable() {
		t.Fatal("geoip must not be DNS-applicable")
	}
}

package generation

import (
	"testing"

	"relayloom/internal/domain/resources"
)

func TestGeoSettingsNormalizeValidateAndExpandTemplates(t *testing.T) {
	defaults := DefaultGeoSettings()
	if defaults.MihomoGeoUpdateInterval != 24 || !defaults.MihomoGeoAutoUpdate {
		t.Fatalf("defaults: %+v", defaults)
	}
	if normalized, issues := (GeoSettings{MihomoGeoUpdateInterval: 0, MihomoGeoIPURL: "https://geo.example/ip.dat"}).Validate(); len(issues) != 0 || normalized.MihomoGeoUpdateInterval != 24 {
		t.Fatalf("normalize: %+v %+v", normalized, issues)
	}
	invalid := defaults
	invalid.SingboxGeoIPTemplate = "https://geo.example/geoip.srs"
	invalid.MihomoMMDBURL = "https://user@geo.example/mmdb.dat"
	invalid.MihomoGeoUpdateInterval = 721
	if _, issues := invalid.Validate(); len(issues) != 3 {
		t.Fatalf("issues: %+v", issues)
	}
	cleared := defaults
	cleared.MihomoGeoIPURL, cleared.SingboxGeoIPTemplate, cleared.SingboxGeoSiteTemplate = "", "", ""
	if _, issues := cleared.Validate(); len(issues) != 0 {
		t.Fatalf("cleared rejected: %+v", issues)
	}
	if url := defaults.SingboxGeoURL(&resources.GeoRule{Kind: "geoip", Code: "cn"}); url != "https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-cn.srs" {
		t.Fatalf("geoip template: %s", url)
	}
	if url := defaults.SingboxGeoURL(&resources.GeoRule{Kind: "geosite", Code: "cn", SingboxURL: "https://geo.example/override.srs"}); url != "https://geo.example/override.srs" {
		t.Fatalf("override: %s", url)
	}
	if url := cleared.SingboxGeoURL(&resources.GeoRule{Kind: "geosite", Code: "cn"}); url != "" {
		t.Fatalf("cleared template produced %q", url)
	}
	urls := defaults.MihomoGeoURLs()
	if len(urls) != 4 || urls["asn"] == "" {
		t.Fatalf("mihomo urls: %+v", urls)
	}
}

func TestDependencyHashIncludesGeoSettings(t *testing.T) {
	snapshot := FullSnapshot{Snapshot: Snapshot{Target: resources.Target{ID: "target", Format: "mihomo"}}, Geo: DefaultGeoSettings()}
	config := resources.Configuration{}
	first, err := DependencyHash(snapshot, config, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Geo.MihomoGeoIPURL = "https://geo.example/other.dat"
	second, err := DependencyHash(snapshot, config, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("Geo changes do not invalidate generated artifacts")
	}
}

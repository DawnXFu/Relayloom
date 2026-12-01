package generation

import (
	"fmt"
	"net/url"
	"strings"

	"relayloom/internal/domain/resources"
)

// GeoSettings controls how targets obtain GeoIP/GeoSite data. Relayloom itself
// never downloads or bundles these databases.
type GeoSettings struct {
	MihomoGeoAutoUpdate     bool   `json:"mihomoGeoAutoUpdate"`
	MihomoGeoUpdateInterval int    `json:"mihomoGeoUpdateInterval"`
	MihomoGeoIPURL          string `json:"mihomoGeoIpUrl"`
	MihomoGeoSiteURL        string `json:"mihomoGeoSiteUrl"`
	MihomoMMDBURL           string `json:"mihomoMmdbUrl"`
	MihomoASNURL            string `json:"mihomoAsnUrl"`
	SingboxGeoSiteTemplate  string `json:"singboxGeoSiteTemplate"`
	SingboxGeoIPTemplate    string `json:"singboxGeoIpTemplate"`
}

// GeoFieldIssue names the offending field plus a dictionary key and its
// parameters, so the desktop layer renders the message in the active language.
type GeoFieldIssue struct {
	Field  string
	Key    string
	Params map[string]string
}

func DefaultGeoSettings() GeoSettings {
	return GeoSettings{
		MihomoGeoAutoUpdate:     true,
		MihomoGeoUpdateInterval: 24,
		MihomoGeoIPURL:          "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geoip.dat",
		MihomoGeoSiteURL:        "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geosite.dat",
		MihomoMMDBURL:           "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/country.mmdb",
		MihomoASNURL:            "",
		SingboxGeoSiteTemplate:  "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-{name}.srs",
		SingboxGeoIPTemplate:    "https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-{name}.srs",
	}
}

// Normalized fills only the interval, preserving intentionally cleared URLs.
func (g GeoSettings) Normalized() GeoSettings {
	if g.MihomoGeoUpdateInterval == 0 {
		g.MihomoGeoUpdateInterval = 24
	}
	return g
}

func (g GeoSettings) Validate() (GeoSettings, []GeoFieldIssue) {
	normalized := g.Normalized()
	issues := []GeoFieldIssue{}
	if normalized.MihomoGeoUpdateInterval < 1 || normalized.MihomoGeoUpdateInterval > 720 {
		issues = append(issues, GeoFieldIssue{
			Field: "geo.mihomoGeoUpdateInterval", Key: "err.geo.interval",
			Params: map[string]string{"min": "1", "max": "720"},
		})
	}
	check := func(field, value string, template bool) {
		if value == "" {
			return
		}
		if key, params := validGeoURL(value, template); key != "" {
			issues = append(issues, GeoFieldIssue{Field: field, Key: key, Params: params})
		}
	}
	check("geo.mihomoGeoIpUrl", normalized.MihomoGeoIPURL, false)
	check("geo.mihomoGeoSiteUrl", normalized.MihomoGeoSiteURL, false)
	check("geo.mihomoMmdbUrl", normalized.MihomoMMDBURL, false)
	check("geo.mihomoAsnUrl", normalized.MihomoASNURL, false)
	check("geo.singboxGeoSiteTemplate", normalized.SingboxGeoSiteTemplate, true)
	check("geo.singboxGeoIpTemplate", normalized.SingboxGeoIPTemplate, true)
	return normalized, issues
}

func validGeoURL(raw string, template bool) (string, map[string]string) {
	if len(raw) > 2048 {
		return "err.geo.tooLong", map[string]string{"max": "2048"}
	}
	if strings.ContainsAny(raw, " \t\r\n#") {
		return "err.geo.whitespace", nil
	}
	address, err := url.Parse(raw)
	if err != nil || address.Hostname() == "" || (address.Scheme != "http" && address.Scheme != "https") ||
		address.User != nil || address.Fragment != "" {
		return "err.geo.invalidUrl", nil
	}
	if template && !strings.Contains(raw, "{name}") {
		return "err.geo.templatePlaceholder", map[string]string{"placeholder": "{name}"}
	}
	return "", nil
}

// SingboxGeoURL resolves the .srs address for one Geo rule. Per-rule URLs win;
// otherwise the matching template expands the Geo code.
func (g GeoSettings) SingboxGeoURL(rule *resources.GeoRule) string {
	if rule == nil {
		return ""
	}
	if rule.SingboxURL != "" {
		return rule.SingboxURL
	}
	template := g.SingboxGeoSiteTemplate
	if rule.Kind == "geoip" {
		template = g.SingboxGeoIPTemplate
	}
	if template == "" {
		return ""
	}
	return strings.ReplaceAll(template, "{name}", rule.Code)
}

func (g GeoSettings) MihomoGeoURLs() map[string]string {
	result := make(map[string]string, 4)
	for key, value := range map[string]string{
		"geoip": g.MihomoGeoIPURL, "geosite": g.MihomoGeoSiteURL,
		"mmdb": g.MihomoMMDBURL, "asn": g.MihomoASNURL,
	} {
		if value != "" {
			result[key] = value
		}
	}
	return result
}

// GeoRuleTag labels a Geo rule in diagnostics and generated provider tags.
func GeoRuleTag(node resources.RuleSet) string {
	if node.Geo == nil {
		return ""
	}
	return fmt.Sprintf("%s:%s", node.Geo.Kind, node.Geo.Code)
}

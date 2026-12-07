package resources

import (
	"fmt"
	"net/netip"
	"net/url"
	"strings"
	"unicode/utf8"
)

// RuleFileError reports the 1-based line that failed to parse. Callers turn it
// into a dictionary message instead of showing the raw English text.
type RuleFileError struct {
	Line   int
	Family bool
}

func (e *RuleFileError) Error() string {
	if e.Family {
		return fmt.Sprintf("invalid address family on line %d", e.Line)
	}
	return fmt.Sprintf("invalid rule on line %d", e.Line)
}

func ParseRuleFile(text string) ([]RuleAtom, error) {
	var atoms []RuleAtom
	lineNumber := 0
	for line := range strings.Lines(strings.TrimPrefix(text, "\ufeff")) {
		lineNumber++
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		kind, value, found := strings.Cut(line, ",")
		kinds := map[string]string{"DOMAIN": "domain", "DOMAIN-SUFFIX": "suffix", "DOMAIN-KEYWORD": "keyword", "IP-CIDR": "cidr", "IP-CIDR6": "cidr"}
		atom := RuleAtom{Kind: kinds[strings.TrimSpace(kind)], Value: strings.TrimSpace(value)}
		if !found || !ValidRuleAtom(atom) || len(atoms) == 10000 {
			return nil, &RuleFileError{Line: lineNumber}
		}
		if atom.Kind == "cidr" {
			prefix, _ := netip.ParsePrefix(atom.Value)
			if (strings.TrimSpace(kind) == "IP-CIDR") != prefix.Addr().Is4() {
				return nil, &RuleFileError{Line: lineNumber, Family: true}
			}
		}
		atoms = append(atoms, atom)
	}
	return atoms, nil
}

type RuleAtom struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type RemoteRule struct {
	URL       string `json:"url"`
	Format    string `json:"format"`
	MatchKind string `json:"matchKind"`
}

// RemoteVariants can supply a different remote payload for each target.
type RemoteVariants struct {
	Mihomo  *RemoteRule `json:"mihomo,omitempty"`
	Singbox *RemoteRule `json:"singbox,omitempty"`
}

// GeoRule refers to a GeoIP/GeoSite database entry. Relayloom never downloads
// or bundles these databases; the selected target does that at runtime.
type GeoRule struct {
	Kind       string `json:"kind"`
	Code       string `json:"code"`
	SingboxURL string `json:"singboxUrl,omitempty"`
}

type RuleSet struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// BuiltinKey is the immutable catalog key of a builtin pack set. It keeps
	// preset matching stable after a set is renamed or the workspace language
	// changes. Empty for user-authored sets.
	BuiltinKey string `json:"builtinKey,omitempty"`
	// Category is a user-visible grouping label. It never affects generation.
	Category         string          `json:"category,omitempty"`
	Revision         string          `json:"revision,omitempty"`
	SourceKind       string          `json:"sourceKind"`
	Atoms            []RuleAtom      `json:"atoms,omitempty"`
	Remote           *RemoteRule     `json:"remote,omitempty"`
	RemoteVariants   *RemoteVariants `json:"remoteVariants,omitempty"`
	Geo              *GeoRule        `json:"geo,omitempty"`
	// DownloadOutbound is the legacy workspace-global download override. It is
	// deprecated: new edits store the override on the owning configuration as
	// Configuration.RuleSetDownloads, so one shared remote rule set can be
	// downloaded over a different outbound in each configuration. This field
	// stays readable so existing SQLite workspaces and mihomo imports continue
	// to decode, and generation still honors it when no configuration-private
	// binding exists.
	DownloadOutbound *Ref            `json:"downloadOutbound,omitempty"`
	RefreshSeconds   *int            `json:"refreshSeconds,omitempty"`
}

// MaxRuleSetCategoryBytes bounds a rule set category label.
const MaxRuleSetCategoryBytes = 80

var mihomoRemoteFormats = map[string]bool{"mihomo_yaml": true, "mihomo_text": true, "mihomo_mrs": true}
var singboxRemoteFormats = map[string]bool{"singbox_source": true, "singbox_binary": true}

// RemoteFor returns the remote payload that applies to one target. A
// target-specific variant wins; Remote is the shared fallback.
func (n RuleSet) RemoteFor(target string) *RemoteRule {
	if n.RemoteVariants != nil {
		switch target {
		case "mihomo":
			if n.RemoteVariants.Mihomo != nil {
				return n.RemoteVariants.Mihomo
			}
		case "singbox":
			if n.RemoteVariants.Singbox != nil {
				return n.RemoteVariants.Singbox
			}
		}
	}
	return n.Remote
}

// RemoteDNSApplicable requires every configured remote payload to be domain-only.
func (set RuleSet) RemoteDNSApplicable() bool {
	rules := []*RemoteRule{set.Remote}
	if set.RemoteVariants != nil {
		rules = append(rules, set.RemoteVariants.Mihomo, set.RemoteVariants.Singbox)
	}
	found := false
	for _, rule := range rules {
		if rule == nil {
			continue
		}
		if rule.MatchKind != "domain" {
			return false
		}
		found = true
	}
	return found
}

func (set RuleSet) DNSApplicable() bool {
	switch set.SourceKind {
	case "remote":
		return set.RemoteDNSApplicable()
	case "geo":
		return set.Geo != nil && set.Geo.Kind == "geosite"
	case "manual", "file":
		for _, atom := range set.Atoms {
			if atom.Kind == "cidr" {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func ValidGeoCode(code string) bool {
	if len(code) == 0 || len(code) > 128 {
		return false
	}
	for _, character := range code {
		if !(character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' ||
			character >= '0' && character <= '9' || character == '.' || character == '_' ||
			character == '!' || character == '-') {
			return false
		}
	}
	return true
}

func validGeoURL(raw string) bool {
	if len(raw) > 2048 || strings.ContainsAny(raw, " \t\r\n#") {
		return false
	}
	address, err := url.Parse(raw)
	return err == nil && (address.Scheme == "https" || address.Scheme == "http") &&
		address.Hostname() != "" && address.User == nil && address.Fragment == ""
}

// ValidateRuleSet validates a workspace rule set.
func ValidateRuleSet(set RuleSet) ValidationResult {
	return validateRuleSet(set, "")
}

func validateRuleSet(set RuleSet, prefix string) ValidationResult {
	path := func(field string) string {
		if prefix == "" {
			return field
		}
		return prefix + "." + field
	}
	if !validRuleName(set.Name) {
		return invalidIssue("INVALID_INPUT", path("name"))
	}
	if set.Category != "" && (!validRuleName(set.Category) || len(set.Category) > MaxRuleSetCategoryBytes) {
		return invalidIssue("INVALID_INPUT", path("category"))
	}
	if len(set.Atoms) > 10000 {
		return invalidIssue("INVALID_INPUT", path("atoms"))
	}
	if set.SourceKind != "remote" && (set.DownloadOutbound != nil || set.RefreshSeconds != nil) {
		return invalidIssue("INVALID_INPUT", path("sourceKind"))
	}
	if ref := set.DownloadOutbound; ref != nil {
		if ref.ID == "" || (ref.Kind != "node" && ref.Kind != "group" && (ref.Kind != "builtin" || ref.ID != "DIRECT")) {
			return refIssue("INVALID_BINDING", path("downloadOutbound"), *ref)
		}
	}
	if seconds := set.RefreshSeconds; seconds != nil && (*seconds < 0 || *seconds > 2147483647) {
		return invalidIssue("INVALID_INPUT", path("refreshSeconds"))
	}
	switch set.SourceKind {
	case "manual", "file":
		if set.Remote != nil || set.RemoteVariants != nil || set.Geo != nil {
			return invalidIssue("INVALID_INPUT", path("sourceKind"))
		}
	case "remote":
		if len(set.Atoms) != 0 || set.Geo != nil {
			return invalidIssue("INVALID_INPUT", path("atoms"))
		}
		if set.Remote == nil && set.RemoteVariants == nil {
			return invalidIssue("INVALID_INPUT", path("remote"))
		}
		if set.Remote != nil {
			if result := validRemoteRule(set.Remote, nil); !result.OK() {
				return prefixResult(result, path("remote"))
			}
		}
		if set.RemoteVariants != nil {
			if set.RemoteVariants.Mihomo == nil && set.RemoteVariants.Singbox == nil {
				return invalidIssue("INVALID_INPUT", path("remoteVariants"))
			}
			if set.RemoteVariants.Mihomo != nil {
				if result := validRemoteRule(set.RemoteVariants.Mihomo, mihomoRemoteFormats); !result.OK() {
					return prefixResult(result, path("remoteVariants.mihomo"))
				}
			}
			if set.RemoteVariants.Singbox != nil {
				if result := validRemoteRule(set.RemoteVariants.Singbox, singboxRemoteFormats); !result.OK() {
					return prefixResult(result, path("remoteVariants.singbox"))
				}
			}
		}
	case "geo":
		if len(set.Atoms) != 0 || set.Remote != nil || set.RemoteVariants != nil || set.Geo == nil {
			return invalidIssue("INVALID_INPUT", path("sourceKind"))
		}
		if set.Geo.Kind != "geosite" && set.Geo.Kind != "geoip" {
			return invalidIssue("INVALID_INPUT", path("geo.kind"))
		}
		if !ValidGeoCode(set.Geo.Code) {
			return invalidIssue("INVALID_INPUT", path("geo.code"))
		}
		if set.Geo.SingboxURL != "" && !validGeoURL(set.Geo.SingboxURL) {
			return invalidIssue("INVALID_INPUT", path("geo.singboxUrl"))
		}
	default:
		return invalidIssue("INVALID_INPUT", path("sourceKind"))
	}
	for index, atom := range set.Atoms {
		if !ValidRuleAtom(atom) {
			return invalidIssue("INVALID_RULE_ATOM", fmt.Sprintf("%s[%d]", path("atoms"), index))
		}
	}
	return ValidationResult{}
}

// validRemoteRule validates one remote payload. A nil format set accepts every
// target format for a shared payload.
func validRemoteRule(rule *RemoteRule, formats map[string]bool) ValidationResult {
	if rule == nil || len(rule.URL) > 8192 {
		return invalidIssue("INVALID_INPUT", "url")
	}
	address, err := url.Parse(rule.URL)
	if err != nil || address.Hostname() == "" || (address.Scheme != "https" && address.Scheme != "http") || address.User != nil || address.Fragment != "" {
		return invalidIssue("INVALID_INPUT", "url")
	}
	formatAllowed := mihomoRemoteFormats[rule.Format] || singboxRemoteFormats[rule.Format]
	if formats != nil {
		formatAllowed = formats[rule.Format]
	}
	if !formatAllowed {
		return invalidIssue("UNSUPPORTED_CAPABILITY", "format")
	}
	switch rule.MatchKind {
	case "domain", "ip", "mixed":
	default:
		return invalidIssue("INVALID_INPUT", "matchKind")
	}
	if rule.Format == "mihomo_mrs" && rule.MatchKind == "mixed" {
		return invalidIssue("UNSUPPORTED_CAPABILITY", "matchKind")
	}
	return ValidationResult{}
}

func validRuleName(value string) bool {
	return strings.TrimSpace(value) != "" && len(value) <= 160 && !strings.ContainsAny(value, "\r\n\x00")
}

// PolicyName derives a policy name from a configuration name and a suffix such
// as " Routing" or " DNS". The base is truncated on a UTF-8 boundary so the
// result stays within the 160-byte policy name limit.
func PolicyName(base, suffix string) string {
	max := 160 - len(suffix)
	if max < 0 {
		max = 0
	}
	if len(base) <= max {
		return base + suffix
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(base[cut]) {
		cut--
	}
	return base[:cut] + suffix
}

func ValidRuleAtom(atom RuleAtom) bool {
	value := atom.Value
	switch atom.Kind {
	case "cidr":
		prefix, err := netip.ParsePrefix(value)
		return err == nil && prefix == prefix.Masked() && !prefix.Addr().Is4In6()
	case "domain", "suffix", "keyword":
		if len(value) == 0 || len(value) > 253 {
			return false
		}
		for _, character := range value {
			if !(character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || character == '-' || character == '.') {
				return false
			}
		}
		if atom.Kind == "keyword" {
			return true
		}
		for _, label := range strings.Split(value, ".") {
			if len(label) == 0 || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
				return false
			}
		}
		return true
	}
	return false
}

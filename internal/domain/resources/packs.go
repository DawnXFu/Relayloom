package resources

import (
	"net/url"
	"strings"
)

const (
	RulePackSchemaVersion = 1
	MaxRulePackBytes      = 2 << 20
	MaxRulePackSets       = 500
)

type RulePack struct {
	SchemaVersion int           `json:"schemaVersion"`
	Pack          RulePackMeta  `json:"pack"`
	RuleSets      []RulePackSet `json:"ruleSets"`
}

type RulePackMeta struct {
	ID          string `json:"id"`
	Region      string `json:"region"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Author      string `json:"author,omitempty"`
	License     string `json:"license,omitempty"`
}

// RulePackSet carries one portable rule source. Its key is local to the pack.
type RulePackSet struct {
	Key            string          `json:"key"`
	Name           string          `json:"name"`
	Atoms          []RuleAtom      `json:"atoms,omitempty"`
	Remote         *RemoteRule     `json:"remote,omitempty"`
	RemoteVariants *RemoteVariants `json:"remoteVariants,omitempty"`
	Geo            *GeoRule        `json:"geo,omitempty"`
}

func (item RulePackSet) RuleSet() RuleSet {
	kind := "manual"
	if item.Geo != nil {
		kind = "geo"
	} else if item.Remote != nil || item.RemoteVariants != nil {
		kind = "remote"
	}
	return RuleSet{Name: item.Name, SourceKind: kind, Atoms: item.Atoms,
		Remote: item.Remote, RemoteVariants: item.RemoteVariants, Geo: item.Geo}
}

func validPackKey(key string) bool {
	if len(key) == 0 || len(key) > 64 {
		return false
	}
	for _, character := range key {
		if !(character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' ||
			character >= '0' && character <= '9' || character == '.' || character == '_' || character == '-' || character == '!' || character == ':') {
			return false
		}
	}
	return true
}

func validPackText(value string, limit int) bool {
	return strings.TrimSpace(value) != "" && len(value) <= limit && !strings.ContainsAny(value, "\r\n\x00")
}

// ValidateRulePack validates portable rule sets without touching the workspace.
func ValidateRulePack(pack RulePack) ValidationResult {
	if pack.SchemaVersion != RulePackSchemaVersion {
		return invalidIssue("UNSUPPORTED_CAPABILITY", "schemaVersion")
	}
	meta := pack.Pack
	switch meta.Region {
	case "global", "cn", "custom":
	default:
		return invalidIssue("INVALID_INPUT", "region")
	}
	if !validPackKey(meta.ID) || strings.ContainsAny(meta.ID, "!:") {
		return invalidIssue("INVALID_INPUT", "id")
	}
	if !validRuleName(meta.Name) {
		return invalidIssue("INVALID_INPUT", "name")
	}
	if strings.TrimSpace(meta.Description) == "" || len(meta.Description) > 2000 {
		return invalidIssue("INVALID_INPUT", "description")
	}
	if meta.Author != "" && !validPackText(meta.Author, 120) {
		return invalidIssue("INVALID_INPUT", "author")
	}
	if meta.License != "" && !validPackText(meta.License, 200) {
		return invalidIssue("INVALID_INPUT", "license")
	}
	if len(pack.RuleSets) == 0 || len(pack.RuleSets) > MaxRulePackSets {
		return invalidIssue("INVALID_INPUT", "ruleSets")
	}
	keys := make(map[string]bool, len(pack.RuleSets))
	for index, item := range pack.RuleSets {
		path := indexedPath("ruleSets", index)
		if !validPackKey(item.Key) || keys[item.Key] {
			return invalidIssue("INVALID_INPUT", path+".key")
		}
		keys[item.Key] = true
		set := item.RuleSet()
		if result := validateRuleSet(set, path); !result.OK() {
			return result
		}
		if set.SourceKind == "manual" && len(set.Atoms) == 0 {
			return invalidIssue("INVALID_INPUT", path+".atoms")
		}
		if !portablePackURLs(set) {
			return invalidIssue("INVALID_INPUT", path+".url")
		}
	}
	return ValidationResult{}
}

// Portable URLs omit query parameters, user information and fragments. Query
// parameters may carry access tokens, so a workspace URL is not always portable.
func portablePackURLs(set RuleSet) bool {
	rules := []*RemoteRule{set.Remote}
	if set.RemoteVariants != nil {
		rules = append(rules, set.RemoteVariants.Mihomo, set.RemoteVariants.Singbox)
	}
	check := func(raw string) bool {
		address, err := url.Parse(raw)
		return err == nil && address.User == nil && !strings.ContainsAny(raw, "?#")
	}
	for _, rule := range rules {
		if rule != nil && !check(rule.URL) {
			return false
		}
	}
	return set.Geo == nil || set.Geo.SingboxURL == "" || check(set.Geo.SingboxURL)
}

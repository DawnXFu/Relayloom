package resources

import (
	"net/url"
	"strings"
	"time"
)

const (
	RulePackSchemaVersion = 1
	RulePackFileExtension = ".rlp"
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
	Region      string `json:"region,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     string `json:"version,omitempty"`
	Author      string `json:"author,omitempty"`
	License     string `json:"license,omitempty"`
	Homepage    string `json:"homepage,omitempty"`
	SourceURL   string `json:"sourceUrl,omitempty"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
}

// RulePackSet carries one portable rule source. Its key is local to the pack.
type RulePackSet struct {
	Key            string          `json:"key"`
	Name           string          `json:"name"`
	Category       string          `json:"category,omitempty"`
	Description    string          `json:"description,omitempty"`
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
	return RuleSet{Name: item.Name, Category: item.Category, SourceKind: kind, Atoms: item.Atoms,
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

// validPackRegion accepts empty (defaults to "global"), "global", "custom", or
// a lowercase two-letter Geo region code optionally prefixed with "!" (for
// example "cn", "!cn", "us", "jp", "eu").
func validPackRegion(region string) bool {
	if region == "" || region == "global" || region == "custom" {
		return true
	}
	code := strings.TrimPrefix(region, "!")
	return len(code) == 2 &&
		code[0] >= 'a' && code[0] <= 'z' &&
		code[1] >= 'a' && code[1] <= 'z'
}

func validPortableURL(raw string) bool {
	if len(raw) > 2048 || strings.ContainsAny(raw, "?#\r\n\x00") {
		return false
	}
	address, err := url.Parse(raw)
	return err == nil && (address.Scheme == "https" || address.Scheme == "http") &&
		address.Hostname() != "" && address.User == nil && address.Fragment == ""
}

// ValidateRulePack validates portable rule sets without touching the workspace.
func ValidateRulePack(pack RulePack) ValidationResult {
	if pack.SchemaVersion != RulePackSchemaVersion {
		return invalidIssue("UNSUPPORTED_CAPABILITY", "schemaVersion")
	}
	meta := pack.Pack
	if !validPackRegion(meta.Region) {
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
	if meta.Version != "" && !validPackText(meta.Version, 64) {
		return invalidIssue("INVALID_INPUT", "version")
	}
	if meta.Author != "" && !validPackText(meta.Author, 120) {
		return invalidIssue("INVALID_INPUT", "author")
	}
	if meta.License != "" && !validPackText(meta.License, 200) {
		return invalidIssue("INVALID_INPUT", "license")
	}
	if meta.Homepage != "" && !validPortableURL(meta.Homepage) {
		return invalidIssue("INVALID_INPUT", "homepage")
	}
	if meta.SourceURL != "" && !validPortableURL(meta.SourceURL) {
		return invalidIssue("INVALID_INPUT", "sourceUrl")
	}
	if meta.UpdatedAt != "" {
		if _, err := time.Parse(time.RFC3339Nano, meta.UpdatedAt); err != nil {
			return invalidIssue("INVALID_INPUT", "updatedAt")
		}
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
		if item.Description != "" && !validPackText(item.Description, 500) {
			return invalidIssue("INVALID_INPUT", path+".description")
		}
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

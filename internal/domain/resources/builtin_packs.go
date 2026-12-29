package resources

import (
	_ "embed"
	"strings"
)

const OfflineDomainsAttribution = "MIT (v2fly/domain-list-community)"

const gameDownloads = "category-game-platforms-download"
const gameChunkDomain = "egs-cloudfront-chunks.epicgamescdn.com"

//go:embed offline_domains.LICENSE
var offlineDomainsLicense string

//go:embed offline_domains.txt
var offlineDomainSnapshot string

// BuiltinRulePacks returns independent portable definitions. The desktop
// service resolves names and descriptions from the shared dictionary.
func BuiltinRulePacks() []RulePack {
	offline := offlineDomainSets()
	return []RulePack{
		builtinRulePack("builtin-remote", "GPL-3.0 (MetaCubeX/meta-rules-dat); GPL-3.0-or-later (SagerNet tools; database notices upstream)", func(kind, code string) RulePackSet {
			match, mihomo, singbox := "domain", "geo/geosite/"+code+".mrs", "sing-geosite/rule-set/geosite-"+code+".srs"
			if kind == "geoip" {
				match, mihomo, singbox = "ip", "geo/geoip/"+code+".mrs", "sing-geoip/rule-set/geoip-"+code+".srs"
			}
			return RulePackSet{RemoteVariants: &RemoteVariants{
				Mihomo:  &RemoteRule{URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/" + mihomo, Format: "mihomo_mrs", MatchKind: match},
				Singbox: &RemoteRule{URL: "https://raw.githubusercontent.com/SagerNet/" + singbox, Format: "singbox_binary", MatchKind: match},
			}}
		}),
		builtinRulePack("builtin-geo", "", func(kind, code string) RulePackSet {
			return RulePackSet{Geo: &GeoRule{Kind: kind, Code: code}}
		}),
		builtinRulePack("builtin-offline", OfflineDomainsAttribution, func(kind, code string) RulePackSet {
			if kind == "geoip" {
				return RulePackSet{Atoms: []RuleAtom{
					{Kind: "cidr", Value: "223.5.5.5/32"}, {Kind: "cidr", Value: "223.6.6.6/32"},
					{Kind: "cidr", Value: "2400:3200::1/128"}, {Kind: "cidr", Value: "2400:3200:baba::1/128"},
				}}
			}
			return RulePackSet{Atoms: offline[code]}
		}),
	}
}

// builtinSetGroups maps builtin set keys to the localized category labels
// (dictionary keys "pack.group.<id>") their imported rule sets start in.
var builtinSetGroups = map[string]string{
	"lan": "local", "cn": "local", "geoip:cn": "local", "geolocation-!cn": "local",
	"category-ai-!cn": "ai", "category-ai-cn": "ai",
	"telegram": "social", "twitter": "social",
	"youtube": "streaming", "netflix": "streaming", "disney": "streaming", "spotify": "streaming",
	"category-dev": "dev", "category-scholar-!cn": "dev",
	"google": "platform", "apple": "platform", "microsoft": "platform",
	gameDownloads: "games", "category-games": "games", "category-ads-all": "ads",
}

func builtinRulePack(id, license string, makeSet func(kind, code string) RulePackSet) RulePack {
	pack := RulePack{SchemaVersion: RulePackSchemaVersion, Pack: RulePackMeta{
		ID: id, Region: "global", Name: "pack." + id + ".name", Description: "pack." + id + ".description", Author: "Relayloom", License: license,
	}}
	pack.RuleSets = append(pack.RuleSets, RulePackSet{Key: "lan", Name: "pack.set.lan.name", Category: "pack.group.local", Atoms: []RuleAtom{
		{Kind: "suffix", Value: "local"}, {Kind: "suffix", Value: "localhost"},
		{Kind: "cidr", Value: "10.0.0.0/8"}, {Kind: "cidr", Value: "100.64.0.0/10"},
		{Kind: "cidr", Value: "127.0.0.0/8"}, {Kind: "cidr", Value: "169.254.0.0/16"},
		{Kind: "cidr", Value: "172.16.0.0/12"}, {Kind: "cidr", Value: "192.168.0.0/16"},
		{Kind: "cidr", Value: "::1/128"}, {Kind: "cidr", Value: "fc00::/7"}, {Kind: "cidr", Value: "fe80::/10"},
	}})
	for _, key := range []string{
		"category-ads-all", "category-ai-!cn", "category-ai-cn", "telegram", "twitter", "youtube", "netflix", "disney", "spotify",
		"category-dev", "google", "apple", "microsoft",
		gameDownloads, "category-games",
		"category-scholar-!cn", "cn", "geoip:cn", "geolocation-!cn",
	} {
		kind, code := "geosite", key
		if key == "geoip:cn" {
			kind, code = "geoip", "cn"
		}
		set := makeSet(kind, code)
		if key == gameDownloads && id == "builtin-offline" {
			set.Atoms = append(set.Atoms, RuleAtom{Kind: "domain", Value: gameChunkDomain})
		}
		set.Key, set.Name = key, "pack.set."+key+".name"
		set.Category = "pack.group." + builtinSetGroups[key]
		pack.RuleSets = append(pack.RuleSets, set)
	}
	return pack
}

// BuiltinDownloadDomain keeps the chunk host in the same routing and DNS
// selection as its provider. Offline sets already contain the editable atom.
// A user who repurposes the source should get only the new source.
func (set RuleSet) BuiltinDownloadDomain(target string) string {
	if set.BuiltinKey != gameDownloads {
		return ""
	}
	switch set.SourceKind {
	case "geo":
		if set.Geo != nil && set.Geo.Kind == "geosite" && set.Geo.Code == gameDownloads {
			return gameChunkDomain
		}
	case "remote":
		rule := set.RemoteFor(target)
		if rule != nil && rule.MatchKind == "domain" &&
			(strings.HasSuffix(rule.URL, "/"+gameDownloads+".mrs") ||
				strings.HasSuffix(rule.URL, "/geosite-"+gameDownloads+".srs")) {
			return gameChunkDomain
		}
	}
	return ""
}

func offlineDomainSets() map[string][]RuleAtom {
	sets := make(map[string][]RuleAtom)
	var name string
	for line := range strings.Lines(offlineDomainSnapshot) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			name = line[1 : len(line)-1]
			continue
		}
		kind, value, ok := strings.Cut(line, " ")
		atom := RuleAtom{Kind: kind, Value: value}
		if ok && ValidRuleAtom(atom) {
			sets[name] = append(sets[name], atom)
		}
	}
	return sets
}

// OfflineAtomNotice preserves the upstream credit in portable exports that
// contain atoms from the bundled snapshot.
func OfflineAtomNotice(items []RulePackSet) string {
	atoms := make(map[RuleAtom]bool)
	for _, set := range offlineDomainSets() {
		for _, atom := range set {
			atoms[atom] = true
		}
	}
	for _, item := range items {
		for _, atom := range item.Atoms {
			if atoms[atom] {
				return strings.TrimSpace(offlineDomainsLicense)
			}
		}
	}
	return ""
}

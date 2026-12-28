package resources

import (
	"encoding/json"
	"strconv"
	"testing"
)

func TestBuiltinRulePacksAreValid(t *testing.T) {
	packs := BuiltinRulePacks()
	editions := []struct{ id, kind string }{{"builtin-remote", "remote"}, {"builtin-geo", "geo"}, {"builtin-offline", "manual"}}
	if len(packs) != len(editions) {
		t.Fatalf("pack count: %d", len(packs))
	}
	for i, pack := range packs {
		edition := editions[i]
		t.Run(edition.id, func(t *testing.T) {
			if pack.Pack.ID != edition.id || len(pack.RuleSets) != 21 {
				t.Fatalf("edition identity or set count: %s %d", pack.Pack.ID, len(pack.RuleSets))
			}
			if result := ValidateRulePack(pack); !result.OK() {
				t.Fatal(result)
			}
			data, err := json.Marshal(pack)
			if err != nil || len(data) >= MaxRulePackBytes {
				t.Fatalf("serialized pack: %d bytes, %v", len(data), err)
			}
			first := pack.RuleSets[0]
			if first.Key != "lan" || len(first.Atoms) != 11 || first.RuleSet().SourceKind != "manual" {
				t.Fatal("missing offline LAN rules")
			}
			atoms := len(first.Atoms)
			for j, item := range pack.RuleSets[1:] {
				expectedKind := edition.kind
				if item.Key == "game-download-extra" {
					expectedKind = "manual"
				}
				if item.Key != packs[0].RuleSets[j+1].Key || item.RuleSet().SourceKind != expectedKind {
					t.Fatalf("%s has the wrong category or source", item.Key)
				}
				atoms += len(item.Atoms)
				if item.Key == "game-download-extra" {
					if len(item.Atoms) != 1 || item.Atoms[0] != (RuleAtom{Kind: "domain", Value: "egs-cloudfront-chunks.epicgamescdn.com"}) || !item.RuleSet().DNSApplicable() {
						t.Fatalf("invalid supplemental game download set: %+v", item)
					}
					continue
				}
				if edition.kind == "remote" {
					match := "domain"
					if item.Key == "geoip:cn" {
						match = "ip"
					}
					if item.RemoteVariants == nil || item.RemoteVariants.Mihomo == nil || item.RemoteVariants.Mihomo.MatchKind != match ||
						item.RemoteVariants.Singbox == nil || item.RemoteVariants.Singbox.MatchKind != match {
						t.Fatalf("invalid dual-target category %s", item.Key)
					}
				}
				if item.Key == "category-game-platforms-download" {
					if !item.RuleSet().DNSApplicable() || (edition.kind == "manual" && len(item.Atoms) != 491) {
						t.Fatalf("invalid game download set for %s: atoms=%d", edition.id, len(item.Atoms))
					}
				}
			}
			t.Logf("%s: %d B, %d sets, %d atoms", edition.id, len(data), len(pack.RuleSets), atoms)
		})
	}
	packs[0].RuleSets[0].Atoms[0].Value = "changed.example"
	packs[0].RuleSets[1].RemoteVariants.Mihomo.URL = "https://changed.example/rules"
	var extraIndex int
	for i, item := range packs[0].RuleSets {
		if item.Key == "game-download-extra" {
			extraIndex = i
			item.Atoms[0].Value = "changed-extra.example"
			break
		}
	}
	fresh := BuiltinRulePacks()[0]
	if fresh.RuleSets[0].Atoms[0].Value == "changed.example" || fresh.RuleSets[1].RemoteVariants.Mihomo.URL == "https://changed.example/rules" ||
		fresh.RuleSets[extraIndex].Atoms[0].Value == "changed-extra.example" {
		t.Fatal("built-in pack data is shared")
	}
}

func TestRulePackRejectsLimitsAndNonportableURLs(t *testing.T) {
	for _, test := range []struct {
		name, code string
		change     func(*RulePack)
	}{
		{"version", "UNSUPPORTED_CAPABILITY", func(p *RulePack) { p.SchemaVersion++ }},
		{"object limit", "INVALID_INPUT", func(p *RulePack) {
			for i := 0; i < MaxRulePackSets; i++ {
				p.RuleSets = append(p.RuleSets, RulePackSet{Key: "extra-" + strconv.Itoa(i), Name: "Extra", Atoms: p.RuleSets[0].Atoms})
			}
		}},
		{"atom limit", "INVALID_INPUT", func(p *RulePack) { p.RuleSets[0].Atoms = make([]RuleAtom, 10_001) }},
		{"duplicate key", "INVALID_INPUT", func(p *RulePack) { p.RuleSets = append(p.RuleSets, p.RuleSets[0]) }},
		{"combined sources", "INVALID_INPUT", func(p *RulePack) { p.RuleSets[1].Atoms = p.RuleSets[0].Atoms }},
		{"query token", "INVALID_INPUT", func(p *RulePack) { p.RuleSets[1].RemoteVariants.Mihomo.URL += "?token=example" }},
		{"credentials", "INVALID_INPUT", func(p *RulePack) { p.RuleSets[1].RemoteVariants.Singbox.URL = "https://user:example@example.test/set" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			pack := BuiltinRulePacks()[0]
			test.change(&pack)
			if code := ValidateRulePack(pack).Code(); code != test.code {
				t.Fatalf("got %q, want %q", code, test.code)
			}
		})
	}
}

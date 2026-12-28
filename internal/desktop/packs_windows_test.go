package desktop

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
	"relayloom/locales"
)

func newPackService(t *testing.T) (*ConfigService, string) {
	t.Helper()
	workspace, err := sqlite.OpenWorkspace(t.Context(), filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { workspace.Close() })
	host := NewWorkspaceService(workspace)
	service := NewConfigService(host)
	rp := requireGenerationResult(t, NewPolicyService(host).CreateRoutingPolicy(t.Context(), RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Pack Final", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "final", Name: "Final", Final: true, Outbound: resources.Ref{Kind: "builtin", ID: "DIRECT"}}},
	}}))
	cfg := requireGenerationResult(t, service.Create(t.Context(), ConfigDraft{
		Definition: resources.Configuration{
			Name:             "Pack Target",
			RoutingPolicyRef: rp.ID,
		},
	}))
	return service, cfg.ID
}

func configRuleSets(t *testing.T, ctx context.Context, service *ConfigService, _ string) []resources.RuleSet {
	t.Helper()
	return *requireGenerationResult(t, NewPolicyService(service.workspace).ListRuleSets(ctx))
}

func externalPack() resources.RulePack {
	return resources.RulePack{SchemaVersion: 1, Pack: resources.RulePackMeta{ID: "sample", Region: "custom", Name: "Sample", Description: "Sample rules"},
		RuleSets: []resources.RulePackSet{
			{Key: "domain", Name: "示例域名", Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "example.com"}}},
			{Key: "geo", Name: "中国 IP", Geo: &resources.GeoRule{Kind: "geoip", Code: "cn"}},
		},
	}
}

func TestExternalRulePackImportExportAndDuplicates(t *testing.T) {
	service, configID := newPackService(t)
	ctx := t.Context()
	pack := externalPack()
	plain, err := json.Marshal(pack)
	if err != nil {
		t.Fatal(err)
	}
	preview := requireGenerationResult(t, service.PreviewImportPackJSON(string(plain)))
	request := RulePackCommitRequest{Pack: preview.Pack, SelectedSetKeys: []string{"domain"}}
	original := requireGenerationResult(t, service.CommitImportPack(ctx, request))
	if len(original.SetIDs) != 1 {
		t.Fatalf("selected import: %+v", original)
	}
	request.SelectedSetKeys = []string{"domain", "geo"}
	conflicts := requireGenerationResult(t, service.CommitImportPack(ctx, request))
	if len(conflicts.SetIDs) != 0 || !slices.Equal(conflicts.DuplicateNames, []string{"示例域名"}) || len(configRuleSets(t, ctx, service, configID)) != 1 {
		t.Fatalf("duplicate probe changed the workspace or returned the wrong conflicts: %+v", conflicts)
	}
	request.DuplicateMode = "skip"
	added := requireGenerationResult(t, service.CommitImportPack(ctx, request))
	if len(added.SetIDs) != 1 || len(added.DuplicateNames) != 0 {
		t.Fatalf("skip import: %+v", added)
	}
	skipped := requireGenerationResult(t, service.CommitImportPack(ctx, request))
	if len(skipped.SetIDs)+len(skipped.DuplicateNames) != 0 {
		t.Fatalf("all skipped: %+v", skipped)
	}
	request.DuplicateMode = "copy"
	copied := requireGenerationResult(t, service.CommitImportPack(ctx, request))
	if len(copied.SetIDs) != 2 || slices.Contains(copied.SetIDs, original.SetIDs[0]) || slices.Contains(copied.SetIDs, added.SetIDs[0]) {
		t.Fatalf("copy did not create independent IDs: %+v", copied)
	}
	// The existing copy strategy keeps same-name entries as independent
	// resources; names are display labels, keys are not identity.
	byName := map[string]int{}
	for _, set := range configRuleSets(t, ctx, service, configID) {
		byName[set.Name]++
	}
	if byName["示例域名"] != 2 || byName["中国 IP"] != 2 {
		t.Fatalf("same-name copy strategy changed: %v", byName)
	}
	ids := append(slices.Clone(original.SetIDs), added.SetIDs...)
	result := requireGenerationResult(t, service.ExportRulePack(ctx, RulePackExportRequest{RuleSetIDs: ids}))
	for _, id := range ids {
		if strings.Contains(result.JSON, id) {
			t.Fatal("export leaked a workspace ID")
		}
	}
	exported := requireGenerationResult(t, service.PreviewImportPackJSON(result.JSON)).Pack
	if len(exported.RuleSets) != 2 ||
		exported.RuleSets[0].Key != "set-1" || exported.RuleSets[0].Name != "示例域名" || exported.RuleSets[0].Atoms[0].Value != "example.com" ||
		exported.RuleSets[1].Name != "中国 IP" || exported.RuleSets[1].Geo.Code != "cn" {
		t.Fatalf("round trip: %+v", exported)
	}
}

func TestBuiltinPackImportUsesLocalizedNamesAndWholePack(t *testing.T) {
	service, configID := newPackService(t)
	ctx := t.Context()
	oldLocale := locales.Active()
	locales.SetActive(locales.English)
	t.Cleanup(func() { locales.SetActive(oldLocale) })
	if got := configRuleSets(t, ctx, service, configID); len(got) != 0 {
		t.Fatal("built-in rules were automatically installed")
	}
	if bad := service.CommitImportPack(ctx, RulePackCommitRequest{BuiltinPackID: "builtin-remote", SelectedSetKeys: []string{"lan"}}); bad.OK {
		t.Fatal("partial built-in import accepted")
	}
	request := RulePackCommitRequest{BuiltinPackID: "builtin-remote"}
	first := requireGenerationResult(t, service.CommitImportPack(ctx, request))
	if len(first.SetIDs) != 21 {
		t.Fatalf("built-in import: %+v", first)
	}
	importedByKey := map[string]resources.RuleSet{}
	for _, set := range configRuleSets(t, ctx, service, configID) {
		importedByKey[set.BuiltinKey] = set
	}
	for _, key := range []string{"category-game-platforms-download", "game-download-extra", "category-games"} {
		set, ok := importedByKey[key]
		if !ok || set.Category != "Gaming" || !set.DNSApplicable() {
			t.Fatalf("expected DNS-applicable %s under Gaming category, got %+v (ok=%t)", key, set, ok)
		}
	}
	repeated := requireGenerationResult(t, service.CommitImportPack(ctx, request))
	if len(repeated.SetIDs) != 0 || len(repeated.DuplicateNames) != 21 || !slices.Contains(repeated.DuplicateNames, "CN Domains") || !slices.Contains(repeated.DuplicateNames, "CN IP Ranges") || !slices.Contains(repeated.DuplicateNames, "Game Download CDNs") || !slices.Contains(repeated.DuplicateNames, "Game Download CDN Supplement") {
		t.Fatalf("localized duplicate names: %+v", repeated)
	}
	request.DuplicateMode = "skip"
	if result := requireGenerationResult(t, service.CommitImportPack(ctx, request)); len(result.SetIDs)+len(result.DuplicateNames) != 0 {
		t.Fatal("all duplicates should be skipped")
	}
	request.DuplicateMode = "copy"
	if result := requireGenerationResult(t, service.CommitImportPack(ctx, request)); len(result.SetIDs) != 21 {
		t.Fatal("copy should import the whole pack")
	}
	locales.SetActive(locales.Chinese)
	request.DuplicateMode = ""
	if result := requireGenerationResult(t, service.CommitImportPack(ctx, request)); len(result.SetIDs) != 0 || !slices.Equal(result.DuplicateNames, []string{"Telegram", "X / Twitter", "YouTube", "Netflix", "Disney+", "Spotify", "Google", "Apple", "Microsoft"}) {
		t.Fatalf("unexpected cross-language conflicts: %+v", result)
	}
}

func TestPackPreviewRejectsUnknownFieldsAndOversizedJSON(t *testing.T) {
	service, _ := newPackService(t)
	raw, err := json.Marshal(externalPack())
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"ruleNodes", "routingTemplates", "dnsTemplates", "subscriptionUrl", "proxies"} {
		if result := service.PreviewImportPackJSON(`{"` + field + `":[],` + string(raw[1:])); result.OK {
			t.Errorf("accepted %s", field)
		}
	}
	for _, data := range []string{
		strings.Replace(string(raw), `"atoms":[`, `"members":[],"atoms":[`, 1),
		string(raw) + ` {}`, string(raw) + strings.Repeat(" ", resources.MaxRulePackBytes), string(raw) + "\xff",
	} {
		if result := service.PreviewImportPackJSON(data); result.OK {
			t.Fatal("accepted invalid rule pack")
		}
	}
}

func TestLocalizedBuiltinPackSizes(t *testing.T) {
	oldLocale := locales.Active()
	t.Cleanup(func() { locales.SetActive(oldLocale) })
	for _, language := range []string{locales.Chinese, locales.English} {
		locales.SetActive(language)
		for _, pack := range localizedBuiltinPacks() {
			data, err := json.Marshal(pack)
			atoms := 0
			for _, set := range pack.RuleSets {
				atoms += len(set.Atoms)
			}
			if err != nil || len(data) >= resources.MaxRulePackBytes || !resources.ValidateRulePack(pack).OK() || pack.Pack.Name == "pack."+pack.Pack.ID+".name" {
				t.Fatalf("%s %s is invalid: %d bytes, %v", language, pack.Pack.ID, len(data), err)
			}
			t.Logf("%s %s: %d B, %d sets, %d atoms", language, pack.Pack.ID, len(data), len(pack.RuleSets), atoms)
		}
	}
}

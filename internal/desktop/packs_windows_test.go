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
	service := NewConfigService(NewWorkspaceService(workspace))
	cfg := requireGenerationResult(t, service.Create(t.Context(), ConfigDraft{
		Definition: resources.Configuration{
			Name: "Pack Target",
			Routing: resources.EmbeddedRouting{
				Rules: []resources.RoutingRule{
					{ID: "final", Name: "Final", Outbound: resources.Ref{Kind: "builtin", ID: "DIRECT"}, Final: true},
				},
			},
		},
	}))
	return service, cfg.ID
}

func configRuleSets(t *testing.T, ctx context.Context, service *ConfigService, configID string) []resources.RuleSet {
	t.Helper()
	items := requireGenerationResult(t, service.List(ctx))
	for _, item := range *items {
		if item.ID == configID {
			return item.RuleSets
		}
	}
	t.Fatalf("configuration %s not found", configID)
	return nil
}

func externalPack() resources.RulePack {
	return resources.RulePack{SchemaVersion: 1, Pack: resources.RulePackMeta{ID: "sample", Region: "custom", Name: "Sample", Description: "Sample rules"},
		RuleSets: []resources.RulePackSet{
			{Key: "domain", Name: "Example domains", Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "example.com"}}},
			{Key: "geo", Name: "China IP", Geo: &resources.GeoRule{Kind: "geoip", Code: "cn"}},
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
	request := RulePackCommitRequest{ConfigID: configID, Pack: preview.Pack, SelectedSetKeys: []string{"domain"}}
	original := requireGenerationResult(t, service.CommitImportPack(ctx, request))
	if len(original.SetIDs) != 1 {
		t.Fatalf("selected import: %+v", original)
	}
	request.SelectedSetKeys = []string{"domain", "geo"}
	conflicts := requireGenerationResult(t, service.CommitImportPack(ctx, request))
	if len(conflicts.SetIDs) != 0 || !slices.Equal(conflicts.DuplicateNames, []string{"Example domains"}) || len(configRuleSets(t, ctx, service, configID)) != 1 {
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
	ids := append(slices.Clone(original.SetIDs), added.SetIDs...)
	result := requireGenerationResult(t, service.ExportRulePack(ctx, RulePackExportRequest{ConfigID: configID, RuleSetIDs: ids}))
	for _, id := range ids {
		if strings.Contains(result.JSON, id) {
			t.Fatal("export leaked a workspace ID")
		}
	}
	exported := requireGenerationResult(t, service.PreviewImportPackJSON(result.JSON)).Pack
	if len(exported.RuleSets) != 2 || exported.RuleSets[0].Key != "set-1" || exported.RuleSets[0].Atoms[0].Value != "example.com" || exported.RuleSets[1].Geo.Code != "cn" {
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
	if bad := service.CommitImportPack(ctx, RulePackCommitRequest{ConfigID: configID, BuiltinPackID: "builtin-remote", SelectedSetKeys: []string{"lan"}}); bad.OK {
		t.Fatal("partial built-in import accepted")
	}
	request := RulePackCommitRequest{ConfigID: configID, BuiltinPackID: "builtin-remote"}
	first := requireGenerationResult(t, service.CommitImportPack(ctx, request))
	if len(first.SetIDs) != 18 {
		t.Fatalf("built-in import: %+v", first)
	}
	repeated := requireGenerationResult(t, service.CommitImportPack(ctx, request))
	if len(repeated.SetIDs) != 0 || len(repeated.DuplicateNames) != 18 || !slices.Contains(repeated.DuplicateNames, "Mainland China domains") || !slices.Contains(repeated.DuplicateNames, "Mainland China IP") {
		t.Fatalf("localized duplicate names: %+v", repeated)
	}
	request.DuplicateMode = "skip"
	if result := requireGenerationResult(t, service.CommitImportPack(ctx, request)); len(result.SetIDs)+len(result.DuplicateNames) != 0 {
		t.Fatal("all duplicates should be skipped")
	}
	request.DuplicateMode = "copy"
	if result := requireGenerationResult(t, service.CommitImportPack(ctx, request)); len(result.SetIDs) != 18 {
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
			if err != nil || len(data) >= resources.MaxRulePackBytes || resources.ValidateRulePack(pack) != "" || pack.Pack.Name == "pack."+pack.Pack.ID+".name" {
				t.Fatalf("%s %s is invalid: %d bytes, %v", language, pack.Pack.ID, len(data), err)
			}
			t.Logf("%s %s: %d B, %d sets, %d atoms", language, pack.Pack.ID, len(data), len(pack.RuleSets), atoms)
		}
	}
}

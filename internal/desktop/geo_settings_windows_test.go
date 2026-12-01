package desktop

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"relayloom/internal/application/generation"
	"relayloom/internal/infrastructure/sqlite"
)

func TestWorkspaceGeoSettingsDefaultsValidationAndClearing(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	service := NewWorkspaceService(workspace)
	defer service.ServiceShutdown()
	settings := service.GetSettings(ctx)
	if !settings.OK {
		t.Fatal(settings.Error)
	}
	if settings.Data.Geo != generation.DefaultGeoSettings() {
		t.Fatalf("defaults: %+v", settings.Data.Geo)
	}
	interval := generation.DefaultGeoSettings()
	interval.MihomoGeoUpdateInterval = 900
	result := service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 1440, ExpectedRevision: "0", Geo: &interval})
	if result.OK || result.Error.Code != "INVALID_INPUT" || !slices.ContainsFunc(result.Error.FieldIssues, func(issue FieldIssue) bool {
		return issue.Path == "geo.mihomoGeoUpdateInterval" && issue.Code == "OUT_OF_RANGE"
	}) {
		t.Fatalf("interval: %+v", result)
	}
	badURL := generation.DefaultGeoSettings()
	badURL.MihomoGeoIPURL = "ftp://geo.example/geoip.dat"
	result = service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 1440, ExpectedRevision: "0", Geo: &badURL})
	if result.OK || !slices.ContainsFunc(result.Error.FieldIssues, func(issue FieldIssue) bool {
		return issue.Path == "geo.mihomoGeoIpUrl" && issue.Code == "INVALID_URL"
	}) {
		t.Fatalf("url: %+v", result)
	}
	noPlaceholder := generation.DefaultGeoSettings()
	noPlaceholder.SingboxGeoSiteTemplate = "https://geo.example/geosite.srs"
	result = service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 1440, ExpectedRevision: "0", Geo: &noPlaceholder})
	if result.OK || !slices.ContainsFunc(result.Error.FieldIssues, func(issue FieldIssue) bool {
		return issue.Path == "geo.singboxGeoSiteTemplate"
	}) {
		t.Fatalf("template: %+v", result)
	}
	cleared := generation.DefaultGeoSettings()
	cleared.MihomoGeoUpdateInterval = 12
	cleared.MihomoGeoIPURL = ""
	cleared.MihomoASNURL = ""
	cleared.SingboxGeoSiteTemplate = ""
	result = service.UpdateSettings(ctx, SettingsUpdate{RefreshMinutes: 1440, ExpectedRevision: "0", Geo: &cleared})
	if !result.OK {
		t.Fatalf("save cleared: %+v", result.Error)
	}
	if result.Data.Geo.MihomoGeoIPURL != "" || result.Data.Geo.MihomoASNURL != "" ||
		result.Data.Geo.SingboxGeoSiteTemplate != "" || result.Data.Geo.MihomoGeoUpdateInterval != 12 {
		t.Fatalf("cleared values were not preserved: %+v", result.Data.Geo)
	}
	raw, err := workspace.RuntimeSettings(ctx)
	if err != nil || len(raw) == 0 {
		t.Fatalf("runtime: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded["geo"] == nil {
		t.Fatalf("geo not persisted: %v %v", decoded, err)
	}
	reloaded := service.GetSettings(ctx)
	if !reloaded.OK || reloaded.Data.Geo != result.Data.Geo {
		t.Fatalf("reload: %+v", reloaded.Data.Geo)
	}
}

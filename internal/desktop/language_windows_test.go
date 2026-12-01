package desktop

import (
	"testing"

	"relayloom/internal/infrastructure/sqlite"
	"relayloom/locales"
)

func TestSettingsViewResolvesTheStoredLanguage(t *testing.T) {
	base := sqlite.Settings{RefreshMinutes: 60, SubscriptionPort: 7890, Revision: 7}

	legacy := settingsView(base, runtimeSettings{})
	if legacy.Language != locales.Auto {
		t.Fatalf("a workspace saved before the setting existed must follow the system, got %q", legacy.Language)
	}
	if legacy.EffectiveLanguage != locales.Resolve(locales.Auto) {
		t.Fatalf("auto must resolve to a concrete locale, got %q", legacy.EffectiveLanguage)
	}

	english := settingsView(base, runtimeSettings{Language: locales.English})
	if english.Language != locales.English || english.EffectiveLanguage != locales.English {
		t.Fatalf("an explicit locale must be reported unchanged, got %q / %q", english.Language, english.EffectiveLanguage)
	}

	invalid := settingsView(base, runtimeSettings{Language: "klingon"})
	if invalid.Language != locales.Auto {
		t.Fatalf("an unsupported stored value must fall back to auto, got %q", invalid.Language)
	}
}

func TestProblemKeyCarriesKeyAndParams(t *testing.T) {
	previous := locales.Active()
	locales.SetActive(locales.Chinese)
	t.Cleanup(func() { locales.SetActive(previous) })

	result := problemKey[bool]("INVALID_INPUT", "err.settings.language", nil)
	if result.OK || result.Error == nil {
		t.Fatal("problemKey must build a failure")
	}
	if result.Error.MessageKey != "err.settings.language" {
		t.Fatalf("message key not recorded: %q", result.Error.MessageKey)
	}
	if result.Error.Message == "" || result.Error.Message == result.Error.MessageKey {
		t.Fatalf("message must be rendered for the active locale, got %q", result.Error.Message)
	}
	if result.Error.FieldIssues == nil || result.Error.DiagnosticIDs == nil {
		t.Fatal("problem shapes must stay non-nil so the frontend can map over them")
	}
}

func TestRekeyedFieldIssueStaysTranslatable(t *testing.T) {
	previous := locales.Active()
	locales.SetActive(locales.English)
	t.Cleanup(func() { locales.SetActive(previous) })

	result := problemKey[bool]("INVALID_INPUT", "err.settings.subscriptionPort", nil)
	issue := rekeyFieldIssue("subscriptionPort", "OUT_OF_RANGE", result.Error)
	if issue.Path != "subscriptionPort" || issue.Code != "OUT_OF_RANGE" {
		t.Fatalf("field issue lost its identity: %+v", issue)
	}
	if issue.MessageKey != result.Error.MessageKey || issue.Message != result.Error.Message {
		t.Fatalf("field issue must mirror the problem message: %+v", issue)
	}
}

func TestActivityEntriesKeepTheirKeysAndText(t *testing.T) {
	previous := locales.Active()
	locales.SetActive(locales.Chinese)
	t.Cleanup(func() { locales.SetActive(previous) })

	params := map[string]string{"count": "3"}
	entry := activityEntry("info", "workspace", "tray.open", "app.empty", params)
	if entry.TitleKey != "tray.open" || entry.DetailKey != "app.empty" {
		t.Fatalf("activity entry lost its keys: %+v", entry)
	}
	if entry.Title != locales.T("tray.open", params) || entry.Detail != locales.T("app.empty", params) {
		t.Fatalf("activity entry text must be captured for the active locale: %+v", entry)
	}
	if entry.Params["count"] != "3" {
		t.Fatalf("activity entry lost its params: %+v", entry.Params)
	}

	item := activityItem("tray.open", "app.empty", nil, "ok")
	if item.LabelKey != "tray.open" || item.ValueKey != "app.empty" {
		t.Fatalf("activity item lost its keys: %+v", item)
	}
	if item.Label == "" || item.Value == "" {
		t.Fatalf("activity item must fill both texts: %+v", item)
	}

	// A log recorded before the dictionary existed has no keys and must keep
	// showing the text it captured.
	legacy := ActivityLogEntry{Title: "旧标题", Detail: "旧详情"}
	if legacy.TitleKey != "" || legacy.Title != "旧标题" {
		t.Fatalf("legacy entries must keep their saved text: %+v", legacy)
	}
}

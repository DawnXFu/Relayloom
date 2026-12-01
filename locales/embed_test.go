package locales

import (
	"reflect"
	"strings"
	"testing"
)

// everyKey lists the union of both dictionaries so a key added to one locale
// and forgotten in the other fails here instead of shipping as a raw key.
func everyKey(t *testing.T) []string {
	t.Helper()
	zh := Keys(Chinese)
	en := Keys(English)
	if len(zh) == 0 || len(en) == 0 {
		t.Fatalf("dictionaries failed to load (zh=%d en=%d)", len(zh), len(en))
	}
	seen := map[string]bool{}
	union := make([]string, 0, len(zh)+len(en))
	for _, list := range [][]string{zh, en} {
		for _, key := range list {
			if !seen[key] {
				seen[key] = true
				union = append(union, key)
			}
		}
	}
	return union
}

func TestDictionariesHaveIdenticalKeys(t *testing.T) {
	zh := Keys(Chinese)
	en := Keys(English)
	if !reflect.DeepEqual(zh, en) {
		missingInEnglish := difference(zh, en)
		missingInChinese := difference(en, zh)
		t.Fatalf("locale key sets differ: missing in en-US %v, missing in zh-CN %v", missingInEnglish, missingInChinese)
	}
}

func TestTranslationsCarryIdenticalPlaceholders(t *testing.T) {
	for _, key := range everyKey(t) {
		zh, zhOK := Lookup(Chinese, key)
		en, enOK := Lookup(English, key)
		if !zhOK || !enOK {
			t.Fatalf("%q must exist in both locales (zh=%v en=%v)", key, zhOK, enOK)
		}
		if !reflect.DeepEqual(Placeholders(zh), Placeholders(en)) {
			t.Errorf("%q placeholders differ: zh=%v en=%v", key, Placeholders(zh), Placeholders(en))
		}
		if zh == "" && !strings.HasSuffix(key, ".action") {
			t.Errorf("%q has an empty Chinese value", key)
		}
		if en == "" && !strings.HasSuffix(key, ".action") {
			t.Errorf("%q has an empty English value", key)
		}
	}
}

func TestTranslateInterpolatesAndFallsBack(t *testing.T) {
	if got := Translate(Chinese, "tray.open", nil); got != "打开 Relayloom" {
		t.Fatalf("zh tray.open = %q", got)
	}
	if got := Translate(English, "tray.open", nil); got != "Open Relayloom" {
		t.Fatalf("en tray.open = %q", got)
	}
	// A key that only exists in the primary locale must still render instead of
	// leaking an empty label.
	if got := Translate(English, "definitely.missing.key", nil); got != "definitely.missing.key" {
		t.Fatalf("missing key should degrade to itself, got %q", got)
	}
	if got := Translate(Chinese, "err.settings.language", map[string]string{"unused": "x"}); got == "" {
		t.Fatal("interpolation dropped the message")
	}
}

func TestLanguagePreferenceValidationAndResolution(t *testing.T) {
	for _, language := range []string{Auto, Chinese, English} {
		if !ValidLanguage(language) {
			t.Errorf("%q should be an accepted preference", language)
		}
	}
	for _, language := range []string{"", "zh", "en", "fr-FR", "ZH-CN", "system"} {
		if ValidLanguage(language) {
			t.Errorf("%q must be rejected as a stored preference", language)
		}
	}
	if Resolve(English) != English || Resolve(Chinese) != Chinese {
		t.Fatal("an explicit locale must resolve to itself")
	}
	if got := Resolve(Auto); got != Chinese && got != English {
		t.Fatalf("auto resolved to %q", got)
	}
	if got := Resolve("fr-FR"); got != Chinese && got != English {
		t.Fatalf("an unknown preference resolved to %q", got)
	}
}

func TestNormalizeMapsLanguageTags(t *testing.T) {
	cases := map[string]string{
		"zh-Hans-CN": Chinese, "zh-TW": Chinese, "ZH": Chinese,
		"en-GB": English, "en": English, "ja-JP": English, "": Default,
	}
	for tag, want := range cases {
		if got := Normalize(tag); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", tag, got, want)
		}
	}
}

func TestActiveLocaleIgnoresUnsupportedValues(t *testing.T) {
	previous := Active()
	t.Cleanup(func() { SetActive(previous) })
	SetActive(English)
	if Active() != English {
		t.Fatal("SetActive must accept a supported locale")
	}
	SetActive("klingon")
	if Active() != English {
		t.Fatal("SetActive must ignore an unsupported locale")
	}
}

func difference(left, right []string) []string {
	set := map[string]bool{}
	for _, value := range right {
		set[value] = true
	}
	var out []string
	for _, value := range left {
		if !set[value] {
			out = append(out, value)
		}
	}
	return out
}

// Package locales is the single source of truth for every user-facing string
// that the Go side renders: tray menu, native dialogs, structured problem
// messages and the shared dictionary consumed by the frontend.
//
// The two JSON files are embedded so the packaged binary never depends on
// files next to the executable, and the same files are imported directly by
// the React build (see frontend/src/shared/i18n.ts).
package locales

import (
	"embed"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	// Auto lets the application follow the operating system language.
	Auto = "auto"
	// Chinese is the primary locale and the fallback for every missing key.
	Chinese = "zh-CN"
	// English is the secondary locale.
	English = "en-US"
	// Default is the locale used when nothing else is known.
	Default = Chinese
)

//go:embed zh-CN.json en-US.json
var files embed.FS

var (
	loadOnce     sync.Once
	loadErr      error
	dictionaries map[string]map[string]string
	current      atomic.Value // string
)

func load() {
	dictionaries = make(map[string]map[string]string, 2)
	for _, locale := range []string{Chinese, English} {
		raw, err := files.ReadFile(locale + ".json")
		if err != nil {
			loadErr = err
			return
		}
		var values map[string]string
		if err := json.Unmarshal(raw, &values); err != nil {
			loadErr = err
			return
		}
		dictionaries[locale] = values
	}
}

func init() {
	current.Store(Default)
}

// Supported reports whether the value names a locale shipped with the build.
func Supported(locale string) bool {
	switch locale {
	case Chinese, English:
		return true
	}
	return false
}

// ValidLanguage accepts the stored preference: "auto" or a supported locale.
func ValidLanguage(language string) bool {
	return language == Auto || Supported(language)
}

// Normalize maps a free-form language tag to a supported locale. Anything that
// is not Chinese resolves to English so an unknown tag never silently renders
// Chinese to a non-Chinese reader.
func Normalize(tag string) string {
	value := strings.ToLower(strings.TrimSpace(tag))
	if strings.HasPrefix(value, "zh") {
		return Chinese
	}
	if value == "" {
		return Default
	}
	return English
}

// Resolve turns a stored preference into the locale that is actually rendered.
func Resolve(language string) string {
	if Supported(language) {
		return language
	}
	return systemLocale()
}

// Active returns the locale currently used for backend-rendered text.
func Active() string {
	if value, ok := current.Load().(string); ok && Supported(value) {
		return value
	}
	return Default
}

// SetActive records the locale used for backend-rendered text.
func SetActive(locale string) {
	if Supported(locale) {
		current.Store(locale)
	}
}

// Lookup returns the raw template for one key in one locale.
func Lookup(locale, key string) (string, bool) {
	loadOnce.Do(load)
	if loadErr != nil {
		return "", false
	}
	if values, ok := dictionaries[locale]; ok {
		if value, ok := values[key]; ok {
			return value, true
		}
	}
	return "", false
}

// Keys lists every key of a locale in sorted order.
func Keys(locale string) []string {
	loadOnce.Do(load)
	values := dictionaries[locale]
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Translate renders one key in one locale, substituting {name} placeholders.
// A key missing from the requested locale falls back to Chinese and finally to
// the key itself, so a missing translation degrades to a visible key instead
// of an empty label.
func Translate(locale, key string, params map[string]string) string {
	if template, ok := Lookup(locale, key); ok {
		return substitute(template, params)
	}
	if template, ok := Lookup(Default, key); ok {
		return substitute(template, params)
	}
	return key
}

// T renders one key in the active locale.
func T(key string, params map[string]string) string {
	return Translate(Active(), key, params)
}

func substitute(template string, params map[string]string) string {
	if len(params) == 0 || !strings.Contains(template, "{") {
		return template
	}
	replacer := make([]string, 0, len(params)*2)
	for name, value := range params {
		replacer = append(replacer, "{"+name+"}", value)
	}
	return strings.NewReplacer(replacer...).Replace(template)
}

// Placeholders returns the interpolation names used by a template.
func Placeholders(template string) []string {
	var names []string
	for index := 0; index < len(template); index++ {
		if template[index] != '{' {
			continue
		}
		end := strings.IndexByte(template[index:], '}')
		if end < 0 {
			break
		}
		name := template[index+1 : index+end]
		if name != "" && !strings.ContainsAny(name, "{ \t") {
			names = append(names, name)
		}
		index += end
	}
	sort.Strings(names)
	return names
}

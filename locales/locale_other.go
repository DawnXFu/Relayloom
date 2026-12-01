//go:build !windows

package locales

func systemLocale() string {
	return Default
}

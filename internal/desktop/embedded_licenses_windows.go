package desktop

import (
	_ "embed"
	"strings"
)

//go:embed embedded_licenses/LICENSE
var embeddedLicenseText string

//go:embed embedded_licenses/THIRD_PARTY_LICENSES.md
var embeddedThirdPartyLicensesText string

// embeddedLicenseBundle returns the license text compiled into the binary by
// the Windows build/packaging scripts. In an uninjected development checkout
// both embedded placeholders are empty and callers fall back to disk/notice.
func embeddedLicenseBundle() (string, bool) {
	return formatEmbeddedLicenses(embeddedLicenseText, embeddedThirdPartyLicensesText)
}

func formatEmbeddedLicenses(own, thirdParty string) (string, bool) {
	own = strings.TrimSpace(own)
	thirdParty = strings.TrimSpace(thirdParty)
	if own == "" && thirdParty == "" {
		return "", false
	}
	var parts []string
	if own != "" {
		parts = append(parts, "# Relayloom License (MPL-2.0)\n\n"+own)
	}
	if thirdParty != "" {
		parts = append(parts, thirdParty)
	}
	return strings.Join(parts, "\n\n---\n\n"), true
}

package delivery

import (
	"strings"
	"unicode"
)

// Format is how one target output format leaves the workspace: the file
// extension an export is saved with, the media type a subscription serves, and
// the format the delivery reads back from the definition.
//
// The extension and the media type are protocol facts of the workspace, not of
// the desktop: the loopback listener, the save dialog and a future command or
// mobile host all deliver the same bytes under the same name.
type Format struct {
	Format    string
	Extension string
	Media     string
}

// FormatFor resolves the delivery shape of a target format. An unknown format
// has nothing to deliver, so it reports false instead of guessing a name.
func FormatFor(format string) (Format, bool) {
	switch format {
	case "uri_base64":
		return Format{Format: format, Extension: ".txt", Media: "text/plain; charset=utf-8"}, true
	case "mihomo":
		return Format{Format: format, Extension: ".yaml", Media: "application/yaml; charset=utf-8"}, true
	case "singbox":
		return Format{Format: format, Extension: ".json", Media: "application/json; charset=utf-8"}, true
	}
	return Format{}, false
}

// Filename is the name an artifact of this format is saved or downloaded as:
// the configuration name with every character a file name cannot carry
// replaced, and the format's extension appended.
func (f Format) Filename(configName string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', ';':
			return '_'
		}
		return r
	}, strings.TrimSpace(configName))
	cleaned = strings.Trim(cleaned, ". ")
	if cleaned == "" {
		cleaned = "Relayloom"
	}
	return cleaned + f.Extension
}

package desktop

import "relayloom/locales"

// targetFormatLabel names one published format wherever the transport shows it:
// the generated-artifact activity row and the save dialog's file filter. Product
// names such as "Mihomo YAML" stay untranslated; only the node-list format has a
// dictionary entry.
func targetFormatLabel(format string) string {
	switch format {
	case "mihomo":
		return "Mihomo YAML"
	case "singbox":
		return "sing-box JSON"
	case "uri_base64":
		return locales.T("delivery.formatNodes", nil)
	}
	return format
}

// targetFormatLabelKey carries the dictionary key for the labels that
// translate; product names such as "Mihomo YAML" stay as they are.
func targetFormatLabelKey(format string) string {
	if format == "uri_base64" {
		return "delivery.formatNodes"
	}
	return ""
}

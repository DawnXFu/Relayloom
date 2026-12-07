package resources

const DnsPackSchemaVersion = 1

// DnsPackMeta describes a portable DNS preset pack. Region is an open tag
// (e.g. "CN", "JP", "global") so regional or user-defined packs can be added
// without changing the schema or UI.
type DnsPackMeta struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Region      string `json:"region,omitempty"`
	Version     string `json:"version,omitempty"`
	Author      string `json:"author,omitempty"`
	License     string `json:"license,omitempty"`
	SourceURL   string `json:"sourceUrl,omitempty"`
}

// DnsPreset is a single DNS server template inside a DnsPack.
// OutboundHint is semantic ("direct" | "proxy") rather than region-hardcoded.
type DnsPreset struct {
	Key          string `json:"key"`
	Name         string `json:"name"`
	Category     string `json:"category,omitempty"`
	Protocol     string `json:"protocol"`
	Address      string `json:"address"`
	OutboundHint string `json:"outboundHint,omitempty"`
	Description  string `json:"description,omitempty"`
}

// DnsPack is a portable collection of DNS server presets.
type DnsPack struct {
	SchemaVersion int         `json:"schemaVersion"`
	Pack          DnsPackMeta `json:"pack"`
	Presets       []DnsPreset `json:"presets"`
}

// BuiltinDnsPacks returns the built-in DNS preset packs. Names, descriptions
// and categories carry dictionary keys resolved by the desktop service.
// Every default preset uses an IP-literal endpoint so it requires no bootstrap
// resolver and compiles cleanly under both Mihomo and Sing-box.
func BuiltinDnsPacks() []DnsPack {
	return []DnsPack{
		{
			SchemaVersion: DnsPackSchemaVersion,
			Pack: DnsPackMeta{
				ID:          "builtin-dns-cn",
				Name:        "dnspack.builtin-cn.name",
				Description: "dnspack.builtin-cn.description",
				Region:      "CN",
				Author:      "Relayloom",
			},
			Presets: []DnsPreset{
				{
					Key:          "alidns-doh",
					Name:         "dnspack.preset.alidns-doh.name",
					Category:     "dnspack.group.cnDirect",
					Protocol:     "https",
					Address:      "223.5.5.5/dns-query",
					OutboundHint: "direct",
					Description:  "dnspack.preset.alidns-doh.desc",
				},
				{
					Key:          "dnspod-doh",
					Name:         "dnspack.preset.dnspod-doh.name",
					Category:     "dnspack.group.cnDirect",
					Protocol:     "https",
					Address:      "1.12.12.12/dns-query",
					OutboundHint: "direct",
					Description:  "dnspack.preset.dnspod-doh.desc",
				},
				{
					Key:          "alidns-udp",
					Name:         "dnspack.preset.alidns-udp.name",
					Category:     "dnspack.group.cnDirect",
					Protocol:     "udp",
					Address:      "223.5.5.5",
					OutboundHint: "direct",
					Description:  "dnspack.preset.alidns-udp.desc",
				},
				{
					Key:          "dnspod-udp",
					Name:         "dnspack.preset.dnspod-udp.name",
					Category:     "dnspack.group.cnDirect",
					Protocol:     "udp",
					Address:      "119.29.29.29",
					OutboundHint: "direct",
					Description:  "dnspack.preset.dnspod-udp.desc",
				},
				{
					Key:          "cloudflare-doh",
					Name:         "dnspack.preset.cloudflare-doh.name",
					Category:     "dnspack.group.globalEncrypted",
					Protocol:     "https",
					Address:      "1.1.1.1/dns-query",
					OutboundHint: "proxy",
					Description:  "dnspack.preset.cloudflare-doh.desc",
				},
				{
					Key:          "google-doh",
					Name:         "dnspack.preset.google-doh.name",
					Category:     "dnspack.group.globalEncrypted",
					Protocol:     "https",
					Address:      "8.8.8.8/dns-query",
					OutboundHint: "proxy",
					Description:  "dnspack.preset.google-doh.desc",
				},
				{
					Key:          "quad9-doh",
					Name:         "dnspack.preset.quad9-doh.name",
					Category:     "dnspack.group.globalEncrypted",
					Protocol:     "https",
					Address:      "9.9.9.9/dns-query",
					OutboundHint: "proxy",
					Description:  "dnspack.preset.quad9-doh.desc",
				},
				{
					Key:          "cloudflare-dot",
					Name:         "dnspack.preset.cloudflare-dot.name",
					Category:     "dnspack.group.globalEncrypted",
					Protocol:     "tls",
					Address:      "1.1.1.1:853",
					OutboundHint: "proxy",
					Description:  "dnspack.preset.cloudflare-dot.desc",
				},
			},
		},
	}
}

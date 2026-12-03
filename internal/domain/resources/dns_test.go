package resources

import "testing"

func TestDNSRequiresExplicitBootstrapAndRejectsCycles(t *testing.T) {
	direct := Ref{Kind: "builtin", ID: "DIRECT"}
	scope := Scope{}
	dns := EmbeddedDNS{
		Enabled:           true,
		DefaultResolverID: "primary",
		Resolvers: []DNSResolver{
			{ID: "primary", Name: "Primary", Protocol: "https", Address: "dns.example/dns-query", Outbound: direct},
			{ID: "bootstrap", Name: "Bootstrap", Protocol: "udp", Address: "192.0.2.53", Outbound: direct},
		},
	}
	if got := validateEmbeddedDNS(dns, EmbeddedDNS{}, nil, scope); got != "DNS_BOOTSTRAP_REQUIRED" {
		t.Fatal(got)
	}
	dns.Resolvers[0].BootstrapID = "bootstrap"
	if got := validateEmbeddedDNS(dns, EmbeddedDNS{}, nil, scope); got != "" {
		t.Fatal(got)
	}
	dns.Resolvers[1].BootstrapID = "primary"
	if got := validateEmbeddedDNS(dns, EmbeddedDNS{}, nil, scope); got != "DNS_BOOTSTRAP_CYCLE" {
		t.Fatal(got)
	}
}

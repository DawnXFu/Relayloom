package resources

import "testing"

func TestDNSRequiresExplicitBootstrapAndRejectsCycles(t *testing.T) {
	dns := DNSDefinition{
		Enabled:           true,
		DefaultResolverID: "primary",
		Resolvers: []DNSResolver{
			{ID: "primary", Name: "Primary", Protocol: "https", Address: "dns.example/dns-query", OutboundReq: "builtin:DIRECT"},
			{ID: "bootstrap", Name: "Bootstrap", Protocol: "udp", Address: "192.0.2.53", OutboundReq: "builtin:DIRECT"},
		},
	}
	if got := ValidateDNSDefinition(dns, nil, DNSDefinitionOptions{}); got.Code() != "DNS_BOOTSTRAP_REQUIRED" {
		t.Fatal(got)
	}
	dns.Resolvers[0].BootstrapID = "bootstrap"
	if got := ValidateDNSDefinition(dns, nil, DNSDefinitionOptions{}); !got.OK() {
		t.Fatal(got)
	}
	dns.Resolvers[1].BootstrapID = "primary"
	if got := ValidateDNSDefinition(dns, nil, DNSDefinitionOptions{}); got.Code() != "DNS_BOOTSTRAP_CYCLE" {
		t.Fatal(got)
	}
}

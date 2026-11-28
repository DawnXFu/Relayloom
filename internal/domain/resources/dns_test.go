package resources

import "testing"

func TestDNSRequiresExplicitBootstrapAndRejectsCycles(t *testing.T) {
	graph := RuleGraph{}
	policy := DNSPolicy{
		Name: "DNS", DefaultResolverID: "primary",
		Requirements: []DNSRequirement{{ID: "out", Name: "Exit"}},
		Resolvers: []DNSResolver{
			{ID: "primary", Name: "Primary", Protocol: "https", Address: "dns.example/dns-query", RequirementID: "out"},
			{ID: "bootstrap", Name: "Bootstrap", Protocol: "udp", Address: "192.0.2.53", RequirementID: "out"},
		},
	}
	if got := graph.ValidateDNS(policy, nil); got != "DNS_BOOTSTRAP_REQUIRED" {
		t.Fatal(got)
	}
	policy.Resolvers[0].BootstrapID = "bootstrap"
	if got := graph.ValidateDNS(policy, nil); got != "" {
		t.Fatal(got)
	}
	policy.Resolvers[1].BootstrapID = "primary"
	if got := graph.ValidateDNS(policy, nil); got != "DNS_BOOTSTRAP_CYCLE" {
		t.Fatal(got)
	}
}

package resources

import (
	"slices"
	"testing"
)

func TestValidateSelfContainedConfiguration(t *testing.T) {
	catalog := WorkspaceCatalog{
		Identities: map[string]Identity{
			"src-1":  {Kind: "source"},
			"node-1": {Kind: "proxy_node", Owner: "src-1"},
			"def-1":  {Kind: "connection_definition", Owner: "node-1"},
		},
		SourceNodes: map[string][]string{"src-1": {"node-1"}},
	}
	direct := Ref{Kind: "builtin", ID: "DIRECT"}
	groupRef := Ref{Kind: "group", ID: "grp-1"}
	cfg := Configuration{
		ID:    "cfg-1",
		Name:  "Main",
		Scope: []Ref{{Kind: "source", ID: "src-1"}},
		Groups: []Group{
			{ID: "grp-1", Name: "Auto", Mode: "urltest", Members: []Ref{{Kind: "source", ID: "src-1"}}},
		},
		RuleSets: []RuleSet{
			{ID: "rs-1", Name: "Domains", SourceKind: "manual", Atoms: []RuleAtom{{Kind: "suffix", Value: "example.com"}}},
			{ID: "rs-ip", Name: "IPs", SourceKind: "manual", Atoms: []RuleAtom{{Kind: "cidr", Value: "10.0.0.0/8"}}},
		},
		Routing: EmbeddedRouting{
			Rules: []RoutingRule{
				{ID: "r-1", Name: "Direct", RuleSetIDs: []string{"rs-1"}, Outbound: direct},
				{ID: "r-final", Name: "Fallback", Outbound: groupRef, Final: true},
			},
		},
		DNS: EmbeddedDNS{
			Enabled:           true,
			DefaultResolverID: "dns-1",
			Resolvers: []DNSResolver{
				{ID: "dns-1", Name: "Local", Protocol: "udp", Address: "1.1.1.1", Outbound: direct},
			},
			Matches: []DNSMatch{
				{RuleSetID: "rs-1", ResolverID: "dns-1"},
			},
		},
		Targets: []Target{{ID: "tgt-1", Format: "mihomo"}},
		ConnectionPreferences: []ConnectionPreference{
			{TargetID: "tgt-1", NodeID: "node-1", DefinitionID: "def-1"},
		},
	}

	if code := ValidateConfiguration(catalog, cfg, nil); code != "" {
		t.Fatalf("expected valid configuration, got %s", code)
	}

	// Scope rejects group refs
	badScope := cfg
	badScope.Scope = []Ref{groupRef}
	if code := ValidateConfiguration(catalog, badScope, nil); code != "INVALID_REFERENCE" {
		t.Fatalf("expected INVALID_REFERENCE for group in scope, got %s", code)
	}

	// DNS inapplicable rule set rejected when DNS enabled, ignored when disabled
	badDNS := cfg
	badDNS.DNS.Matches = []DNSMatch{{RuleSetID: "rs-ip", ResolverID: "dns-1"}}
	if code := ValidateConfiguration(catalog, badDNS, nil); code != "DNS_RULE_INAPPLICABLE" {
		t.Fatalf("expected DNS_RULE_INAPPLICABLE, got %s", code)
	}
	badDNS.DNS.Enabled = false
	if code := ValidateConfiguration(catalog, badDNS, nil); code != "" {
		t.Fatalf("expected disabled DNS to skip validation, got %s", code)
	}

	// Missing final routing rule rejected
	badRouting := cfg
	badRouting.Routing.Rules = []RoutingRule{{ID: "r-1", Name: "Direct", RuleSetIDs: []string{"rs-1"}, Outbound: direct}}
	if code := ValidateConfiguration(catalog, badRouting, nil); code != "INVALID_CLASSIFICATION" {
		t.Fatalf("expected INVALID_CLASSIFICATION, got %s", code)
	}

	// Pre-existing dangling RuleSetIDs (left by delete-resource) do not block unrelated edits.
	priorWithDeleted := cfg
	dangling := cfg
	dangling.RuleSets = []RuleSet{cfg.RuleSets[1]} // rs-1 deleted
	if code := ValidateConfiguration(catalog, dangling, &priorWithDeleted); code != "" {
		t.Fatalf("expected existing dangling rule set reference to be allowed, got %s", code)
	}

	// Newly added missing RuleSetID in routing or DNS must still be rejected.
	newRoutingRef := dangling
	newRoutingRef.Routing.Rules = []RoutingRule{
		{ID: "r-1", Name: "Direct", RuleSetIDs: []string{"rs-1", "rs-missing"}, Outbound: direct},
		cfg.Routing.Rules[1],
	}
	if code := ValidateConfiguration(catalog, newRoutingRef, &priorWithDeleted); code != "INVALID_REFERENCE" {
		t.Fatalf("expected INVALID_REFERENCE for newly added missing routing ruleSetId, got %s", code)
	}
	newDNSRef := dangling
	newDNSRef.DNS.Matches = append(slices.Clone(dangling.DNS.Matches), DNSMatch{RuleSetID: "rs-missing", ResolverID: "dns-1"})
	if code := ValidateConfiguration(catalog, newDNSRef, &priorWithDeleted); code != "INVALID_REFERENCE" {
		t.Fatalf("expected INVALID_REFERENCE for newly added missing DNS ruleSetId, got %s", code)
	}
}

package resources

import "testing"

// validationFixture is a small valid draft that each case breaks in one place.
func validationFixture() (WorkspaceCatalog, Configuration) {
	catalog := WorkspaceCatalog{
		Identities: map[string]Identity{
			"src-1":  {Kind: "source"},
			"node-1": {Kind: "proxy_node", Owner: "src-1"},
			"def-1":  {Kind: "connection_definition", Owner: "node-1"},
		},
		SourceNodes: map[string][]string{"src-1": {"node-1"}},
	}
	config := Configuration{
		ID:    "cfg-1",
		Name:  "Main",
		Scope: []Ref{{Kind: "source", ID: "src-1"}},
		Groups: []Group{
			{ID: "grp-1", Name: "Auto", Mode: "urltest", Members: []Ref{{Kind: "source", ID: "src-1"}}},
		},
		CategoryBindings: map[string]Ref{"r-1": {Kind: "builtin", ID: "DIRECT"}},
		ResolverOutboundBindings: map[string]Ref{
			"dns-1": {Kind: "builtin", ID: "DIRECT"},
		},
		Targets:               []Target{{ID: "tgt-1", Format: "mihomo"}},
		ConnectionPreferences: []ConnectionPreference{{TargetID: "tgt-1", NodeID: "node-1", DefinitionID: "def-1"}},
	}
	return catalog, config
}

func assertSharedField(t *testing.T, result ValidationResult, wantCode, wantPath string) {
	t.Helper()
	if result.OK() {
		t.Fatalf("expected %s at %s, validation passed", wantCode, wantPath)
	}
	if result.Code() != wantCode {
		t.Fatalf("expected code %s, got %+v", wantCode, result.Issues)
	}
	issue, ok := result.First()
	if !ok || issue.Path != wantPath {
		t.Fatalf("expected path %s, got %+v", wantPath, result.Issues)
	}
}

func TestValidateConfigurationReportsTheExactField(t *testing.T) {
	catalog, config := validationFixture()
	if result := ValidateConfiguration(catalog, config, ConfigurationOptions{}); !result.OK() {
		t.Fatalf("fixture must be valid: %+v", result.Issues)
	}
	blank := config
	blank.Name = " "
	assertSharedField(t, ValidateConfiguration(catalog, blank, ConfigurationOptions{}), "INVALID_INPUT", "name")

	outOfScope := config
	outOfScope.Scope = []Ref{{Kind: "source", ID: "src-missing"}}
	assertSharedField(t, ValidateConfiguration(catalog, outOfScope, ConfigurationOptions{}), "INVALID_REFERENCE", "scope[0]")

	missingGroup := config
	missingGroup.CategoryBindings = map[string]Ref{"r-1": {Kind: "group", ID: "grp-missing"}}
	assertSharedField(t, ValidateConfiguration(catalog, missingGroup, ConfigurationOptions{}), "INVALID_BINDING", `categoryBindings["r-1"]`)

	badTarget := config
	badTarget.Targets = []Target{{ID: "tgt-1", Format: "unknown"}}
	assertSharedField(t, ValidateConfiguration(catalog, badTarget, ConfigurationOptions{}), "INVALID_TARGET", "targets[0].format")

	badPreference := config
	badPreference.ConnectionPreferences = []ConnectionPreference{{TargetID: "tgt-1", NodeID: "node-1", DefinitionID: "def-missing"}}
	assertSharedField(t, ValidateConfiguration(catalog, badPreference, ConfigurationOptions{}), "INVALID_CONNECTION_PREFERENCE", "connectionPreferences[0].definitionId")
}

func TestValidateConfigurationToleratesOnlyUnchangedHistoricalReferences(t *testing.T) {
	catalog, config := validationFixture()
	// A rule set that vanished after the draft was saved stays accepted while
	// the reference is unchanged, but a newly typed one must be rejected.
	config.CategoryBindings = map[string]Ref{"r-gone": {Kind: "rule_set", ID: "set-missing"}}
	assertSharedField(t, ValidateConfiguration(catalog, config, ConfigurationOptions{}), "INVALID_BINDING", `categoryBindings["r-gone"]`)
	if result := ValidateConfiguration(catalog, config, ConfigurationOptions{Previous: &config}); !result.OK() {
		t.Fatalf("unchanged historical reference must be tolerated: %+v", result.Issues)
	}
	newlyTyped := config
	newlyTyped.CategoryBindings = map[string]Ref{"r-new": {Kind: "rule_set", ID: "set-missing"}}
	assertSharedField(t, ValidateConfiguration(catalog, newlyTyped, ConfigurationOptions{Previous: &config}), "INVALID_BINDING", `categoryBindings["r-new"]`)
}

func TestValidateDnsPolicyReportsGranularCodesAndPaths(t *testing.T) {
	policy := DnsPolicy{
		ID: "dp-1", Name: "DNS", Mode: DNSLocal,
		LocalDNS: DNSDefinition{
			Enabled:           true,
			DefaultResolverID: "primary",
			Resolvers: []DNSResolver{
				{ID: "primary", Name: "Primary", Protocol: "https", Address: "dns.example/dns-query", OutboundReq: "builtin:DIRECT"},
				{ID: "bootstrap", Name: "Bootstrap", Protocol: "udp", Address: "192.0.2.53", OutboundReq: "builtin:DIRECT"},
			},
		},
	}
	policy.LocalDNS.Resolvers[0].BootstrapID = "bootstrap"
	if result := ValidateDnsPolicy(policy, nil, DnsPolicyOptions{}); !result.OK() {
		t.Fatalf("fixture must be valid: %+v", result.Issues)
	}
	badAddress := policy
	badAddress.LocalDNS.Resolvers = append([]DNSResolver(nil), policy.LocalDNS.Resolvers...)
	badAddress.LocalDNS.Resolvers[1].Address = "udp://"
	assertSharedField(t, ValidateDnsPolicy(badAddress, nil, DnsPolicyOptions{}), "INVALID_DNS_ADDRESS", "localDns.resolvers[1].address")

	missingBootstrap := policy
	missingBootstrap.LocalDNS.Resolvers = append([]DNSResolver(nil), policy.LocalDNS.Resolvers...)
	missingBootstrap.LocalDNS.Resolvers[0].BootstrapID = ""
	assertSharedField(t, ValidateDnsPolicy(missingBootstrap, nil, DnsPolicyOptions{}), "DNS_BOOTSTRAP_REQUIRED", "localDns.resolvers[0].bootstrapId")

	cycle := policy
	cycle.LocalDNS.Resolvers = append([]DNSResolver(nil), policy.LocalDNS.Resolvers...)
	cycle.LocalDNS.Resolvers[1].BootstrapID = "primary"
	assertSharedField(t, ValidateDnsPolicy(cycle, nil, DnsPolicyOptions{}), "DNS_BOOTSTRAP_CYCLE", "localDns.resolvers[0].bootstrapId")

	noDefault := policy
	noDefault.LocalDNS.DefaultResolverID = ""
	assertSharedField(t, ValidateDnsPolicy(noDefault, nil, DnsPolicyOptions{}), "DEFAULT_DNS_RESOLVER_REQUIRED", "localDns.defaultResolverId")
}

func TestValidateRuleSetAndPackReportPaths(t *testing.T) {
	set := RuleSet{ID: "set-1", Name: "Set", SourceKind: "remote"}
	assertSharedField(t, ValidateRuleSet(set), "INVALID_INPUT", "remote")

	pack := RulePack{SchemaVersion: 1, Pack: RulePackMeta{ID: "pack-1", Region: "cn", Name: "Pack", Description: "desc"},
		RuleSets: []RulePackSet{{Key: "a", Name: "A", Atoms: []RuleAtom{{Kind: "domain", Value: "example.test"}}}}}
	if result := ValidateRulePack(pack); !result.OK() {
		t.Fatalf("fixture must be valid: %+v", result.Issues)
	}
	pack.RuleSets[0].Key = ""
	assertSharedField(t, ValidateRulePack(pack), "INVALID_INPUT", "ruleSets[0].key")
}

package resources

import (
	"errors"
	"reflect"
	"slices"
	"testing"
)

func TestValidateConfigurationAndBindings(t *testing.T) {
	catalog := WorkspaceCatalog{
		Identities: map[string]Identity{
			"src-1":  {Kind: "source"},
			"node-1": {Kind: "proxy_node", Owner: "src-1"},
			"def-1":  {Kind: "connection_definition", Owner: "node-1"},
		},
		SourceNodes: map[string][]string{"src-1": {"node-1"}},
	}
	direct := Ref{Kind: "builtin", ID: "DIRECT"}
	reject := Ref{Kind: "builtin", ID: "REJECT"}
	groupRef := Ref{Kind: "group", ID: "grp-1"}
	cfg := Configuration{
		ID:    "cfg-1",
		Name:  "Main",
		Scope: []Ref{{Kind: "source", ID: "src-1"}},
		Groups: []Group{
			{ID: "grp-1", Name: "Auto", Mode: "urltest", Members: []Ref{{Kind: "source", ID: "src-1"}}},
		},
		RoutingPolicyRef: "rp-1",
		CategoryBindings: map[string]Ref{
			"r-1":     direct,
			"r-final": groupRef,
		},
		DnsPolicyRef: "dp-1",
		ResolverOutboundBindings: map[string]Ref{
			"dns-1": direct,
		},
		Targets: []Target{{ID: "tgt-1", Format: "mihomo"}},
		ConnectionPreferences: []ConnectionPreference{
			{TargetID: "tgt-1", NodeID: "node-1", DefinitionID: "def-1"},
		},
	}

	if result := ValidateConfiguration(catalog, cfg, ConfigurationOptions{}); !result.OK() {
		t.Fatalf("expected valid configuration, got %+v", result)
	}

	// Scope rejects group refs
	badScope := cfg
	badScope.Scope = []Ref{groupRef}
	if result := ValidateConfiguration(catalog, badScope, ConfigurationOptions{}); result.Code() != "INVALID_REFERENCE" {
		t.Fatalf("expected INVALID_REFERENCE for group in scope, got %+v", result)
	}

	// CategoryBindings rejects out-of-scope group/node
	badCatBinding := cfg
	badCatBinding.CategoryBindings = map[string]Ref{"r-1": {Kind: "group", ID: "missing-grp"}}
	if result := ValidateConfiguration(catalog, badCatBinding, ConfigurationOptions{}); result.Code() != "INVALID_BINDING" {
		t.Fatalf("expected INVALID_BINDING for unknown group, got %+v", result)
	}

	// ResolverOutboundBindings rejects REJECT
	badDNSBinding := cfg
	badDNSBinding.ResolverOutboundBindings = map[string]Ref{"dns-1": reject}
	if result := ValidateConfiguration(catalog, badDNSBinding, ConfigurationOptions{}); result.Code() != "INVALID_BINDING" {
		t.Fatalf("expected INVALID_BINDING for REJECT on DNS resolver, got %+v", result)
	}

	// Reconnect keeps shared RoutingPolicyRef/DnsPolicyRef and category/resolver keys while reconnecting private refs.
	reconnected := cfg
	reconnected.Scope = slices.Clone(cfg.Scope)
	reconnected.Groups = slices.Clone(cfg.Groups)
	reconnected.Targets = slices.Clone(cfg.Targets)
	reconnected.ConnectionPreferences = slices.Clone(cfg.ConnectionPreferences)
	reconnected.Reconnect(map[string]string{
		"cfg-1": "cfg-2",
		"src-1": "src-2",
		"grp-1": "grp-2",
		"tgt-1": "tgt-2",
	})
	if reconnected.RoutingPolicyRef != "rp-1" || reconnected.DnsPolicyRef != "dp-1" {
		t.Fatalf("Reconnect mutated shared policy refs: %+v", reconnected)
	}
	if reconnected.CategoryBindings["r-final"] != (Ref{Kind: "group", ID: "grp-2"}) || reconnected.CategoryBindings["r-1"] != direct {
		t.Fatalf("Reconnect failed to remap private category binding: %+v", reconnected.CategoryBindings)
	}
}

func TestRoutingPolicyModesAndValidation(t *testing.T) {
	ruleSets := map[string]RuleSet{
		"rs-1": {ID: "rs-1", Name: "Domains", SourceKind: "manual", Atoms: []RuleAtom{{Kind: "suffix", Value: "example.com"}}},
		"rs-2": {ID: "rs-2", Name: "Other", SourceKind: "manual", Atoms: []RuleAtom{{Kind: "domain", Value: "other.example"}}},
	}

	// 1. follow mode requires non-empty Origin and SubscriptionRules
	followEmpty := RoutingPolicy{ID: "rp-1", Name: "Follow", Mode: PolicyFollow}
	if result := ValidateRoutingPolicy(followEmpty, ruleSets, RoutingPolicyOptions{}); result.Code() != "POLICY_UPSTREAM_EMPTY" {
		t.Fatalf("expected POLICY_UPSTREAM_EMPTY, got %+v", result)
	}
	if _, err := followEmpty.EffectiveRules(); PolicyErrorCode(err) != "POLICY_UPSTREAM_EMPTY" {
		t.Fatalf("expected POLICY_UPSTREAM_EMPTY from EffectiveRules, got %v", err)
	}

	// 2. overlay mode requires non-empty Origin and SubscriptionRules, and local rules precede subscription rules with single Final
	overlayEmpty := RoutingPolicy{
		ID: "rp-1", Name: "Overlay", Mode: RoutingOverlay,
		LocalRules: []RoutingRule{{ID: "l-1", Name: "Local", RuleSetIDs: []string{"rs-1"}}},
	}
	if result := ValidateRoutingPolicy(overlayEmpty, ruleSets, RoutingPolicyOptions{}); result.Code() != "POLICY_UPSTREAM_EMPTY" {
		t.Fatalf("expected POLICY_UPSTREAM_EMPTY for overlay without upstream, got %+v", result)
	}

	overlay := RoutingPolicy{
		ID: "rp-1", Name: "Overlay", Mode: RoutingOverlay,
		Origin:     &PolicyOrigin{SourceConfigID: "cfg-1"},
		LocalRules: []RoutingRule{{ID: "l-1", Name: "Local", RuleSetIDs: []string{"rs-1"}}},
		SubscriptionRules: []RoutingRule{
			{ID: "s-1", Name: "Sub", RuleSetIDs: []string{"rs-2"}},
			{ID: "s-f", Name: "Final", Final: true},
		},
	}
	if result := ValidateRoutingPolicy(overlay, ruleSets, RoutingPolicyOptions{}); !result.OK() {
		t.Fatalf("expected valid overlay, got %+v", result)
	}
	eff, err := overlay.EffectiveRules()
	if err != nil || len(eff) != 3 || eff[0].ID != "l-1" || eff[1].ID != "s-1" || !eff[2].Final {
		t.Fatalf("unexpected EffectiveRules for overlay: %+v, %v", eff, err)
	}

	// 3. Cannot insert second Final in overlay mode
	badOverlay := overlay
	badOverlay.LocalRules = append(slices.Clone(overlay.LocalRules), RoutingRule{ID: "l-f", Name: "BadFinal", Final: true})
	if result := ValidateRoutingPolicy(badOverlay, ruleSets, RoutingPolicyOptions{}); result.Code() != "INVALID_CLASSIFICATION" {
		t.Fatalf("expected INVALID_CLASSIFICATION for local Final in overlay, got %+v", result)
	}

	// 4. replace -> overlay strips local Final rule; overlay -> replace requires explicit local Final
	replaced := RoutingPolicy{
		ID: "rp-1", Name: "Replace", Mode: RoutingReplace,
		Origin: &PolicyOrigin{SourceConfigID: "cfg-1"},
		LocalRules: []RoutingRule{
			{ID: "l-1", Name: "Local", RuleSetIDs: []string{"rs-1"}},
			{ID: "l-f", Name: "LocalFinal", Final: true},
		},
		SubscriptionRules: overlay.SubscriptionRules,
	}
	switchedToOverlay := replaced
	switchedToOverlay.Mode = RoutingOverlay
	switchedToOverlay.NormalizeModeTransition(RoutingReplace)
	if result := ValidateRoutingPolicy(switchedToOverlay, ruleSets, RoutingPolicyOptions{Previous: &replaced}); !result.OK() {
		t.Fatalf("replace -> overlay failed: %+v", result)
	}
	if len(switchedToOverlay.LocalRules) != 1 || switchedToOverlay.LocalRules[0].Final {
		t.Fatalf("expected local Final stripped on replace -> overlay: %+v", switchedToOverlay.LocalRules)
	}

	switchedToReplace := overlay
	switchedToReplace.Mode = RoutingReplace
	if result := ValidateRoutingPolicy(switchedToReplace, ruleSets, RoutingPolicyOptions{Previous: &overlay}); result.Code() != "FINAL_CLASSIFICATION_REQUIRED" {
		t.Fatalf("expected FINAL_CLASSIFICATION_REQUIRED on overlay -> replace without Final, got %+v", result)
	}
	if _, err := switchedToReplace.EffectiveRules(); !errors.Is(err, ErrRoutingRule) {
		t.Fatalf("expected ErrRoutingRule when replace lacks Final, got %v", err)
	}

	// 5. Cross-layer duplicate ID rejected with DUPLICATE_POLICY_ITEM_ID
	dup := overlay
	dup.LocalRules = []RoutingRule{{ID: "s-1", Name: "Dup", RuleSetIDs: []string{"rs-1"}}}
	if result := ValidateRoutingPolicy(dup, ruleSets, RoutingPolicyOptions{}); result.Code() != "DUPLICATE_POLICY_ITEM_ID" {
		t.Fatalf("expected DUPLICATE_POLICY_ITEM_ID, got %+v", result)
	}
	if _, err := dup.EffectiveRules(); PolicyErrorCode(err) != "DUPLICATE_POLICY_ITEM_ID" {
		t.Fatalf("expected DUPLICATE_POLICY_ITEM_ID from EffectiveRules, got %v", err)
	}

	// 6. Pre-existing dangling RuleSetIDs tolerated, newly added missing rejected
	dangling := replaced
	danglingRuleSets := map[string]RuleSet{"rs-2": ruleSets["rs-2"]}
	if result := ValidateRoutingPolicy(dangling, danglingRuleSets, RoutingPolicyOptions{Previous: &replaced}); !result.OK() {
		t.Fatalf("expected existing dangling rule set to be allowed, got %+v", result)
	}
	newMissing := dangling
	newMissing.LocalRules = []RoutingRule{
		{ID: "l-1", Name: "Local", RuleSetIDs: []string{"rs-1", "rs-missing"}},
		replaced.LocalRules[1],
	}
	if result := ValidateRoutingPolicy(newMissing, danglingRuleSets, RoutingPolicyOptions{Previous: &replaced}); result.Code() != "INVALID_REFERENCE" {
		t.Fatalf("expected INVALID_REFERENCE for newly added missing RuleSetID, got %+v", result)
	}
}

func TestDnsPolicyModesAndValidation(t *testing.T) {
	ruleSets := map[string]RuleSet{
		"rs-dom": {ID: "rs-dom", Name: "Domains", SourceKind: "manual", Atoms: []RuleAtom{{Kind: "suffix", Value: "example.com"}}},
		"rs-ip":  {ID: "rs-ip", Name: "IPs", SourceKind: "manual", Atoms: []RuleAtom{{Kind: "cidr", Value: "10.0.0.0/8"}}},
	}

	followEmpty := DnsPolicy{ID: "dp-1", Name: "FollowDNS", Mode: PolicyFollow}
	if result := ValidateDnsPolicy(followEmpty, ruleSets, DnsPolicyOptions{}); result.Code() != "POLICY_UPSTREAM_EMPTY" {
		t.Fatalf("expected POLICY_UPSTREAM_EMPTY, got %+v", result)
	}
	if _, err := followEmpty.EffectiveDNS(); PolicyErrorCode(err) != "POLICY_UPSTREAM_EMPTY" {
		t.Fatalf("expected POLICY_UPSTREAM_EMPTY, got %v", err)
	}

	subDNS := DNSDefinition{
		Enabled:           true,
		DefaultResolverID: "sub-r1",
		Resolvers: []DNSResolver{
			{ID: "sub-r1", Name: "SubDNS", Protocol: "udp", Address: "1.1.1.1", OutboundReq: "builtin:DIRECT"},
		},
		Matches: []DNSMatch{{RuleSetID: "rs-dom", ResolverID: "sub-r1"}},
	}
	followValid := DnsPolicy{
		ID: "dp-1", Name: "FollowDNS", Mode: PolicyFollow,
		Origin: &PolicyOrigin{SourceConfigID: "cfg-1"}, SubscriptionDNS: subDNS,
	}
	if result := ValidateDnsPolicy(followValid, ruleSets, DnsPolicyOptions{}); !result.OK() {
		t.Fatalf("expected valid follow DNS policy, got %+v", result)
	}
	eff, err := followValid.EffectiveDNS()
	if err != nil || !reflect.DeepEqual(eff, subDNS) {
		t.Fatalf("unexpected follow EffectiveDNS: %+v, %v", eff, err)
	}

	// Cross-layer duplicate resolver ID rejected
	dup := followValid
	dup.Mode = DNSLocal
	dup.LocalDNS = subDNS
	if result := ValidateDnsPolicy(dup, ruleSets, DnsPolicyOptions{}); result.Code() != "DUPLICATE_POLICY_ITEM_ID" {
		t.Fatalf("expected DUPLICATE_POLICY_ITEM_ID, got %+v", result)
	}

	// CloneDNSDefinitionWithNewIDs avoids cross-layer duplicate IDs
	cloned, idMap, err := CloneDNSDefinitionWithNewIDs(subDNS, testIDAllocator())
	if err != nil {
		t.Fatal(err)
	}
	dup.LocalDNS = cloned
	if len(idMap) != 1 || cloned.DefaultResolverID == "sub-r1" || !ValidateDnsPolicy(dup, ruleSets, DnsPolicyOptions{}).OK() {
		t.Fatalf("cloned DNS failed validation: %+v", dup)
	}

	// DNS inapplicable rule set rejected
	badMatch := dup
	badMatch.LocalDNS.Matches = []DNSMatch{{RuleSetID: "rs-ip", ResolverID: cloned.DefaultResolverID}}
	if result := ValidateDnsPolicy(badMatch, ruleSets, DnsPolicyOptions{}); result.Code() != "DNS_RULE_INAPPLICABLE" {
		t.Fatalf("expected DNS_RULE_INAPPLICABLE, got %+v", result)
	}
}

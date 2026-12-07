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
		DnsPolicyRef:     "dp-1",
		Targets:          []Target{{ID: "tgt-1", Format: "mihomo"}},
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

	// RoutingPolicy validates out-of-scope outbound against owning config scope
	scope := ExpandScope(catalog, cfg)
	badRP := RoutingPolicy{
		ID: "rp-1", ConfigID: "cfg-1", Name: "Bad", Mode: RoutingReplace,
		LocalRules: []RoutingRule{
			{ID: "r-final", Name: "Final", Final: true, Outbound: Ref{Kind: "group", ID: "missing-grp"}},
		},
	}
	if result := ValidateRoutingPolicy(badRP, map[string]RuleSet{}, RoutingPolicyOptions{Scope: &scope}); result.Code() != "INVALID_BINDING" {
		t.Fatalf("expected INVALID_BINDING for unknown group, got %+v", result)
	}

	// DnsPolicy rejects REJECT outbound on resolver
	badDP := DnsPolicy{
		ID: "dp-1", ConfigID: "cfg-1", Name: "Bad DNS", Mode: DNSLocal,
		LocalDNS: DNSDefinition{
			Enabled: true, DefaultResolverID: "dns-1",
			Resolvers: []DNSResolver{{ID: "dns-1", Name: "D1", Protocol: "udp", Address: "1.1.1.1", Outbound: &reject}},
		},
	}
	if result := ValidateDnsPolicy(badDP, map[string]RuleSet{}, DnsPolicyOptions{Scope: &scope}); result.Code() != "INVALID_BINDING" {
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
		t.Fatalf("Reconnect mutated unmapped policy refs: %+v", reconnected)
	}
	rp := RoutingPolicy{
		ID: "rp-1", ConfigID: "cfg-1", Name: "P", Mode: RoutingReplace,
		LocalRules: []RoutingRule{
			{ID: "r-1", Name: "Direct", RuleSetIDs: []string{"rs-1"}, Outbound: direct},
			{ID: "r-final", Name: "Final", Final: true, Outbound: groupRef},
		},
	}
	rp.ReconnectOutbounds(map[string]string{"grp-1": "grp-2"})
	if rp.LocalRules[1].Outbound != (Ref{Kind: "group", ID: "grp-2"}) || rp.LocalRules[0].Outbound != direct {
		t.Fatalf("ReconnectOutbounds failed to remap private routing outbound: %+v", rp.LocalRules)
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

func TestRuleSetDownloadBindingsValidateAndReconnect(t *testing.T) {
	catalog := WorkspaceCatalog{
		Identities: map[string]Identity{
			"src-1":  {Kind: "source"},
			"node-1": {Kind: "proxy_node", Owner: "src-1"},
		},
		SourceNodes: map[string][]string{"src-1": {"node-1"}},
	}
	direct := Ref{Kind: "builtin", ID: "DIRECT"}
	reject := Ref{Kind: "builtin", ID: "REJECT"}
	groupRef := Ref{Kind: "group", ID: "grp-1"}
	nodeRef := Ref{Kind: "node", ID: "node-1"}
	cfg := Configuration{
		ID:    "cfg-1",
		Name:  "Main",
		Scope: []Ref{{Kind: "source", ID: "src-1"}},
		Groups: []Group{
			{ID: "grp-1", Name: "Auto", Mode: "urltest", Members: []Ref{nodeRef}},
		},
		Targets: []Target{{ID: "tgt-1", Format: "mihomo"}},
		RuleSetDownloads: []RuleSetDownloadBinding{
			{RuleSetID: "rs-group", Outbound: groupRef},
			{RuleSetID: "rs-direct", Outbound: direct},
			{RuleSetID: "rs-node", Outbound: nodeRef},
		},
	}
	if result := ValidateConfiguration(catalog, cfg, ConfigurationOptions{}); !result.OK() {
		t.Fatalf("expected valid download bindings, got %+v", result)
	}

	for _, tc := range []struct {
		name   string
		item   RuleSetDownloadBinding
		path   string
		code   string
	}{
		{"reject outbound", RuleSetDownloadBinding{RuleSetID: "rs-reject", Outbound: reject}, "ruleSetDownloads[3].outbound", "INVALID_BINDING"},
		{"out-of-scope node", RuleSetDownloadBinding{RuleSetID: "rs-gone", Outbound: Ref{Kind: "node", ID: "gone"}}, "ruleSetDownloads[3].outbound", "INVALID_BINDING"},
		{"empty rule set id", RuleSetDownloadBinding{Outbound: direct}, "ruleSetDownloads[3]", "INVALID_INPUT"},
		{"duplicate rule set id", RuleSetDownloadBinding{RuleSetID: "rs-direct", Outbound: direct}, "ruleSetDownloads[3]", "INVALID_INPUT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			broken := cfg
			broken.RuleSetDownloads = append(slices.Clone(cfg.RuleSetDownloads), tc.item)
			result := ValidateConfiguration(catalog, broken, ConfigurationOptions{})
			issue, ok := result.First()
			if !ok || issue.Code != tc.code || issue.Path != tc.path {
				t.Fatalf("expected %s at %s, got %+v", tc.code, tc.path, result)
			}
		})
	}

	// An unchanged historical binding survives after its outbound disappears,
	// so deleting a node never blocks an unrelated configuration edit.
	stale := cfg
	stale.RuleSetDownloads = append(slices.Clone(cfg.RuleSetDownloads), RuleSetDownloadBinding{RuleSetID: "rs-gone", Outbound: Ref{Kind: "node", ID: "gone"}})
	if result := ValidateConfiguration(catalog, stale, ConfigurationOptions{}); result.Code() != "INVALID_BINDING" {
		t.Fatalf("expected a new dangling binding to fail, got %+v", result)
	}
	previous := stale
	previous.Name = "Previous"
	if result := ValidateConfiguration(catalog, stale, ConfigurationOptions{Previous: &previous}); !result.OK() {
		t.Fatalf("unchanged historical binding must stay tolerated, got %+v", result)
	}
	changed := stale
	changed.RuleSetDownloads = slices.Clone(stale.RuleSetDownloads)
	changed.RuleSetDownloads[len(changed.RuleSetDownloads)-1].Outbound = Ref{Kind: "node", ID: "other-gone"}
	if result := ValidateConfiguration(catalog, changed, ConfigurationOptions{Previous: &previous}); result.Code() != "INVALID_BINDING" {
		t.Fatalf("a changed binding must be revalidated, got %+v", result)
	}

	// Bindings are configuration-private: copying remaps the private outbound
	// while workspace rule-set IDs and builtins keep their identity.
	copied := cfg
	copied.RuleSetDownloads = slices.Clone(cfg.RuleSetDownloads)
	copied.Reconnect(map[string]string{"cfg-1": "cfg-2", "grp-1": "grp-9", "node-1": "node-9"})
	want := []RuleSetDownloadBinding{
		{RuleSetID: "rs-group", Outbound: Ref{Kind: "group", ID: "grp-9"}},
		{RuleSetID: "rs-direct", Outbound: direct},
		{RuleSetID: "rs-node", Outbound: Ref{Kind: "node", ID: "node-9"}},
	}
	if !reflect.DeepEqual(copied.RuleSetDownloads, want) {
		t.Fatalf("Reconnect rewrote bindings to %+v, want %+v", copied.RuleSetDownloads, want)
	}
	if reflect.DeepEqual(cfg.RuleSetDownloads, copied.RuleSetDownloads) {
		t.Fatal("Reconnect mutated the source configuration's bindings")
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
		Matches: []DNSMatch{{RuleSetIDs: []string{"rs-dom"}, ResolverID: "sub-r1"}},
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
	badMatch.LocalDNS.Matches = []DNSMatch{{RuleSetIDs: []string{"rs-ip"}, ResolverID: cloned.DefaultResolverID}}
	if result := ValidateDnsPolicy(badMatch, ruleSets, DnsPolicyOptions{}); result.Code() != "DNS_RULE_INAPPLICABLE" {
		t.Fatalf("expected DNS_RULE_INAPPLICABLE, got %+v", result)
	}
}

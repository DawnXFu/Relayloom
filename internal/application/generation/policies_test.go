package generation

import (
	"testing"

	"relayloom/internal/domain/resources"
)

func TestResolvePolicies0040DiagnosticsAndURIIndependence(t *testing.T) {
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	ruleSets := map[string]resources.RuleSet{
		"rs-1": {ID: "rs-1", Name: "One", SourceKind: "manual", Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "example.com"}}},
	}
	rp := &resources.RoutingPolicy{
		ID:   "rp-1",
		Name: "Routing",
		Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{
			{ID: "rule-1", RuleSetIDs: []string{"rs-1", "rs-missing"}, OutboundHint: "DIRECT"},
			{ID: "final", Final: true, OutboundHint: "DIRECT"},
		},
	}
	dp := &resources.DnsPolicy{
		ID:   "dp-1",
		Name: "DNS",
		Mode: resources.DNSLocal,
		LocalDNS: resources.DNSDefinition{
			Enabled:           true,
			DefaultResolverID: "res-1",
			Resolvers:         []resources.DNSResolver{{ID: "res-1", Name: "Primary", Protocol: "udp", Address: "1.1.1.1", OutboundReq: "DIRECT"}},
			Matches:           []resources.DNSMatch{{RuleSetID: "rs-missing", ResolverID: "res-1"}},
		},
	}

	t.Run("empty routing policy ref compiles without rules but a missing object still blocks", func(t *testing.T) {
		cfg := resources.Configuration{ID: "cfg-1", RoutingPolicyRef: ""}
		full, issues := ResolvePolicies(cfg, nil, nil, ruleSets, Snapshot{Target: resources.Target{ID: "t1", Format: "mihomo"}}, resources.Scope{}, resources.WorkspaceCatalog{})
		if len(issues) != 0 || len(full.Routes) != 0 {
			t.Fatalf("expected an empty unbound rule set with no diagnostics, got routes=%+v issues=%+v", full.Routes, issues)
		}

		cfg.RoutingPolicyRef = "rp-missing"
		_, issues = ResolvePolicies(cfg, nil, nil, ruleSets, Snapshot{Target: resources.Target{ID: "t1", Format: "mihomo"}}, resources.Scope{}, resources.WorkspaceCatalog{})
		if len(issues) != 1 || issues[0].Code != "MISSING_ROUTING_POLICY" || issues[0].SubjectID != "rp-missing" {
			t.Fatalf("expected MISSING_ROUTING_POLICY for missing object, got %+v", issues)
		}
	})

	t.Run("missing dns policy object", func(t *testing.T) {
		cfg := resources.Configuration{
			ID:               "cfg-1",
			RoutingPolicyRef: "rp-1",
			CategoryBindings: map[string]resources.Ref{"rule-1": direct, "final": direct},
			DnsPolicyRef:     "dp-missing",
		}
		rpValid := &resources.RoutingPolicy{
			ID: "rp-1", Mode: resources.RoutingReplace,
			LocalRules: []resources.RoutingRule{{ID: "rule-1", RuleSetIDs: []string{"rs-1"}}, {ID: "final", Final: true}},
		}
		_, issues := ResolvePolicies(cfg, rpValid, nil, ruleSets, Snapshot{Target: resources.Target{ID: "t1", Format: "singbox"}}, resources.Scope{}, resources.WorkspaceCatalog{})
		if len(issues) != 1 || issues[0].Code != "MISSING_DNS_POLICY" || issues[0].SubjectID != "dp-missing" {
			t.Fatalf("expected MISSING_DNS_POLICY, got %+v", issues)
		}
	})

	t.Run("no silent DIRECT fallback for category or resolver bindings and missing ruleset", func(t *testing.T) {
		cfg := resources.Configuration{
			ID:               "cfg-1",
			RoutingPolicyRef: "rp-1",
			CategoryBindings: map[string]resources.Ref{}, // intentionally empty despite OutboundHint="DIRECT"
			DnsPolicyRef:     "dp-1",
		}
		full, issues := ResolvePolicies(cfg, rp, dp, ruleSets, Snapshot{Target: resources.Target{ID: "t1", Format: "mihomo"}}, resources.Scope{}, resources.WorkspaceCatalog{})
		want := map[string]bool{
			"MISSING_CATEGORY_BINDING":  false,
			"MISSING_RULESET_REFERENCE": false,
			"MISSING_RESOLVER_BINDING":  false,
		}
		for _, issue := range issues {
			want[issue.Code] = true
		}
		for code, seen := range want {
			if !seen {
				t.Fatalf("expected %s diagnostic, got %+v", code, issues)
			}
		}
		for _, route := range full.Routes {
			if route.Outbound != (resources.Ref{}) {
				t.Fatalf("expected unbound route outbound to remain zero without DIRECT fallback, got %+v", route)
			}
		}
	})

	t.Run("uri_base64 stays independent of broken policies", func(t *testing.T) {
		cfg := resources.Configuration{ID: "cfg-1", RoutingPolicyRef: "rp-missing", DnsPolicyRef: "dp-missing"}
		_, issues := ResolvePolicies(cfg, nil, nil, nil, Snapshot{Target: resources.Target{ID: "t-uri", Format: "uri_base64"}}, resources.Scope{}, resources.WorkspaceCatalog{})
		if len(issues) != 0 {
			t.Fatalf("uri_base64 should remain independent of policies, got %+v", issues)
		}
	})

	t.Run("dependency hash ignores rule set revision", func(t *testing.T) {
		rsA := resources.RuleSet{ID: "rs-1", Name: "A", Revision: "rev-1", SourceKind: "manual", Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "a.example"}}}
		rsB := resources.RuleSet{ID: "rs-1", Name: "Renamed", Revision: "rev-2", SourceKind: "manual", Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "a.example"}}}
		snapA := FullSnapshot{
			Snapshot: Snapshot{Target: resources.Target{ID: "t1", Format: "mihomo"}},
			Routes:   []Route{{ID: "r1", Remote: []resources.RuleSet{rsA}}},
		}
		snapB := FullSnapshot{
			Snapshot: Snapshot{Target: resources.Target{ID: "t1", Format: "mihomo"}},
			Routes:   []Route{{ID: "r1", Remote: []resources.RuleSet{rsB}}},
		}
		hashA, err := DependencyHash(snapA, resources.Configuration{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		hashB, err := DependencyHash(snapB, resources.Configuration{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if hashA != hashB {
			t.Fatalf("expected identical DependencyHash across name/revision bumps, got %s vs %s", hashA, hashB)
		}
	})
}

package generation

import (
	"reflect"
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
			Matches:           []resources.DNSMatch{{RuleSetIDs: []string{"rs-missing"}, ResolverID: "res-1"}},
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
			DnsPolicyRef:     "dp-missing",
		}
		rpValid := &resources.RoutingPolicy{
			ID: "rp-1", Mode: resources.RoutingReplace,
			LocalRules: []resources.RoutingRule{{ID: "rule-1", RuleSetIDs: []string{"rs-1"}, Outbound: direct}, {ID: "final", Final: true, Outbound: direct}},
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

	t.Run("dependency hash keeps consumed names and ignores revision", func(t *testing.T) {
		rsA := resources.RuleSet{ID: "rs-1", Name: "A", Revision: "rev-1", Category: "one", SourceKind: "manual", Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "a.example"}}}
		rsB := resources.RuleSet{ID: "rs-1", Name: "A", Revision: "rev-2", Category: "two", SourceKind: "manual", Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "a.example"}}}
		rsRenamed := resources.RuleSet{ID: "rs-1", Name: "Renamed", Revision: "rev-2", SourceKind: "manual", Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "a.example"}}}
		snap := func(set resources.RuleSet) FullSnapshot {
			return FullSnapshot{
				Snapshot: Snapshot{Target: resources.Target{ID: "t1", Format: "mihomo"}},
				Routes:   []Route{{ID: "r1", Conditions: []RouteCondition{RemoteCondition(set)}}},
			}
		}
		hash := func(snapshot FullSnapshot) string {
			t.Helper()
			got, err := DependencyHash(snapshot, resources.Configuration{}, nil, 1)
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		if hash(snap(rsA)) != hash(snap(rsB)) {
			t.Fatal("revision or category invalidated an artifact")
		}
		if hash(snap(rsA)) == hash(snap(rsRenamed)) {
			t.Fatal("a rule set rename consumed by a provider tag must recompile")
		}
		snapshot := snap(rsA)
		if hash(snapshot) == hashOutputVersion(t, snapshot, 2) {
			t.Fatal("adapter output version did not invalidate stored artifacts")
		}
	})

	t.Run("resolver names only invalidate targets that emit them", func(t *testing.T) {
		resolver := Resolver{DNSResolver: resources.DNSResolver{ID: "r1", Name: "Primary", Protocol: "udp", Address: "1.1.1.1"}, Outbound: direct}
		renamed := resolver
		renamed.Name = "Renamed"
		hash := func(format string, r Resolver) string {
			t.Helper()
			got, err := DependencyHash(FullSnapshot{
				Snapshot:  Snapshot{Target: resources.Target{ID: "t1", Format: format}},
				Resolvers: []Resolver{r},
			}, resources.Configuration{}, nil, 1)
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		if hash("mihomo", resolver) != hash("mihomo", renamed) {
			t.Fatal("Mihomo does not emit resolver names and must not recompile")
		}
		if hash("uri_base64", resolver) != hash("uri_base64", renamed) {
			t.Fatal("URI output does not emit resolver names and must not recompile")
		}
		if hash("singbox", resolver) == hash("singbox", renamed) {
			t.Fatal("sing-box resolver tag rename must recompile")
		}
	})

	t.Run("Geo names only invalidate sing-box", func(t *testing.T) {
		geo := resources.RuleSet{ID: "geo", Name: "国内", Geo: &resources.GeoRule{Kind: "geosite", Code: "cn"}}
		renamed := geo
		renamed.Name = "Renamed"
		hash := func(format string, set resources.RuleSet) string {
			t.Helper()
			got, err := DependencyHash(FullSnapshot{
				Snapshot:   Snapshot{Target: resources.Target{ID: "t1", Format: format}},
				Routes:     []Route{{ID: "r", Conditions: []RouteCondition{GeoCondition(set)}}, {ID: "final", Final: true}},
				DNSMatches: []DNSMatch{{ResolverID: "r1", Conditions: []RouteCondition{GeoCondition(set)}}},
			}, resources.Configuration{}, nil, 1)
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		if hash("mihomo", geo) != hash("mihomo", renamed) {
			t.Fatal("Mihomo renders native Geo codes and must not recompile for a Geo name")
		}
		if hash("uri_base64", geo) != hash("uri_base64", renamed) {
			t.Fatal("URI output does not emit Geo names and must not recompile")
		}
		if hash("singbox", geo) == hash("singbox", renamed) {
			t.Fatal("sing-box materializes Geo rule-set tags and must recompile")
		}
	})

	t.Run("node names invalidate every target that emits them", func(t *testing.T) {
		node := Selection{NodeID: "n1", Definition: Definition{ID: "d1", Name: "Alpha"}}
		renamed := node
		renamed.Definition.Name = "Bravo"
		hash := func(format string, selection Selection) string {
			t.Helper()
			got, err := DependencyHash(FullSnapshot{
				Snapshot: Snapshot{Target: resources.Target{ID: "t1", Format: format}, Nodes: []Selection{selection}},
			}, resources.Configuration{}, nil, 1)
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		for _, format := range []string{"mihomo", "singbox", "uri_base64"} {
			if hash(format, node) == hash(format, renamed) {
				t.Fatalf("%s dropped a node name it emits", format)
			}
		}
	})
}

func hashOutputVersion(t *testing.T, snapshot FullSnapshot, version int) string {
	t.Helper()
	got, err := DependencyHash(snapshot, resources.Configuration{}, nil, version)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestResolvePoliciesOwnsRuleSetDownloadOverrides(t *testing.T) {
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	group := resources.Ref{Kind: "group", ID: "grp"}
	remote := func(id string) resources.RuleSet {
		return resources.RuleSet{ID: id, Name: id, SourceKind: "remote",
			Remote: &resources.RemoteRule{URL: "https://rules.example/" + id, Format: "mihomo_text", MatchKind: "domain"}}
	}
	legacy := remote("rs-legacy")
	legacy.DownloadOutbound = &direct
	overridden := remote("rs-config")
	overridden.DownloadOutbound = &direct
	ruleSets := map[string]resources.RuleSet{
		"rs-config": overridden, "rs-legacy": legacy, "rs-plain": remote("rs-plain"),
	}
	cfg := resources.Configuration{
		ID: "cfg-1", RoutingPolicyRef: "rp-1",
		Groups: []resources.Group{{ID: "grp", Name: "Auto", Mode: "select", Members: []resources.Ref{{Kind: "node", ID: "n1"}}}},
		RuleSetDownloads: []resources.RuleSetDownloadBinding{
			{RuleSetID: "rs-config", Outbound: group},
			// An unreferenced binding is dormant: it is never validated here.
			{RuleSetID: "rs-unreferenced", Outbound: resources.Ref{Kind: "group", ID: "gone"}},
		},
	}
	rp := &resources.RoutingPolicy{ID: "rp-1", Mode: resources.RoutingReplace, LocalRules: []resources.RoutingRule{
		{ID: "route", RuleSetIDs: []string{"rs-config", "rs-legacy", "rs-plain"}, Outbound: direct},
		{ID: "final", Final: true, Outbound: direct},
	}}
	snapshot := Snapshot{Target: resources.Target{ID: "t1", Format: "mihomo"}}
	scope := resources.Scope{Groups: []string{"grp"}}
	full, issues := ResolvePolicies(cfg, rp, nil, ruleSets, snapshot, scope, resources.WorkspaceCatalog{})
	if len(issues) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", issues)
	}
	want := map[string]resources.Ref{"rs-config": group, "rs-legacy": direct}
	if !reflect.DeepEqual(full.RuleSetDownloads, want) {
		t.Fatalf("downloads = %+v, want %+v", full.RuleSetDownloads, want)
	}
	conditions := full.Routes[0].Conditions
	if conditions[0].Set.DownloadOutbound == nil || *conditions[0].Set.DownloadOutbound != group {
		t.Fatalf("configuration binding did not win over the legacy field: %+v", conditions[0].Set.DownloadOutbound)
	}
	if conditions[1].Set.DownloadOutbound == nil || *conditions[1].Set.DownloadOutbound != direct {
		t.Fatalf("legacy fallback lost: %+v", conditions[1].Set.DownloadOutbound)
	}
	if conditions[2].Set.DownloadOutbound != nil {
		t.Fatalf("unbound rule set gained a download path: %+v", conditions[2].Set.DownloadOutbound)
	}

	// A referenced binding that cannot resolve reports once and blocks only
	// that set's download.
	cfg.RuleSetDownloads = append(cfg.RuleSetDownloads, resources.RuleSetDownloadBinding{
		RuleSetID: "rs-plain", Outbound: resources.Ref{Kind: "group", ID: "gone"},
	})
	full, issues = ResolvePolicies(cfg, rp, nil, ruleSets, snapshot, scope, resources.WorkspaceCatalog{})
	if len(issues) != 1 || issues[0].Code != "BINDING_MISSING" || issues[0].SubjectID != "rs-plain" {
		t.Fatalf("unexpected diagnostics: %+v", issues)
	}
	if ref, bound := full.RuleSetDownloads["rs-plain"]; !bound || ref != (resources.Ref{}) {
		t.Fatalf("unresolved binding = %+v (bound %t)", ref, bound)
	}
}

func TestDependencyHashCoversRuleSetDownloadsDeterministically(t *testing.T) {
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	group := resources.Ref{Kind: "group", ID: "grp"}
	snapshot := func(downloads map[string]resources.Ref) FullSnapshot {
		return FullSnapshot{
			Snapshot:         Snapshot{Target: resources.Target{ID: "t1", Format: "mihomo"}},
			RuleSetDownloads: downloads,
		}
	}
	hash := func(downloads map[string]resources.Ref) string {
		t.Helper()
		got, err := DependencyHash(snapshot(downloads), resources.Configuration{}, nil, 1)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	first := make(map[string]resources.Ref)
	first["rs-a"] = group
	first["rs-b"] = direct
	second := make(map[string]resources.Ref)
	second["rs-b"] = direct
	second["rs-a"] = group
	if hash(first) != hash(second) {
		t.Fatal("download map insertion order changed the dependency hash")
	}
	if hash(first) == hash(map[string]resources.Ref{"rs-a": group}) {
		t.Fatal("a dropped download override did not invalidate the artifact")
	}
	if hash(first) == hash(map[string]resources.Ref{"rs-a": direct, "rs-b": direct}) {
		t.Fatal("a changed download override did not invalidate the artifact")
	}
}

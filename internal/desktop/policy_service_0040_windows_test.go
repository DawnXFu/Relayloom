package desktop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func Test0040PolicyServiceCRUDCopyUsageAndTombstoneDiagnostics(t *testing.T) {
	ctx := t.Context()
	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	sources := NewSourceService(host)
	configs := NewConfigService(host)
	policies := NewPolicyService(host)

	preview := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{
		Name: "Nodes", Kind: "text", Text: "ss://aes-128-gcm:pass@127.0.0.1:8401#One",
	}))
	src := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: preview.Token}))
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}

	rs := requireGenerationResult(t, policies.CreateRuleSet(ctx, RuleSetDraft{Definition: resources.RuleSet{
		Name: "WorkDomains", SourceKind: "manual",
		Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "work.example"}},
	}}))
	rsCopy := requireGenerationResult(t, policies.CopyRuleSet(ctx, CopyPolicyRequest{ID: rs.ID, Name: "WorkDomains Copy"}))
	if rsCopy.ID == rs.ID || len(rsCopy.Atoms) != 1 {
		t.Fatalf("CopyRuleSet mismatch: %+v", rsCopy)
	}

	rp := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Shared Routing", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{
			{ID: "cat-work", Name: "Work", RuleSetIDs: []string{rs.ID}},
			{ID: "cat-final", Name: "Final", Final: true},
		},
	}}))
	dp := requireGenerationResult(t, policies.CreateDnsPolicy(ctx, DnsPolicyDraft{Definition: resources.DnsPolicy{
		Name: "Shared DNS", Mode: resources.DNSLocal,
		LocalDNS: resources.DNSDefinition{
			Enabled:           true,
			DefaultResolverID: "res-1",
			Resolvers:         []resources.DNSResolver{{ID: "res-1", Name: "Main", Protocol: "udp", Address: "1.1.1.1"}},
			Matches:           []resources.DNSMatch{{RuleSetID: rs.ID, ResolverID: "res-1"}},
		},
	}}))

	// Optimistic revision check on UpdateRoutingPolicy.
	if stale := policies.UpdateRoutingPolicy(ctx, RoutingPolicyDraft{
		Definition: *rp, ExpectedRevision: "0",
	}); stale.OK || stale.Error.Code != "REVISION_CONFLICT" {
		t.Fatalf("expected REVISION_CONFLICT on stale UpdateRoutingPolicy, got %+v", stale)
	}

	cfgOK := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:                     "Cfg OK",
		Scope:                    []resources.Ref{{Kind: "source", ID: src.SourceID}},
		RoutingPolicyRef:         rp.ID,
		CategoryBindings:         map[string]resources.Ref{"cat-work": direct, "cat-final": direct},
		DnsPolicyRef:             dp.ID,
		ResolverOutboundBindings: map[string]resources.Ref{"res-1": direct},
		Targets:                  []resources.Target{{Format: "uri_base64"}, {Format: "mihomo"}, {Format: "singbox"}},
	}}))
	cfgMissing := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:                     "Cfg Unbound",
		Scope:                    []resources.Ref{{Kind: "source", ID: src.SourceID}},
		RoutingPolicyRef:         rp.ID,
		CategoryBindings:         map[string]resources.Ref{"cat-final": direct}, // missing cat-work
		DnsPolicyRef:             dp.ID,
		ResolverOutboundBindings: map[string]resources.Ref{}, // missing res-1
		Targets:                  []resources.Target{{Format: "mihomo"}},
	}}))

	// GetPolicyUsage reports ok vs missing_binding across shared configurations.
	rpUsage := requireGenerationResult(t, policies.GetPolicyUsage(ctx, PolicyUsageRequest{Kind: "routing_policy", ID: rp.ID}))
	if len(*rpUsage) != 2 {
		t.Fatalf("expected 2 routing policy usages, got %+v", *rpUsage)
	}
	states := map[string]string{}
	for _, u := range *rpUsage {
		states[u.ConfigID] = u.BindingState
	}
	if states[cfgOK.ID] != "ok" || states[cfgMissing.ID] != "missing_binding" {
		t.Fatalf("unexpected routing policy usage states: %+v", states)
	}

	// ApplyConfigurationChange supports clear-dns-policy / set-dns-policy / set-category-bindings on manual configs.
	cfgMissing = requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfgMissing.ID, ExpectedRevision: cfgMissing.Revision, Kind: "clear-dns-policy",
	}))
	if cfgMissing.DnsPolicyRef != "" {
		t.Fatalf("expected clear-dns-policy to clear ref")
	}
	cfgMissing = requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfgMissing.ID, ExpectedRevision: cfgMissing.Revision, Kind: "set-category-bindings",
		CategoryBindings: map[string]resources.Ref{"cat-work": direct, "cat-final": direct},
	}))

	// Deleting RuleSet tombstones it and blocks mihomo/singbox with MISSING_RULESET_REFERENCE while uri_base64 keeps working.
	rsImpact := requireGenerationResult(t, policies.GetRuleSetDeleteImpact(ctx, PolicyDeleteImpactRequest{
		ID: rs.ID, ExpectedRevision: rs.Revision,
	}))
	if !slices.Contains(rsImpact.RoutingPolicyIDs, rp.ID) || !slices.Contains(rsImpact.DnsPolicyIDs, dp.ID) ||
		!slices.Contains(rsImpact.ConfigurationIDs, cfgOK.ID) {
		t.Fatalf("incomplete RuleSetDeleteImpact: %+v", rsImpact)
	}
	_ = requireGenerationResult(t, policies.DeleteRuleSet(ctx, PolicyDeleteRequest{
		ID: rs.ID, ExpectedRevision: rs.Revision, Token: rsImpact.Token, Confirmed: true,
	}))
	configs.generatePending(ctx)
	for _, tgt := range cfgOK.Targets {
		st := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: tgt.ID}))
		if tgt.Format == "uri_base64" {
			if st.State != "current" || len(st.Diagnostics) != 0 {
				t.Fatalf("uri_base64 should stay independent of deleted RuleSet: %+v", st)
			}
			continue
		}
		if !slices.ContainsFunc(st.Diagnostics, func(d generation.Diagnostic) bool { return d.Code == "MISSING_RULESET_REFERENCE" }) {
			t.Fatalf("%s expected MISSING_RULESET_REFERENCE, got %+v", tgt.Format, st.Diagnostics)
		}
	}

	// Deleting RoutingPolicy tombstones it -> MISSING_ROUTING_POLICY blocks mihomo/singbox while uri_base64 stays current.
	rpImpact := requireGenerationResult(t, policies.GetRoutingPolicyDeleteImpact(ctx, PolicyDeleteImpactRequest{
		ID: rp.ID, ExpectedRevision: rp.Revision,
	}))
	_ = requireGenerationResult(t, policies.DeleteRoutingPolicy(ctx, PolicyDeleteRequest{
		ID: rp.ID, ExpectedRevision: rp.Revision, Token: rpImpact.Token, Confirmed: true,
	}))
	configs.generatePending(ctx)
	for _, tgt := range cfgOK.Targets {
		st := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: tgt.ID}))
		if tgt.Format == "uri_base64" {
			if st.State != "current" || len(st.Diagnostics) != 0 {
				t.Fatalf("uri_base64 should stay independent of deleted RoutingPolicy: %+v", st)
			}
			continue
		}
		if !slices.ContainsFunc(st.Diagnostics, func(d generation.Diagnostic) bool { return d.Code == "MISSING_ROUTING_POLICY" }) {
			t.Fatalf("%s expected MISSING_ROUTING_POLICY, got %+v", tgt.Format, st.Diagnostics)
		}
	}

	// Deleting DnsPolicy tombstones it -> MISSING_DNS_POLICY diagnosed alongside MISSING_ROUTING_POLICY.
	dpImpact := requireGenerationResult(t, policies.GetDnsPolicyDeleteImpact(ctx, PolicyDeleteImpactRequest{
		ID: dp.ID, ExpectedRevision: dp.Revision,
	}))
	_ = requireGenerationResult(t, policies.DeleteDnsPolicy(ctx, PolicyDeleteRequest{
		ID: dp.ID, ExpectedRevision: dp.Revision, Token: dpImpact.Token, Confirmed: true,
	}))
	diags := requireGenerationResult(t, configs.ListDiagnostics(ctx, DiagnosticQuery{}))
	if !slices.ContainsFunc(*diags, func(d Diagnostic) bool { return d.Code == "MISSING_DNS_POLICY" }) {
		t.Fatalf("expected MISSING_DNS_POLICY diagnostic, got %+v", *diags)
	}
}

func Test0040ClearRoutingPolicyCompilesCompleteTargetsWithoutRules(t *testing.T) {
	ctx := t.Context()
	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	sources := NewSourceService(host)
	configs := NewConfigService(host)
	policies := NewPolicyService(host)

	preview := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{
		Name: "Nodes", Kind: "text", Text: "ss://aes-128-gcm:pass@127.0.0.1:8401#One",
	}))
	src := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: preview.Token}))
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}

	rp := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Emptyable Routing", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "final", Name: "Final", Final: true}},
	}}))
	cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:             "No Routing",
		Scope:            []resources.Ref{{Kind: "source", ID: src.SourceID}},
		RoutingPolicyRef: rp.ID,
		CategoryBindings: map[string]resources.Ref{"final": direct},
		Targets:          []resources.Target{{Format: "mihomo"}, {Format: "singbox"}},
	}}))

	// Clearing the routing policy must drop MISSING_ROUTING_POLICY diagnostics
	// and let complete targets compile an empty rule set for both adapters.
	cfg = requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "clear-routing-policy",
	}))
	if cfg.RoutingPolicyRef != "" {
		t.Fatalf("expected clear-routing-policy to clear the ref, got %q", cfg.RoutingPolicyRef)
	}
	configs.generatePending(ctx)
	for _, tgt := range cfg.Targets {
		st := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: tgt.ID}))
		if st.State != "current" {
			t.Fatalf("%s: cleared routing policy should compile, got %+v", tgt.Format, st)
		}
		if slices.ContainsFunc(st.Diagnostics, func(d generation.Diagnostic) bool { return d.Code == "MISSING_ROUTING_POLICY" }) {
			t.Fatalf("%s: cleared routing policy must not report MISSING_ROUTING_POLICY: %+v", tgt.Format, st.Diagnostics)
		}
	}
	diags := requireGenerationResult(t, configs.ListDiagnostics(ctx, DiagnosticQuery{}))
	if slices.ContainsFunc(*diags, func(d Diagnostic) bool { return d.Code == "MISSING_ROUTING_POLICY" }) {
		t.Fatalf("diagnostics still report MISSING_ROUTING_POLICY: %+v", *diags)
	}
}

func Test0040RefreshClearsStaleSubscriptionDNSWhenUpstreamRemovesDNS(t *testing.T) {
	ctx := t.Context()
	var mu sync.Mutex
	withDNS := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		declared := withDNS
		mu.Unlock()
		dns := ""
		if declared {
			dns = "dns:\n  enable: true\n  default-nameserver: [1.1.1.1]\n  nameserver: [1.1.1.1]\n"
		}
		_, _ = fmt.Fprintf(w, `proxies:
  - {name: Node1, type: ss, server: 127.0.0.1, port: 8402, cipher: aes-128-gcm, password: p}
proxy-groups:
  - {name: Main, type: select, proxies: [Node1]}
%srules:
  - MATCH,DIRECT
`, dns)
	}))
	defer server.Close()

	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	configs := NewConfigService(host)
	policies := NewPolicyService(host)

	imp := requireGenerationResult(t, configs.ImportConfiguration(ctx, ConfigurationImportRequest{
		Name: "DNS Cfg", URL: server.URL + "/config",
	}))
	cfg := imp.Configuration
	dp := requireGenerationResult(t, policies.GetDnsPolicy(ctx, cfg.DnsPolicyRef))
	if !dp.SubscriptionDNS.Enabled || len(dp.SubscriptionDNS.Resolvers) == 0 {
		t.Fatalf("expected imported subscription DNS, got %+v", dp)
	}
	// Switching follow -> local with a blank local layer must not silently
	// clone the subscription; the user (or UI) supplies an explicit copy.
	blankLocal := *dp
	blankLocal.Mode = resources.DNSLocal
	blankLocal.LocalDNS = resources.DNSDefinition{}
	if res := policies.UpdateDnsPolicy(ctx, DnsPolicyDraft{Definition: blankLocal, ExpectedRevision: dp.Revision}); res.OK ||
		res.Error.Code != "DEFAULT_DNS_RESOLVER_REQUIRED" {
		t.Fatalf("expected blank local DNS to be rejected, got %+v", res)
	}

	mu.Lock()
	withDNS = false
	mu.Unlock()
	cfg = *requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID}))
	dp = requireGenerationResult(t, policies.GetDnsPolicy(ctx, cfg.DnsPolicyRef))
	if dp.SubscriptionDNS.Enabled || len(dp.SubscriptionDNS.Resolvers) != 0 {
		t.Fatalf("upstream DNS removal left stale subscription resolvers: %+v", dp.SubscriptionDNS)
	}
	if dp.LocalDNS.Enabled || len(dp.LocalDNS.Resolvers) != 0 {
		t.Fatalf("refresh must not write the local DNS layer: %+v", dp.LocalDNS)
	}

	// Follow mode now reports the empty upstream instead of silently serving
	// stale resolvers.
	configs.generatePending(ctx)
	st := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: cfg.Targets[0].ID}))
	if !slices.ContainsFunc(st.Diagnostics, func(d generation.Diagnostic) bool { return d.Code == "POLICY_UPSTREAM_EMPTY" }) {
		t.Fatalf("expected POLICY_UPSTREAM_EMPTY after upstream DNS removal, got %+v", st.Diagnostics)
	}
}

func Test0040RefreshPolicyOwnershipScopeAndSharedRuleSetReconciliation(t *testing.T) {
	ctx := t.Context()
	var mu sync.Mutex
	includeRemovedRS := true
	ruleDomain := "v1.example"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		withRS, dom := includeRemovedRS, ruleDomain
		mu.Unlock()
		if withRS {
			_, _ = fmt.Fprintf(w, `proxies:
  - {name: Node1, type: ss, server: 127.0.0.1, port: 8402, cipher: aes-128-gcm, password: p}
proxy-groups:
  - {name: Main, type: select, proxies: [Node1]}
rule-providers:
  SharedProv: {type: inline, behavior: domain, payload: ['shared.example']}
  SoloProv: {type: inline, behavior: domain, payload: ['solo.example']}
rules:
  - DOMAIN-SUFFIX,%s,Main
  - RULE-SET,SharedProv,Main
  - RULE-SET,SoloProv,Main
  - MATCH,DIRECT
`, dom)
			return
		}
		_, _ = fmt.Fprintf(w, `proxies:
  - {name: Node1, type: ss, server: 127.0.0.1, port: 8402, cipher: aes-128-gcm, password: p}
proxy-groups:
  - {name: Main, type: select, proxies: [Node1]}
rules:
  - DOMAIN-SUFFIX,%s,Main
  - MATCH,DIRECT
`, dom)
	}))
	defer server.Close()

	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	configs := NewConfigService(host)
	policies := NewPolicyService(host)

	imp := requireGenerationResult(t, configs.ImportConfiguration(ctx, ConfigurationImportRequest{
		Name: "SubCfg", URL: server.URL + "/config",
	}))
	cfg := imp.Configuration
	origRP := requireGenerationResult(t, policies.GetRoutingPolicy(ctx, cfg.RoutingPolicyRef))
	sharedSet := findRuleSetByName(t, ctx, policies, "SharedProv")
	soloSet := findRuleSetByName(t, ctx, policies, "SoloProv")

	// Another workspace policy shares SharedProv.
	otherRP := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Other Policy", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{
			{ID: "o1", Name: "Shared", RuleSetIDs: []string{sharedSet.ID}},
			{ID: "of", Name: "Final", Final: true},
		},
	}}))

	// Copy the original RoutingPolicy (Origin=nil) and switch cfg to it; RefreshConfiguration must NOT touch origRP or copiedRP!
	copiedRP := requireGenerationResult(t, policies.CopyRoutingPolicy(ctx, CopyPolicyRequest{
		ID: origRP.ID, Name: "Detached Copy",
	}))
	cfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "set-routing-policy",
		RoutingPolicyRef: copiedRP.ID,
	}))

	mu.Lock()
	includeRemovedRS = false
	ruleDomain = "v2.example"
	mu.Unlock()
	cfg = *requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID}))

	// Neither origRP (not referenced by cfg anymore) nor copiedRP (Origin==nil) should have changed on refresh.
	origAfter := requireGenerationResult(t, policies.GetRoutingPolicy(ctx, origRP.ID))
	copiedAfter := requireGenerationResult(t, policies.GetRoutingPolicy(ctx, copiedRP.ID))
	if origAfter.Revision != origRP.Revision || copiedAfter.Revision != copiedRP.Revision {
		t.Fatalf("RefreshConfiguration mutated unowned policy: orig=%s->%s copied=%s->%s",
			origRP.Revision, origAfter.Revision, copiedRP.Revision, copiedAfter.Revision)
	}
	// SharedProv (referenced by otherRP & origRP) must remain alive, while SoloProv (unshared? wait: origRP still references SoloProv because origRP wasn't refreshed!)
	if _, err := w.RuleSetByID(ctx, sharedSet.ID); err != nil {
		t.Fatalf("shared RuleSet %s was deleted while still referenced: %v", sharedSet.ID, err)
	}

	// Now re-attach origRP (Origin.SourceConfigID == cfg.ID), remove SoloProv reference from origRP, and verify SoloProv is reconciled/deleted on next refresh while SharedProv stays alive!
	_ = otherRP
	cfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "set-routing-policy",
		RoutingPolicyRef: origRP.ID,
	}))
	cfg = *requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID}))
	origRefreshed := requireGenerationResult(t, policies.GetRoutingPolicy(ctx, origRP.ID))
	if len(origRefreshed.SubscriptionRules) != 2 {
		t.Fatalf("expected owning RoutingPolicy to update on refresh, got %+v", origRefreshed.SubscriptionRules)
	}
	if _, err := w.RuleSetByID(ctx, sharedSet.ID); err != nil {
		t.Fatalf("SharedProv referenced by otherRP was wrongly deleted: %v", err)
	}
	// Turn SoloProv back on, refresh (now origRP owns it), then turn it off and verify unshared SoloProv is deleted while SharedProv survives!
	mu.Lock()
	includeRemovedRS = true
	mu.Unlock()
	cfg = *requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID}))
	origWithSolo := requireGenerationResult(t, policies.GetRoutingPolicy(ctx, origRP.ID))
	var soloAfterReaddID string
	for _, r := range origWithSolo.SubscriptionRules {
		if len(r.RuleSetIDs) == 1 {
			if rs, err := w.RuleSetByID(ctx, r.RuleSetIDs[0]); err == nil && rs.Name == "SoloProv" {
				soloAfterReaddID = rs.ID
				break
			}
		}
	}
	if soloAfterReaddID == "" {
		t.Fatalf("expected re-added SoloProv rule set ID in %+v", origWithSolo.SubscriptionRules)
	}

	mu.Lock()
	includeRemovedRS = false
	mu.Unlock()
	cfg = *requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID}))
	if _, err := w.RuleSetByID(ctx, sharedSet.ID); err != nil {
		t.Fatalf("SharedProv referenced by otherRP was wrongly deleted: %v", err)
	}
	if _, err := w.RuleSetByID(ctx, soloAfterReaddID); err == nil {
		t.Fatalf("expected unshared SoloProv %s to be deleted when upstream removed it", soloAfterReaddID)
	}
	_ = soloSet
	_ = cfg
}

// Test0040RefreshKeepsEmptySubscriptionRoutingAsDiagnostic simulates an owner
// refresh whose upstream no longer yields subscription routing rules. The empty
// upstream must be committed and diagnosed instead of failing the whole
// refresh, and LocalRules must be untouched.
func Test0040RefreshKeepsEmptySubscriptionRoutingAsDiagnostic(t *testing.T) {
	ctx := t.Context()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `proxies:
  - {name: Node1, type: ss, server: 127.0.0.1, port: 8402, cipher: aes-128-gcm, password: p}
proxy-groups:
  - {name: Main, type: select, proxies: [Node1]}
rules:
  - MATCH,DIRECT
`)
	}))
	defer server.Close()

	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	configs := NewConfigService(host)
	policies := NewPolicyService(host)

	imp := requireGenerationResult(t, configs.ImportConfiguration(ctx, ConfigurationImportRequest{
		Name: "Routing Cfg", URL: server.URL + "/config",
	}))
	cfg := imp.Configuration
	rp := requireGenerationResult(t, policies.GetRoutingPolicy(ctx, cfg.RoutingPolicyRef))
	if len(rp.SubscriptionRules) == 0 {
		t.Fatalf("expected imported subscription rules, got %+v", rp)
	}
	rp.LocalRules = []resources.RoutingRule{{ID: "local-final", Name: "Local Final", Final: true}}
	rp = requireGenerationResult(t, policies.UpdateRoutingPolicy(ctx, RoutingPolicyDraft{
		Definition: *rp, ExpectedRevision: rp.Revision,
	}))

	current, work, issue := configs.beginConfigurationRefresh(ctx, cfg.ID, "")
	if issue != nil {
		t.Fatalf("beginConfigurationRefresh failed: %+v", issue)
	}
	defer configs.endConfigurationRefresh(cfg.ID, work)
	bindings := make(map[resources.Ref]resources.UpstreamBinding, len(current.Snapshot.Bindings))
	for _, b := range current.Snapshot.Bindings {
		bindings[resources.Ref{Kind: b.Kind, ID: b.LocalID}] = b
	}
	assembled := assembledMihomoImport{
		Configuration: *current,
		BindingMap:    bindings,
		Origin: &resources.PolicyOrigin{
			SourceConfigID: current.ID, OriginID: "refresh-test", UpdatedAt: timestamp(),
		},
	}
	saved := requireGenerationResult(t, configs.finishConfigurationRefresh(ctx, current, assembled, work))
	if saved.ID != cfg.ID {
		t.Fatalf("refresh saved unexpected configuration: %+v", saved)
	}

	updated := requireGenerationResult(t, policies.GetRoutingPolicy(ctx, cfg.RoutingPolicyRef))
	if len(updated.SubscriptionRules) != 0 {
		t.Fatalf("empty upstream routing left stale subscription rules: %+v", updated.SubscriptionRules)
	}
	if len(updated.LocalRules) != 1 || updated.LocalRules[0].ID != "local-final" {
		t.Fatalf("refresh rewrote LocalRules: %+v", updated.LocalRules)
	}

	configs.generatePending(ctx)
	st := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: cfg.Targets[0].ID}))
	if !slices.ContainsFunc(st.Diagnostics, func(d generation.Diagnostic) bool { return d.Code == "POLICY_UPSTREAM_EMPTY" }) {
		t.Fatalf("expected POLICY_UPSTREAM_EMPTY after upstream routing removal, got %+v", st.Diagnostics)
	}
	if st.State == "current" {
		t.Fatalf("empty upstream routing must not produce a current artifact: %+v", st)
	}
}

// Test0040RefreshAppliesExplicitUpstreamDNSDisable covers an upstream dns block
// that explicitly sets enable: false. The subscription layer must be cleared
// (not left stale), LocalDNS must be untouched, and follow mode must report the
// empty upstream.
func Test0040RefreshAppliesExplicitUpstreamDNSDisable(t *testing.T) {
	ctx := t.Context()
	var mu sync.Mutex
	dnsEnabled := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		enabled := dnsEnabled
		mu.Unlock()
		dns := "dns:\n  enable: true\n  default-nameserver: [1.1.1.1]\n  nameserver: [1.1.1.1]\n"
		if !enabled {
			dns = "dns:\n  enable: false\n"
		}
		_, _ = fmt.Fprintf(w, `proxies:
  - {name: Node1, type: ss, server: 127.0.0.1, port: 8402, cipher: aes-128-gcm, password: p}
proxy-groups:
  - {name: Main, type: select, proxies: [Node1]}
%srules:
  - MATCH,DIRECT
`, dns)
	}))
	defer server.Close()

	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	configs := NewConfigService(host)
	policies := NewPolicyService(host)

	imp := requireGenerationResult(t, configs.ImportConfiguration(ctx, ConfigurationImportRequest{
		Name: "DNS Toggle Cfg", URL: server.URL + "/config",
	}))
	cfg := imp.Configuration
	dp := requireGenerationResult(t, policies.GetDnsPolicy(ctx, cfg.DnsPolicyRef))
	if !dp.SubscriptionDNS.Enabled {
		t.Fatalf("expected enabled subscription DNS after import: %+v", dp.SubscriptionDNS)
	}
	dp.LocalDNS = resources.DNSDefinition{
		Enabled:           true,
		DefaultResolverID: "local-dns",
		Resolvers:         []resources.DNSResolver{{ID: "local-dns", Name: "Local DNS", Protocol: "udp", Address: "9.9.9.9"}},
	}
	dp = requireGenerationResult(t, policies.UpdateDnsPolicy(ctx, DnsPolicyDraft{
		Definition: *dp, ExpectedRevision: dp.Revision,
	}))

	mu.Lock()
	dnsEnabled = false
	mu.Unlock()
	cfg = *requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID}))

	dp = requireGenerationResult(t, policies.GetDnsPolicy(ctx, cfg.DnsPolicyRef))
	if dp.SubscriptionDNS.Enabled || len(dp.SubscriptionDNS.Resolvers) != 0 || dp.SubscriptionDNS.DefaultResolverID != "" {
		t.Fatalf("explicit upstream DNS disable left a stale subscription layer: %+v", dp.SubscriptionDNS)
	}
	if !dp.LocalDNS.Enabled || dp.LocalDNS.DefaultResolverID != "local-dns" || len(dp.LocalDNS.Resolvers) != 1 {
		t.Fatalf("refresh rewrote LocalDNS: %+v", dp.LocalDNS)
	}

	configs.generatePending(ctx)
	st := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: cfg.Targets[0].ID}))
	if !slices.ContainsFunc(st.Diagnostics, func(d generation.Diagnostic) bool { return d.Code == "POLICY_UPSTREAM_EMPTY" }) {
		t.Fatalf("expected POLICY_UPSTREAM_EMPTY after explicit upstream DNS disable, got %+v", st.Diagnostics)
	}
}

// Test0040DeleteImpactSurfacesPolicyReadFailures verifies GetDeleteImpact does
// not swallow real policy read errors as "no dependents".
func Test0040DeleteImpactSurfacesPolicyReadFailures(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "workspace")
	w, err := sqlite.OpenWorkspace(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	configs := NewConfigService(host)
	policies := NewPolicyService(host)
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}

	rp := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Corruptable Routing", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "final", Name: "Final", Final: true}},
	}}))
	rpCfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "Routing Read Failure", RoutingPolicyRef: rp.ID,
		CategoryBindings: map[string]resources.Ref{"final": direct},
	}}))
	dp := requireGenerationResult(t, policies.CreateDnsPolicy(ctx, DnsPolicyDraft{Definition: resources.DnsPolicy{
		Name: "Corruptable DNS", Mode: resources.DNSLocal,
		LocalDNS: resources.DNSDefinition{
			Enabled: true, DefaultResolverID: "res-1",
			Resolvers: []resources.DNSResolver{{ID: "res-1", Name: "Main", Protocol: "udp", Address: "1.1.1.1"}},
		},
	}}))
	dpCfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "DNS Read Failure", DnsPolicyRef: dp.ID,
		ResolverOutboundBindings: map[string]resources.Ref{"res-1": direct},
	}}))

	db, err := sqlite.OpenRaw(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `UPDATE routing_policy SET payload = X'00' WHERE id = ?`, rp.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE dns_policy SET payload = X'00' WHERE id = ?`, dp.ID); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name   string
		config string
	}{
		{"routing", rpCfg.ID},
		{"dns", dpCfg.ID},
	} {
		res := configs.GetDeleteImpact(ctx, ConfigurationDeleteImpactRequest{
			ConfigID: test.config, Resource: direct,
		})
		if res.OK || res.Error == nil || res.Error.Code != "POLICY_READ_FAILED" {
			t.Fatalf("%s: expected POLICY_READ_FAILED, got %+v", test.name, res)
		}
	}
}

func requireConfigTargetsCurrent(t *testing.T, ctx context.Context, configs *ConfigService, cfg resources.Configuration) {
	t.Helper()
	if len(cfg.Targets) == 0 {
		t.Fatalf("configuration %s has no targets", cfg.ID)
	}
	for _, target := range cfg.Targets {
		st := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: target.ID}))
		if st.State != "current" || len(st.Diagnostics) != 0 {
			t.Fatalf("%s target %s (%s): want current without diagnostics, got %+v", cfg.Name, target.ID, target.Format, st)
		}
	}
}

func requireConfigTargetsDiagnostic(t *testing.T, ctx context.Context, configs *ConfigService, cfg resources.Configuration, code string) {
	t.Helper()
	if len(cfg.Targets) == 0 {
		t.Fatalf("configuration %s has no targets", cfg.ID)
	}
	checked := 0
	for _, target := range cfg.Targets {
		if target.Format == "uri_base64" {
			continue
		}
		checked++
		st := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: target.ID}))
		if !slices.ContainsFunc(st.Diagnostics, func(d generation.Diagnostic) bool { return d.Code == code }) {
			t.Fatalf("%s target %s (%s): expected %s, got %+v", cfg.Name, target.ID, target.Format, code, st.Diagnostics)
		}
	}
	if checked == 0 {
		t.Fatalf("configuration %s has no policy-dependent targets", cfg.ID)
	}
}

// Test0040SharedPolicyRefreshAndDiagnosticsForBothConfigurations binds one
// RoutingPolicy and one DnsPolicy to two configurations. Refreshing the owning
// configuration must regenerate the shared policies once without disturbing
// the second configuration's bindings or references, and a policy gap (missing
// shared RuleSet) must surface diagnostics for both configurations.
func Test0040SharedPolicyRefreshAndDiagnosticsForBothConfigurations(t *testing.T) {
	ctx := t.Context()
	var mu sync.Mutex
	providerDomain := "shared.example"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		domain := providerDomain
		mu.Unlock()
		_, _ = fmt.Fprintf(w, `proxies:
  - {name: Node1, type: ss, server: 127.0.0.1, port: 8402, cipher: aes-128-gcm, password: p}
proxy-groups:
  - {name: Main, type: select, proxies: [Node1]}
rule-providers:
  SharedProv: {type: inline, behavior: domain, payload: ['%s']}
dns:
  enable: true
  default-nameserver: [1.1.1.1]
  nameserver: [1.1.1.1]
rules:
  - DOMAIN-SUFFIX,fixed.example,Main
  - RULE-SET,SharedProv,Main
  - MATCH,DIRECT
`, domain)
	}))
	defer server.Close()

	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	sources := NewSourceService(host)
	configs := NewConfigService(host)
	policies := NewPolicyService(host)
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}

	imp := requireGenerationResult(t, configs.ImportConfiguration(ctx, ConfigurationImportRequest{
		Name: "Owner Cfg", URL: server.URL + "/config",
	}))
	owner := imp.Configuration
	if owner.RoutingPolicyRef == "" || owner.DnsPolicyRef == "" {
		t.Fatalf("import did not create shared policy refs: %+v", owner)
	}
	rpBefore := requireGenerationResult(t, policies.GetRoutingPolicy(ctx, owner.RoutingPolicyRef))
	dpBefore := requireGenerationResult(t, policies.GetDnsPolicy(ctx, owner.DnsPolicyRef))
	if rpBefore.Origin == nil || rpBefore.Origin.SourceConfigID != owner.ID {
		t.Fatalf("routing policy is not owned by the imported configuration: %+v", rpBefore.Origin)
	}
	if dpBefore.Origin == nil || dpBefore.Origin.SourceConfigID != owner.ID {
		t.Fatalf("DNS policy is not owned by the imported configuration: %+v", dpBefore.Origin)
	}

	// A workspace source backs the second (manual) configuration.
	preview := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{
		Name: "Nodes", Kind: "text", Text: "ss://aes-128-gcm:pass@127.0.0.1:8401#One",
	}))
	src := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: preview.Token}))

	effectiveRules, err := rpBefore.EffectiveRules()
	if err != nil {
		t.Fatal(err)
	}
	categoryBindings := make(map[string]resources.Ref, len(effectiveRules))
	for _, rule := range effectiveRules {
		categoryBindings[rule.ID] = direct
	}
	effectiveDNS, err := dpBefore.EffectiveDNS()
	if err != nil {
		t.Fatal(err)
	}
	resolverBindings := make(map[string]resources.Ref, len(effectiveDNS.Resolvers))
	for _, resolver := range effectiveDNS.Resolvers {
		resolverBindings[resolver.ID] = direct
	}
	second := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:                     "Second Cfg",
		Scope:                    []resources.Ref{{Kind: "source", ID: src.SourceID}},
		RoutingPolicyRef:         rpBefore.ID,
		CategoryBindings:         categoryBindings,
		DnsPolicyRef:             dpBefore.ID,
		ResolverOutboundBindings: resolverBindings,
		Targets:                  []resources.Target{{Format: "mihomo"}, {Format: "singbox"}},
	}}))
	secondRevision := second.Revision

	configs.generatePending(ctx)
	requireConfigTargetsCurrent(t, ctx, configs, owner)
	requireConfigTargetsCurrent(t, ctx, configs, *second)
	sharedBefore := findRuleSetByName(t, ctx, policies, "SharedProv")
	secondMihomoBefore := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: second.Targets[0].ID}))

	// Refresh the owner; the shared policies are regenerated once and the
	// second configuration keeps its refs and revision.
	mu.Lock()
	providerDomain = "shared2.example"
	mu.Unlock()
	owner = *requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: owner.ID}))

	rpAfter := requireGenerationResult(t, policies.GetRoutingPolicy(ctx, rpBefore.ID))
	dpAfter := requireGenerationResult(t, policies.GetDnsPolicy(ctx, dpBefore.ID))
	if rpAfter.Revision == rpBefore.Revision {
		t.Fatalf("shared routing policy revision did not change on owner refresh: %s", rpAfter.Revision)
	}
	if dpAfter.Revision == dpBefore.Revision {
		t.Fatalf("shared DNS policy revision did not change on owner refresh: %s", dpAfter.Revision)
	}
	// Both policies are written in the single refresh transaction.
	if rpAfter.Revision != owner.Revision || dpAfter.Revision != owner.Revision {
		t.Fatalf("shared policies were not updated once in the refresh transaction: rp=%s dp=%s cfg=%s",
			rpAfter.Revision, dpAfter.Revision, owner.Revision)
	}

	configsList, err := w.Configurations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var secondAfter resources.Configuration
	ownerAfter := resources.Configuration{}
	for _, cfg := range configsList {
		switch cfg.ID {
		case second.ID:
			secondAfter = cfg
		case owner.ID:
			ownerAfter = cfg
		}
	}
	if secondAfter.ID == "" {
		t.Fatalf("second configuration disappeared after owner refresh")
	}
	if secondAfter.Revision != secondRevision {
		t.Fatalf("owner refresh mutated the second configuration: %s -> %s", secondRevision, secondAfter.Revision)
	}
	if secondAfter.RoutingPolicyRef != rpBefore.ID || secondAfter.DnsPolicyRef != dpBefore.ID {
		t.Fatalf("second configuration bindings changed: rp=%q dns=%q", secondAfter.RoutingPolicyRef, secondAfter.DnsPolicyRef)
	}
	if ownerAfter.RoutingPolicyRef != rpBefore.ID || ownerAfter.DnsPolicyRef != dpBefore.ID {
		t.Fatalf("owner configuration lost its policy refs: rp=%q dns=%q", ownerAfter.RoutingPolicyRef, ownerAfter.DnsPolicyRef)
	}
	for _, id := range []string{rpBefore.ID, dpBefore.ID} {
		refs, err := w.ReferencingConfigurations(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{owner.ID, second.ID}
		slices.Sort(want)
		if !slices.Equal(refs, want) {
			t.Fatalf("ReferencingConfigurations(%s) = %v, want %v", id, refs, want)
		}
	}

	// The regenerated shared policies still compile for both configurations.
	configs.generatePending(ctx)
	requireConfigTargetsCurrent(t, ctx, configs, ownerAfter)
	requireConfigTargetsCurrent(t, ctx, configs, secondAfter)

	sharedAfter := findRuleSetByName(t, ctx, policies, "SharedProv")
	if sharedAfter.Revision == sharedBefore.Revision {
		t.Fatalf("shared RuleSet was not regenerated by the owner refresh: %s", sharedAfter.Revision)
	}
	if !slices.ContainsFunc(sharedAfter.Atoms, func(atom resources.RuleAtom) bool {
		return atom.Value == "shared2.example"
	}) {
		t.Fatalf("shared RuleSet did not pick up the refreshed upstream payload: %+v", sharedAfter.Atoms)
	}
	secondMihomoAfter := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: second.Targets[0].ID}))
	if secondMihomoAfter.Digest == secondMihomoBefore.Digest {
		t.Fatalf("second configuration artifact was not regenerated after the shared policy changed")
	}

	// Delete the shared RuleSet: both configurations must report the gap, not
	// only the configuration whose refresh created the policy.
	impact := requireGenerationResult(t, policies.GetRuleSetDeleteImpact(ctx, PolicyDeleteImpactRequest{
		ID: sharedAfter.ID, ExpectedRevision: sharedAfter.Revision,
	}))
	_ = requireGenerationResult(t, policies.DeleteRuleSet(ctx, PolicyDeleteRequest{
		ID: sharedAfter.ID, ExpectedRevision: sharedAfter.Revision, Token: impact.Token, Confirmed: true,
	}))
	configs.generatePending(ctx)
	requireConfigTargetsDiagnostic(t, ctx, configs, ownerAfter, "MISSING_RULESET_REFERENCE")
	requireConfigTargetsDiagnostic(t, ctx, configs, secondAfter, "MISSING_RULESET_REFERENCE")
}

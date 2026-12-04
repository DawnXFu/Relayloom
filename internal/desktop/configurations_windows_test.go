package desktop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/uuid"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func TestConfigurationCopyAndTargetLifecycle(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	configs, policies := NewConfigService(host), NewPolicyService(host)

	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	childRef := resources.Ref{Kind: "group", ID: "child"}
	parentRef := resources.Ref{Kind: "group", ID: "parent"}
	rp := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Main Final", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "final", Name: "Final", Final: true}},
	}}))

	created := configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "Main",
		Groups: []resources.Group{
			{ID: "child", Name: "Child", Mode: "select", Members: []resources.Ref{direct}},
			{ID: "parent", Name: "Parent", Mode: "fixed", Members: []resources.Ref{childRef}, Selected: &childRef},
		},
		RoutingPolicyRef: rp.ID,
		CategoryBindings: map[string]resources.Ref{"final": parentRef},
		Targets:          []resources.Target{{Format: "uri_base64"}},
	}})
	if !created.OK {
		t.Fatal(created.Error)
	}
	config := *created.Data

	copied := configs.Copy(ctx, GroupEdit{ID: config.ID, Name: "Copy", ExpectedRevision: config.Revision})
	if !copied.OK {
		t.Fatal(copied.Error)
	}
	if copied.Data.ID == config.ID || copied.Data.Targets[0].ID == config.Targets[0].ID {
		t.Fatal("copy did not isolate configuration and target identities")
	}
	if len(copied.Data.Groups) != 2 || copied.Data.Groups[0].ID == "child" ||
		copied.Data.Groups[1].Selected == nil || *copied.Data.Groups[1].Selected != (resources.Ref{Kind: "group", ID: copied.Data.Groups[0].ID}) {
		t.Fatal("copy did not preserve and isolate embedded groups")
	}

	targetID := config.Targets[0].ID
	config.Targets = nil
	draft := ConfigDraft{Definition: config, ExpectedRevision: config.Revision}
	if denied := configs.Update(ctx, draft); denied.OK || denied.Error.Code != "CONFIRMATION_REQUIRED" {
		t.Fatal("target removed without confirmation")
	}
	preview := configs.PreviewImpact(ctx, draft)
	if !preview.OK || !slices.Equal(preview.Data.RemovedTargets, []string{targetID}) {
		t.Fatal("missing target removal impact")
	}
	removed := configs.ConfirmImpact(ctx, GroupConfirmation{Token: preview.Data.Token})
	if !removed.OK || len(removed.Data.Targets) != 0 {
		t.Fatal("confirmed removal failed")
	}
	config = *removed.Data
	config.Targets = []resources.Target{{Format: "uri_base64"}}
	added := configs.Update(ctx, ConfigDraft{Definition: config, ExpectedRevision: config.Revision})
	if !added.OK || added.Data.Targets[0].ID == targetID {
		t.Fatal("readded target reused identity")
	}
}

func TestBindingPreviewUsesUnsavedScopeAndEmbeddedGroups(t *testing.T) {
	ctx := t.Context()
	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	configs, policies := NewConfigService(host), NewPolicyService(host)
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	rp := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Unsaved Final", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "final", Name: "Final", Final: true}},
	}}))
	cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "Unsaved scope",
		Groups: []resources.Group{
			{ID: "private", Name: "Private", Mode: "select", Members: []resources.Ref{direct}},
			{ID: "empty", Name: "Empty", Mode: "select"},
			{ID: "outer", Name: "Nested empty", Mode: "select", Members: []resources.Ref{{Kind: "group", ID: "empty"}}},
		},
		RoutingPolicyRef: rp.ID,
		CategoryBindings: map[string]resources.Ref{"final": direct},
	}}))
	imported := requireGenerationResult(t, configs.ImportNodeLinks(ctx, ConfigurationResourceImport{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Name: "New node",
		Text: "ss://aes-128-gcm:fixture@127.0.0.1:8000#NewNode",
	}))
	tree := requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{
		ConfigID: cfg.ID, Path: []resources.Ref{{Kind: "source", ID: imported.ID}},
	}))
	if len(tree.Sources) != 1 || len(tree.Sources[0].Nodes) != 1 {
		t.Fatalf("unexpected imported source tree: %+v", tree.Sources)
	}
	node := resources.Ref{Kind: "node", ID: tree.Sources[0].Nodes[0].ID}
	cleared := requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: imported.Revision, Kind: "set-scope", Scope: nil,
	}))
	before := requireGenerationResult(t, configs.ListBindingCandidates(ctx, GroupRequest{ID: cleared.ID}))
	if slices.Contains(*before, node) {
		t.Fatal("saved candidates already included an out-of-scope node")
	}
	cfg.Scope = []resources.Ref{{Kind: "source", ID: imported.ID}}
	want := append(slices.Clone(*before), node)
	preview := requireGenerationResult(t, configs.PreviewBindingCandidates(ctx, ScopePreviewRequest{ConfigID: cfg.ID, Scope: cfg.Scope}))
	if len(*preview) != len(want) || !slices.Contains(*preview, resources.Ref{Kind: "group", ID: "private"}) {
		t.Fatalf("unexpected draft candidates: %v", *preview)
	}
	for _, candidate := range want {
		if !slices.Contains(*preview, candidate) {
			t.Fatalf("draft candidates omitted %v", candidate)
		}
	}
}

func TestSnapshotDiagnosticsTreeScopingImpactAndConfirmToken(t *testing.T) {
	ctx := t.Context()
	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	configs, policies := NewConfigService(host), NewPolicyService(host)

	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	rs, err := w.SaveRuleSet(ctx, resources.RuleSet{
		ID: "rs-1", Name: "Domains", SourceKind: "manual",
		Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "example.com"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rp := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Snap Routing", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{
			{ID: "local-r", Name: "Local", RuleSetIDs: []string{rs.ID}},
			{ID: "final", Name: "Final", Final: true},
		},
	}}))
	dp := requireGenerationResult(t, policies.CreateDnsPolicy(ctx, DnsPolicyDraft{Definition: resources.DnsPolicy{
		Name: "Snap DNS", Mode: resources.DNSLocal,
		LocalDNS: resources.DNSDefinition{
			Enabled:           true,
			DefaultResolverID: "local-dns",
			Resolvers:         []resources.DNSResolver{{ID: "local-dns", Name: "Local", Protocol: "udp", Address: "1.1.1.1"}},
			Matches:           []resources.DNSMatch{{RuleSetID: rs.ID, ResolverID: "local-dns"}},
		},
	}}))

	cfg := resources.Configuration{
		ID:   "cfg-snap",
		Name: "Snapshot Config",
		Scope: []resources.Ref{
			{Kind: "source", ID: "src-1"},
			{Kind: "source", ID: "src-2"},
		},
		Groups: []resources.Group{
			{ID: "grp-1", Name: "Primary", Mode: "select", Members: []resources.Ref{{Kind: "node", ID: "n-1"}, direct}},
		},
		RoutingPolicyRef: rp.ID,
		CategoryBindings: map[string]resources.Ref{
			"local-r": {Kind: "group", ID: "grp-1"},
			"final":   direct,
		},
		DnsPolicyRef: dp.ID,
		ResolverOutboundBindings: map[string]resources.Ref{
			"local-dns": {Kind: "group", ID: "grp-1"},
		},
		Targets: []resources.Target{{ID: "tgt-1", Format: "mihomo"}},
		Snapshot: &resources.ConfigurationSnapshot{
			Origin: &resources.InputOrigin{ID: "orig-1", URL: "https://sub.example/config"},
			Sources: []resources.OwnedSource{
				{
					ID: "src-1", Name: "Source One", URL: "https://provider.example/1", UpstreamKey: "provider:One",
					Nodes: []resources.OwnedNode{
						{ID: "n-1", DefinitionID: "d-1", Name: "Node 1", Managed: true},
						{ID: "n-sup", DefinitionID: "d-sup", Name: "Suppressed Node", Suppressed: true},
					},
				},
				{
					ID: "src-2", Name: "Source Two",
					Nodes: []resources.OwnedNode{{ID: "n-2", DefinitionID: "d-2", Name: "Node 2"}},
				},
			},
			Bindings: []resources.UpstreamBinding{
				{Kind: "group", LocalID: "grp-1", UpstreamKey: "group:Primary", Managed: false},
			},
		},
	}
	cfg.Snapshot.SyncMemberEdges(cfg.Groups, "", func() string { return "edge-" + cfg.ID })
	saved, err := w.SaveConfiguration(ctx, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Snapshot-owned configuration diagnostics must not emit false MISSING_REFERENCE.
	diags := requireGenerationResult(t, configs.ListDiagnostics(ctx, DiagnosticQuery{SubjectID: saved.ID}))
	for _, d := range *diags {
		if d.Code == "MISSING_REFERENCE" {
			t.Fatalf("unexpected false MISSING_REFERENCE diagnostic: %+v", d)
		}
	}

	// validConfigurationPath rejects suppressed child nodes.
	badPath := configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{
		ConfigID: saved.ID,
		Path:     []resources.Ref{{Kind: "source", ID: "src-1"}, {Kind: "node", ID: "n-sup"}},
	})
	if badPath.OK || badPath.Error.Code != "OBJECT_OUT_OF_SCOPE" {
		t.Fatalf("expected OBJECT_OUT_OF_SCOPE for suppressed child node, got %+v", badPath)
	}

	// GetConfigurationTree scopes Sources and Members when Path is provided.
	scopedSource := requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{
		ConfigID: saved.ID,
		Path:     []resources.Ref{{Kind: "source", ID: "src-1"}},
	}))
	if len(scopedSource.Sources) != 1 || scopedSource.Sources[0].ID != "src-1" || len(scopedSource.Members) != 0 {
		t.Fatalf("source path scoping failed: %+v", scopedSource)
	}
	scopedNode := requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{
		ConfigID: saved.ID,
		Path:     []resources.Ref{{Kind: "source", ID: "src-1"}, {Kind: "node", ID: "n-1"}},
	}))
	if len(scopedNode.Sources) != 1 || len(scopedNode.Sources[0].Nodes) != 1 || scopedNode.Sources[0].Nodes[0].ID != "n-1" {
		t.Fatalf("node path scoping failed: %+v", scopedNode)
	}
	scopedGroup := requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{
		ConfigID: saved.ID,
		Path:     []resources.Ref{{Kind: "group", ID: "grp-1"}},
	}))
	if len(scopedGroup.Members) != 2 || len(scopedGroup.Sources) != 1 || len(scopedGroup.Sources[0].Nodes) != 1 || scopedGroup.Sources[0].Nodes[0].ID != "n-1" {
		t.Fatalf("group path scoping failed: %+v", scopedGroup)
	}
	if scopedGroup.SuppressedLabels["node/n-sup"] != "Suppressed Node" {
		t.Fatalf("expected suppressed label for node/n-sup, got %+v", scopedGroup.SuppressedLabels)
	}

	// GetDeleteImpact reports inactive local policy bindings.
	rsImpact := requireGenerationResult(t, configs.GetDeleteImpact(ctx, ConfigurationDeleteImpactRequest{
		ConfigID: saved.ID,
		Resource: resources.Ref{Kind: "rule_set", ID: "rs-1"},
	}))
	if !slices.Contains(rsImpact.Dependents, resources.Ref{Kind: "routing_rule", ID: "local-r"}) ||
		!slices.Contains(rsImpact.Dependents, resources.Ref{Kind: "dns_resolver", ID: "local-dns"}) {
		t.Fatalf("inactive local policy bindings omitted from delete impact: %+v", rsImpact.Dependents)
	}

	// ConfirmImpact and Delete preserve the confirmation token when CONFIGURATION_UPDATING.
	configs.refreshingConfigs = map[string]*configurationRefresh{saved.ID: {}}
	previewUpdate := requireGenerationResult(t, configs.PreviewImpact(ctx, ConfigDraft{
		Definition: resources.Configuration{
			ID: saved.ID, Name: "Snapshot Config", Scope: saved.Scope, Groups: saved.Groups,
			RoutingPolicyRef: saved.RoutingPolicyRef, CategoryBindings: saved.CategoryBindings,
			DnsPolicyRef: saved.DnsPolicyRef, ResolverOutboundBindings: saved.ResolverOutboundBindings,
		},
		ExpectedRevision: saved.Revision,
	}))
	updatingSave := configs.ConfirmImpact(ctx, GroupConfirmation{Token: previewUpdate.Token})
	if updatingSave.OK || updatingSave.Error.Code != "CONFIGURATION_UPDATING" {
		t.Fatalf("expected CONFIGURATION_UPDATING on ConfirmImpact, got %+v", updatingSave)
	}
	delete(configs.refreshingConfigs, saved.ID)
	confirmedSave := configs.ConfirmImpact(ctx, GroupConfirmation{Token: previewUpdate.Token})
	if !confirmedSave.OK || len(confirmedSave.Data.Targets) != 0 {
		t.Fatalf("ConfirmImpact token was invalidated by CONFIGURATION_UPDATING: %+v", confirmedSave)
	}

	configs.refreshingConfigs[saved.ID] = &configurationRefresh{}
	previewDel := requireGenerationResult(t, configs.PreviewDelete(ctx, RuleImpactRequest{
		ID: saved.ID, ExpectedRevision: confirmedSave.Data.Revision,
	}))
	updatingDel := configs.Delete(ctx, GroupConfirmation{Token: previewDel.Token})
	if updatingDel.OK || updatingDel.Error.Code != "CONFIGURATION_UPDATING" {
		t.Fatalf("expected CONFIGURATION_UPDATING on Delete, got %+v", updatingDel)
	}
	delete(configs.refreshingConfigs, saved.ID)
	confirmedDel := configs.Delete(ctx, GroupConfirmation{Token: previewDel.Token})
	if !confirmedDel.OK {
		t.Fatalf("Delete token was invalidated by CONFIGURATION_UPDATING: %+v", confirmedDel)
	}
}

func TestConfigurationMessageKeysAndCancelledRefresh(t *testing.T) {
	cases := map[string]string{
		"MANAGEMENT_CHANGE_REQUIRED":    "err.configurations.takeOverRequired",
		"REFRESH_FAILED":                "err.configurations.refreshFailed",
		"UPSTREAM_OBJECT_NOT_FOUND":     "err.configurations.upstreamObjectNotFound",
		"SOURCE_REQUEST_CANCELLED":      "err.sourcerefresh.sourceRequestCancelled",
		"CONFIRMATION_REQUIRED":         "err.configurations.confirmationRequired",
		"INVALID_CLASSIFICATION":        "err.validation.invalidClassification",
		"INVALID_DNS_RESOLVER":          "err.validation.invalidDnsResolver",
		"INVALID_DNS_BOOTSTRAP":         "err.validation.invalidDnsBootstrap",
		"DNS_BOOTSTRAP_CYCLE":           "err.validation.dnsBootstrapCycle",
		"DEFAULT_DNS_RESOLVER_REQUIRED": "err.validation.dnsDefaultResolverRequired",
		"DNS_RULE_INAPPLICABLE":         "err.validation.dnsRuleInapplicable",
		"INVALID_DNS_ADDRESS":           "err.validation.invalidDnsAddress",
		"UNSUPPORTED_DNS_PROTOCOL":      "err.validation.unsupportedDnsProtocol",
		"DNS_BOOTSTRAP_REQUIRED":        "err.validation.dnsBootstrapRequired",
		"INVALID_DNS_REQUIREMENT":       "err.validation.invalidDnsRequirement",
		"INVALID_BINDING":               "err.validation.invalidBinding",
		"INVALID_REFERENCE":             "err.validation.invalidReference",
		"CYCLE_DETECTED":                "err.validation.cycleDetected",
	}
	for code, wantKey := range cases {
		res := invalidConfigurationChange(code)
		if res.Error == nil || res.Error.MessageKey != wantKey {
			t.Fatalf("code %s: got messageKey %v, want %s", code, res.Error, wantKey)
		}
	}

	// Each issue keeps its own row and precise path instead of one generic key.
	result := resources.ValidationResult{Issues: []resources.ValidationIssue{
		{Code: "INVALID_DNS_BOOTSTRAP", Path: "localDns.resolvers[1].bootstrapId"},
		{Code: "INVALID_DNS_ADDRESS", Path: "localDns.resolvers[2].address"},
	}}
	problem := validationProblem[resources.Configuration](result)
	if problem.Error == nil || len(problem.Error.FieldIssues) != 2 {
		t.Fatalf("expected two field issues, got %+v", problem.Error)
	}
	first, second := problem.Error.FieldIssues[0], problem.Error.FieldIssues[1]
	if first.Path != "localDns.resolvers[1].bootstrapId" || first.MessageKey != "err.validation.invalidDnsBootstrap" {
		t.Fatalf("unexpected first issue: %+v", first)
	}
	if second.Path != "localDns.resolvers[2].address" || second.MessageKey != "err.validation.invalidDnsAddress" {
		t.Fatalf("unexpected second issue: %+v", second)
	}
	if problem.Error.Code != "INVALID_DNS_BOOTSTRAP" || problem.Error.MessageKey != first.MessageKey {
		t.Fatalf("problem header should mirror the first issue: %+v", problem.Error)
	}

	// finishConfigurationRefresh uses err.sourcerefresh.sourceRequestCancelled when cancelled.
	ctx := t.Context()
	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	configs := NewConfigService(host)
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	work := &configurationRefresh{ctx: cancelledCtx, cancel: cancel, epoch: host.generation}
	configs.refreshingConfigs = map[string]*configurationRefresh{"cfg-1": work}
	cancelledRes := configs.finishConfigurationRefresh(ctx, &resources.Configuration{ID: "cfg-1"}, assembledMihomoImport{Configuration: resources.Configuration{ID: "cfg-1"}}, work)
	if cancelledRes.OK || cancelledRes.Error.Code != "SOURCE_REQUEST_CANCELLED" || cancelledRes.Error.MessageKey != "err.sourcerefresh.sourceRequestCancelled" {
		t.Fatalf("unexpected cancelled result: %+v", cancelledRes)
	}
	delete(configs.refreshingConfigs, "cfg-1")
}

func TestLocalYamlEmptyProviderImportAndRestore(t *testing.T) {
	ctx := t.Context()
	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	configs := NewConfigService(host)

	// Local YAML import with an empty HTTP provider + restore-management on HTTP provider.
	providerBody := "proxies: []\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, providerBody)
	}))
	defer server.Close()

	yamlPath := filepath.Join(t.TempDir(), "local.yaml")
	yamlDoc := fmt.Sprintf("proxy-providers:\n  airport:\n    type: http\n    url: %s/sub\nproxy-groups:\n  - name: Auto\n    type: select\n    use: [airport]\nrules:\n  - MATCH,Auto\n", server.URL)
	if err := os.WriteFile(yamlPath, []byte(yamlDoc), 0600); err != nil {
		t.Fatal(err)
	}
	handle, err := configs.importFiles.AddSelection(yamlPath, configurationImportPurpose)
	if err != nil {
		t.Fatal(err)
	}
	imported := requireGenerationResult(t, configs.ImportConfiguration(ctx, ConfigurationImportRequest{
		Name: "Local YAML Empty Provider", FileHandle: handle,
	}))
	cfg := imported.Configuration
	sourceID := string(cfg.Snapshot.Sources[0].ID)

	// Take over the HTTP provider on the locally-imported YAML config (Origin.URL == "").
	cfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "take-over",
		Resource: resources.Ref{Kind: "source", ID: sourceID}, Confirmed: true,
	}))
	tree := requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: cfg.ID}))
	if !slices.Contains(tree.Restorable, resources.Ref{Kind: "source", ID: sourceID}) {
		t.Fatalf("expected HTTP provider on local YAML to be restorable, got %+v", tree.Restorable)
	}

	// Provider now serves a node; restore-management must succeed via refreshRestoring with item.ID.
	providerBody = "proxies:\n  - {name: Alpha, type: ss, server: 127.0.0.1, port: 8388, cipher: aes-128-gcm, password: pass}\n"
	restored := requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "restore-management",
		Resource: resources.Ref{Kind: "source", ID: sourceID}, Confirmed: true,
	}))
	if !restored.Snapshot.Sources[0].Managed || len(restored.Snapshot.Sources[0].Nodes) != 1 {
		t.Fatalf("HTTP provider restore failed on local YAML: %+v", restored.Snapshot.Sources[0])
	}

	// Suppressing the HTTP provider on local YAML keeps it in both tree.Suppressed and tree.Restorable.
	suppressed := requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: restored.Revision, Kind: "delete-resource",
		Resource: resources.Ref{Kind: "source", ID: sourceID}, Confirmed: true,
	}))
	tree = requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: cfg.ID}))
	if !slices.Contains(tree.Suppressed, resources.Ref{Kind: "source", ID: sourceID}) ||
		!slices.Contains(tree.Restorable, resources.Ref{Kind: "source", ID: sourceID}) {
		t.Fatalf("expected suppressed HTTP provider on local YAML to remain restorable: suppressed=%+v restorable=%+v", tree.Suppressed, tree.Restorable)
	}
	unSuppressed := requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: suppressed.Revision, Kind: "restore-management",
		Resource: resources.Ref{Kind: "source", ID: sourceID}, Confirmed: true,
	}))
	if unSuppressed.Snapshot.Sources[0].Suppressed || !unSuppressed.Snapshot.Sources[0].Managed {
		t.Fatalf("suppressed HTTP provider restore failed on local YAML: %+v", unSuppressed.Snapshot.Sources[0])
	}
}

func TestConfigurationReadFailureIsNotNotFound(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	configs := NewConfigService(NewWorkspaceService(workspace))
	missing := uuid.NewString()

	// A genuinely absent configuration is reported as NOT_FOUND.
	notFound := configs.getConfiguration(ctx, GroupRequest{ID: missing})
	if notFound.OK || notFound.Error.Code != "NOT_FOUND" {
		t.Fatalf("expected NOT_FOUND for missing configuration, got %+v", notFound)
	}

	// A storage or decryption failure must be reported as a read failure, never
	// disguised as NOT_FOUND.
	failedCtx, cancel := context.WithCancel(ctx)
	cancel()
	readFailed := configs.getConfiguration(failedCtx, GroupRequest{ID: missing})
	if readFailed.OK || readFailed.Error.Code != "RESOURCE_READ_FAILED" {
		t.Fatalf("expected RESOURCE_READ_FAILED for cancelled read, got %+v", readFailed)
	}

	tree := configs.GetConfigurationTree(failedCtx, ConfigurationTreeRequest{ConfigID: missing})
	if tree.OK || tree.Error.Code != "RESOURCE_READ_FAILED" {
		t.Fatalf("expected RESOURCE_READ_FAILED from tree read, got %+v", tree)
	}
}

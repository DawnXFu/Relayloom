package desktop

import (
	"fmt"
	"path/filepath"
	"testing"

	"go.yaml.in/yaml/v3"

	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/domain/resources"
)

func TestRoutingEditorSelectsSourceAndRejectsStaleDraft(t *testing.T) {
	ctx := t.Context()
	const fixture = "proxies:\n  - {name: Example, type: ss, server: 192.0.2.1, port: 8388, cipher: aes-128-gcm, password: example}\nrules:\n  - MATCH,%s\n"
	w, host, configs, _ := open0039Workspace(t, filepath.Join(t.TempDir(), "workspace"))
	policies := NewPolicyService(host)
	importConfig := func(name, outbound string) resources.Configuration {
		t.Helper()
		return requireGenerationResult(t, importMihomoFromFile(t, configs, name, fmt.Sprintf(fixture, outbound))).Configuration
	}
	a := importConfig("A", "DIRECT")
	b := importConfig("B", "REJECT")
	importConfig("C", "DIRECT")
	state := requireGenerationResult(t, policies.GetRoutingEditor(ctx, a.ID))
	if state.Policy == nil || state.Policy.Origin.SourceConfigID != a.ID {
		t.Fatalf("unexpected initial origin: %+v", state.Policy)
	}
	candidates := requireGenerationResult(t, policies.ListRoutingUpstreams(ctx, a.ID, "B", ""))
	if len(*candidates) != 1 || (*candidates)[0].ConfigID != b.ID {
		t.Fatalf("unexpected B candidates: %+v", *candidates)
	}
	source := (*candidates)[0]
	draft := RoutingChangeDraft{
		ConfigRevision: state.ConfigRevision, PolicyRevision: state.Policy.Revision,
		SourceConfigID: source.ConfigID, SourceOriginID: source.OriginID,
		SourceRevision: source.Revision, Mode: resources.PolicyFollow,
	}
	preview := requireGenerationResult(t, policies.PreviewRoutingChange(ctx, a.ID, draft))
	if preview.Diagnostic != "" || len(preview.EffectiveRules) != 1 || preview.EffectiveRules[0].Outbound.ID != "REJECT" {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	unchanged := requireGenerationResult(t, policies.GetRoutingEditor(ctx, a.ID))
	if unchanged.Policy.Origin.SourceConfigID != a.ID || unchanged.Policy.Revision != state.Policy.Revision {
		t.Fatal("preview changed the persisted strategy")
	}
	saved := requireGenerationResult(t, policies.SaveRoutingChange(ctx, a.ID, draft))
	if saved.Policy.Origin.SourceConfigID != b.ID || len(saved.EffectiveRules) != 1 || saved.EffectiveRules[0].Outbound.ID != "REJECT" {
		t.Fatalf("unexpected saved strategy: %+v", saved)
	}
	configs.generatePending(ctx)
	artifact, err := w.GenerationState(ctx, a.Targets[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var generated struct{ Rules []string }
	if err := yaml.Unmarshal(artifact.Artifact, &generated); err != nil {
		t.Fatal(err)
	}
	expected := "MATCH," + preview.EffectiveRules[0].Outbound.ID
	if len(generated.Rules) != 1 || generated.Rules[0] != expected {
		t.Fatalf("generation disagreed with preview: got %v, want [%s]", generated.Rules, expected)
	}
	replayed := policies.SaveRoutingChange(ctx, a.ID, draft)
	if replayed.OK || replayed.Error == nil || replayed.Error.Code != "REVISION_CONFLICT" {
		t.Fatalf("stale draft was not rejected: %+v", replayed)
	}
}

func TestImportedRoutingSnapshotPersistsIndependently(t *testing.T) {
	ctx := t.Context()
	const fixture = "proxies:\n  - {name: Example, type: ss, server: 192.0.2.1, port: 8388, cipher: aes-128-gcm, password: example}\nrules:\n  - MATCH,%s\n"
	_, host, configs, _ := open0039Workspace(t, filepath.Join(t.TempDir(), "workspace"))
	policies := NewPolicyService(host)
	imp := requireGenerationResult(t, importMihomoFromFile(t, configs, "Routing snapshot", fmt.Sprintf(fixture, "DIRECT")))
	readSnapshot := func(wantOutbound string) *resources.ImportedRoutingSnapshot {
		t.Helper()
		cfg, err := configs.configuration(ctx, imp.Configuration.ID)
		if err != nil {
			t.Fatal(err)
		}
		if cfg == nil || cfg.Snapshot == nil || cfg.Snapshot.Origin == nil {
			t.Fatal("persisted configuration is missing its imported input")
		}
		snapshot := cfg.Snapshot.Routing
		if snapshot == nil || snapshot.OriginID != cfg.Snapshot.Origin.ID || snapshot.Revision == "" ||
			len(snapshot.Rules) != 1 || !snapshot.Rules[0].Final ||
			snapshot.Rules[0].Outbound != (resources.Ref{Kind: "builtin", ID: wantOutbound}) {
			t.Fatalf("unexpected imported routing snapshot: %+v", snapshot)
		}
		return snapshot
	}
	before := readSnapshot("DIRECT")
	policy := requireGenerationResult(t, policies.GetRoutingPolicy(ctx, imp.Configuration.RoutingPolicyRef))
	policy.Mode = resources.RoutingReplace
	policy.LocalRules = []resources.RoutingRule{{
		ID: "local-final", Name: "Local final", Final: true,
		Outbound: resources.Ref{Kind: "builtin", ID: "REJECT"},
	}}
	requireGenerationResult(t, policies.UpdateRoutingPolicy(ctx, RoutingPolicyDraft{
		Definition: *policy, ExpectedRevision: policy.Revision,
	}))
	if current := readSnapshot("DIRECT"); current.Revision != before.Revision {
		t.Fatal("local policy edit changed the imported snapshot revision")
	}
	// Supply a local document at the refresh input boundary. Exercise the
	// production assembly and transaction without opening a listener.
	current, work, problem := configs.beginConfigurationRefresh(ctx, imp.Configuration.ID, "")
	if problem != nil {
		t.Fatalf("begin refresh: %+v", problem)
	}
	defer configs.endConfigurationRefresh(current.ID, work)
	raw := []byte(fmt.Sprintf(fixture, "REJECT"))
	draft, issue := sourceinput.ImportMihomo(ctx, raw, nil)
	if issue != nil {
		t.Fatalf("parse refresh fixture: %+v", issue)
	}
	origin := *current.Snapshot.Origin
	origin.Raw = raw
	assembled, _, err := assembleMihomo(draft, current.Name, &origin, work.key, current, work.ruleSets)
	if err != nil {
		t.Fatal(err)
	}
	assembled.Configuration, err = resources.MergeUpstreamDefinitions(*current, assembled.Configuration, timestamp())
	if err != nil {
		t.Fatal(err)
	}
	requireGenerationResult(t, configs.finishConfigurationRefresh(ctx, current, assembled, work))
	if current := readSnapshot("REJECT"); current.Revision == before.Revision {
		t.Fatal("upstream routing refresh did not advance the imported snapshot revision")
	}
}

package desktop

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/platform"
	"relayloom/internal/infrastructure/sqlite"
)

func TestGenerationTracksActualDependenciesWithoutDetectionKernel(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	configs, sources, policies := NewConfigService(host), NewSourceService(host), NewPolicyService(host)
	draft := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{Name: "Test", Kind: "text", Text: "ss://aes-128-gcm:fixture@127.0.0.1:8742#node"}))
	src := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: draft.Token}))
	rp := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Reject Final", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "final", Name: "兜底", Final: true, Outbound: resources.Ref{Kind: "builtin", ID: "REJECT"}}},
	}}))
	cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "Test", Scope: []resources.Ref{{Kind: "source", ID: src.SourceID}},
		RoutingPolicyRef: rp.ID,
		Targets:          []resources.Target{{Format: "uri_base64"}, {Format: "mihomo"}, {Format: "singbox"}},
	}}))
	configs.generatePending(ctx)
	plans := make(map[string]sqlite.GenerationPlan)
	previous := make(map[string]generation.State)
	for _, target := range cfg.Targets {
		state, err := workspace.GenerationState(ctx, target.ID)
		if err != nil || len(state.Artifact) == 0 || state.LastSuccess == "" || len(state.Diagnostics) != 0 {
			t.Fatalf("initial %s state missing: %v %v", target.Format, err, state.Diagnostics)
		}
		previous[target.ID] = state
		plan, err := workspace.ReadGenerationPlan(ctx, target.ID)
		if err != nil || plan.DependencyHash == "" || plan.DesiredEpoch != 1 || plan.AppliedEpoch != 1 {
			t.Fatalf("unpublished initial plan %v %v", plan, err)
		}
		plans[target.ID] = plan
	}
	// Unrelated configuration edit should not invalidate existing target artifacts.
	rpUnrelated := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Unrelated Final", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "final", Name: "兜底", Final: true, Outbound: resources.Ref{Kind: "builtin", ID: "DIRECT"}}},
	}}))
	_ = requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:             "Unrelated",
		RoutingPolicyRef: rpUnrelated.ID,
	}}))
	configs.generatePending(ctx)
	for _, target := range cfg.Targets {
		plan, err := workspace.ReadGenerationPlan(ctx, target.ID)
		if err != nil {
			t.Fatal(err)
		}
		state, err := workspace.GenerationState(ctx, target.ID)
		old := previous[target.ID]
		if err != nil || state.LastSuccess != old.LastSuccess || state.Digest != old.Digest || !bytes.Equal(state.Artifact, old.Artifact) {
			t.Fatalf("%s lost last valid artifact", target.Format)
		}
		if plan.DesiredEpoch != 1 || plan.AppliedEpoch != 1 || plan.DependencyHash != plans[target.ID].DependencyHash || len(state.Diagnostics) != 0 {
			t.Fatalf("unrelated settings or policy edits invalidated %s: %v %v", target.Format, plan, state.Diagnostics)
		}
	}
}

func TestGenerationCASDiscardsResolvedOlderSnapshot(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	configs, sources, policies := NewConfigService(host), NewSourceService(host), NewPolicyService(host)
	draft := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{Name: "Fixture", Kind: "text", Text: "ss://aes-128-gcm:fixture@127.0.0.1:8742#node"}))
	src := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: draft.Token}))
	rp := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Fixture Final", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "final", Name: "Final", Final: true, Outbound: resources.Ref{Kind: "builtin", ID: "DIRECT"}}},
	}}))
	config := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "Fixture", Scope: []resources.Ref{{Kind: "source", ID: src.SourceID}},
		RoutingPolicyRef: rp.ID,
		Targets:          []resources.Target{{Format: "uri_base64"}},
	}}))
	jobs, retry := configs.generationRuntime.Pending(ctx, nil)
	if retry || len(jobs) != 1 {
		t.Fatal("initial job missing")
	}
	config.Scope = nil
	_ = requireGenerationResult(t, configs.Update(ctx, ConfigDraft{Definition: *config, ExpectedRevision: config.Revision}))
	configs.generatePending(ctx)
	configs.generationRuntime.Execute(ctx, jobs[0])
	state, err := workspace.GenerationState(ctx, config.Targets[0].ID)
	if err != nil || len(state.Artifact) != 0 || len(state.Diagnostics) == 0 {
		t.Fatal("stale job overwrote newer state")
	}
	plan, err := workspace.ReadGenerationPlan(ctx, config.Targets[0].ID)
	if err != nil || plan.DesiredEpoch != 2 || plan.AppliedEpoch != 2 {
		t.Fatalf("unexpected epoch %v %v", plan, err)
	}
}

func TestGenerationWorkerWakesAndPublishesLatestEdits(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	configs, sources, policies := NewConfigService(host), NewSourceService(host), NewPolicyService(host)
	var worker sync.WaitGroup
	worker.Go(func() { configs.generationRuntime.Run(ctx) })
	defer func() { cancel(); worker.Wait() }()
	draft := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{Name: "Worker", Kind: "text", Text: "ss://aes-128-gcm:fixture@127.0.0.1:8742#node"}))
	src := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: draft.Token}))
	rp := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Worker Final", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "final", Name: "兜底", Final: true, Outbound: resources.Ref{Kind: "builtin", ID: "REJECT"}}},
	}}))
	cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "Worker", Scope: []resources.Ref{{Kind: "source", ID: src.SourceID}},
		RoutingPolicyRef: rp.ID,
		Targets:          []resources.Target{{Format: "mihomo"}},
	}}))
	for _, selection := range []string{"DIRECT", "REJECT", "DIRECT"} {
		rp.LocalRules[0].Outbound = resources.Ref{Kind: "builtin", ID: selection}
		rp = requireGenerationResult(t, policies.UpdateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: *rp, ExpectedRevision: rp.Revision}))
	}
	ticks := time.NewTicker(20 * time.Millisecond)
	defer ticks.Stop()
	for ctx.Err() == nil {
		plan, err := workspace.ReadGenerationPlan(ctx, cfg.Targets[0].ID)
		if err == nil && plan.AppliedEpoch > 0 {
			state, err := workspace.GenerationState(ctx, cfg.Targets[0].ID)
			if err != nil || !bytes.Contains(state.Artifact, []byte("MATCH,DIRECT")) || plan.AppliedEpoch != plan.DesiredEpoch {
				t.Fatal("stale result was observable")
			}
			return
		}
		select {
		case <-ctx.Done():
		case <-ticks.C:
		}
	}
	t.Fatal("worker did not publish final snapshot")
}

func TestGenerationRetainsLastValidAndRevokesRemovedTarget(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "workspace")
	workspace, err := sqlite.OpenWorkspace(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { workspace.Close() }()
	host := NewWorkspaceService(workspace)
	configs, sources := NewConfigService(host), NewSourceService(host)
	draft := sources.PreviewImport(ctx, ImportDraft{Name: "Fixture", Kind: "text", Text: "ss://aes-128-gcm:fixture-credential@127.0.0.1:12345#fixture"})
	if !draft.OK {
		t.Fatal(draft.Error)
	}
	imported := sources.CommitImport(ctx, ImportConfirmation{Token: draft.Data.Token})
	if !imported.OK {
		t.Fatal(imported.Error)
	}
	created := configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{Name: "Fixture", Scope: []resources.Ref{{Kind: "source", ID: imported.Data.SourceID}}, Targets: []resources.Target{{Format: "uri_base64"}}}})
	if !created.OK {
		t.Fatal(created.Error)
	}
	configs.generatePending(ctx)
	config := *created.Data
	id := config.Targets[0].ID
	target := GroupRequest{ID: id}
	first := configs.GetArtifactStatus(ctx, target)
	if !first.OK || first.Data.State != "current" || first.Data.Digest == "" || first.Data.LastSuccess == "" {
		t.Fatal("missing initial artifact")
	}
	if !configs.SetSubscriptionEnabled(ctx, SubscriptionChange{ID: id, Enabled: true}).OK {
		t.Fatal("enable subscription failed")
	}
	entry, err := workspace.Subscription(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	token := slices.Clone(entry.Token)
	defer clear(token)
	clear(entry.Token)
	config.Scope = nil
	updated := configs.Update(ctx, ConfigDraft{Definition: config, ExpectedRevision: config.Revision})
	if !updated.OK {
		t.Fatal(updated.Error)
	}
	configs.generatePending(ctx)
	if err := workspace.Close(); err != nil {
		t.Fatal(err)
	}
	workspace, err = sqlite.OpenWorkspace(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	configs = NewConfigService(NewWorkspaceService(workspace))
	stale := configs.GetArtifactStatus(ctx, target)
	if !stale.OK || stale.Data.State != "stale" || stale.Data.Digest != first.Data.Digest || stale.Data.LastSuccess != first.Data.LastSuccess {
		t.Fatal("restart lost last valid artifact")
	}
	state, err := workspace.GenerationState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(state.Artifact)
	path = filepath.Join(t.TempDir(), "export.txt")
	if err := platform.WriteFileRestricted(path, state.Artifact); err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(file)
	served, media, filename := configs.subscriptionContent(ctx, token)
	if media == "" || filename == "" || !bytes.Equal(served, file) {
		t.Fatal("persisted subscription and file export differ after restart")
	}
	config = *updated.Data
	config.Targets = nil
	impact := configs.PreviewImpact(ctx, ConfigDraft{Definition: config, ExpectedRevision: config.Revision})
	if !impact.OK || !configs.ConfirmImpact(ctx, GroupConfirmation{Token: impact.Data.Token}).OK {
		t.Fatal("removal failed")
	}
	removed, err := workspace.GenerationState(ctx, id)
	if err != nil || removed.Digest != "" || len(removed.Artifact) != 0 {
		t.Fatal("removed target retains artifact")
	}
}

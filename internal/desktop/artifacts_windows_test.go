package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

type fixtureValidator struct {
	policy string
	code   string
}

func (v fixtureValidator) Fingerprint(format string) string { return format + "/" + v.policy }
func (v fixtureValidator) Validate(_ context.Context, _ string, _ []byte) []generation.Diagnostic {
	if v.code == "" {
		return nil
	}
	return []generation.Diagnostic{{Code: v.code, Field: "kernel"}}
}

func TestGenerationTracksActualDependenciesAndFullTargetFailure(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	configs, sources, policies := NewConfigService(host), NewSourceService(host), NewPoliciesService(host)
	configs.validator = fixtureValidator{policy: "allowed"}
	draft := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{Name: "Test", Kind: "text", Text: "ss://aes-128-gcm:fixture@127.0.0.1:8742#node"}))
	src := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: draft.Token}))
	routing := requireGenerationResult(t, policies.CreateRouting(ctx, RoutingDraft{Name: "Routing", Classifications: []resources.Classification{{Name: "兜底", Final: true}}}))
	cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "Test", Scope: []resources.Ref{{Kind: "source", ID: src.SourceID}},
		RoutingPolicyID: routing.ID, RoutingBindings: []resources.Binding{{RequirementID: routing.Classifications[0].ID, Outbound: resources.Ref{Kind: "builtin", ID: "REJECT"}}},
		Targets: []resources.Target{{Format: "uri_base64"}, {Format: "mihomo"}, {Format: "singbox"}},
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
	_ = requireGenerationResult(t, policies.CreateRouting(ctx, RoutingDraft{Name: "Unrelated", Classifications: []resources.Classification{{Name: "兜底", Final: true}}}))
	_ = requireGenerationResult(t, policies.CreateDNS(ctx, DNSDraft{Policy: resources.DNSPolicy{
		Name: "Unrelated DNS", DefaultResolverID: "r", Requirements: []resources.DNSRequirement{{ID: "q", Name: "requirement"}},
		Resolvers: []resources.DNSResolver{{ID: "r", Name: "resolver", Address: "127.0.0.1:5300", Protocol: "udp", RequirementID: "q"}},
	}}))
	configs.validator = fixtureValidator{policy: "withdrawn", code: "KERNEL_UNAPPROVED"}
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
		if target.Format == "uri_base64" {
			if plan.DesiredEpoch != 1 || plan.DependencyHash != plans[target.ID].DependencyHash || len(state.Diagnostics) != 0 {
				t.Fatal("unrelated edits regenerated the nodes-only target")
			}
		} else if plan.DesiredEpoch != 2 || plan.AppliedEpoch != 2 || plan.DependencyHash == plans[target.ID].DependencyHash || !slices.ContainsFunc(state.Diagnostics, func(d generation.Diagnostic) bool { return d.Code == "KERNEL_UNAPPROVED" }) {
			t.Fatalf("kernel policy changed without a failed target attempt: %v %v", plan, state.Diagnostics)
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
	configs, sources := NewConfigService(host), NewSourceService(host)
	draft := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{Name: "Fixture", Kind: "text", Text: "ss://aes-128-gcm:fixture@127.0.0.1:8742#node"}))
	src := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: draft.Token}))
	config := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "Fixture", Scope: []resources.Ref{{Kind: "source", ID: src.SourceID}}, Targets: []resources.Target{{Format: "uri_base64"}},
	}}))
	jobs, retry := configs.generationJobs(ctx, nil)
	if retry || len(jobs) != 1 {
		t.Fatal("initial job missing")
	}
	config.Scope = nil
	_ = requireGenerationResult(t, configs.Update(ctx, ConfigDraft{Definition: *config, ExpectedRevision: config.Revision}))
	configs.generatePending(ctx)
	configs.generate(ctx, jobs[0])
	state, err := workspace.GenerationState(ctx, config.Targets[0].ID)
	if err != nil || len(state.Artifact) != 0 || len(state.Diagnostics) == 0 {
		t.Fatal("stale job overwrote newer state")
	}
	plan, err := workspace.ReadGenerationPlan(ctx, config.Targets[0].ID)
	if err != nil || plan.DesiredEpoch != 2 || plan.AppliedEpoch != 2 {
		t.Fatalf("unexpected epoch %v %v", plan, err)
	}
}

type blockingValidator struct {
	once             sync.Once
	started, release chan struct{}
}

func (v *blockingValidator) Validate(ctx context.Context, _ string, _ []byte) []generation.Diagnostic {
	v.once.Do(func() {
		close(v.started)
		select {
		case <-v.release:
		case <-ctx.Done():
		}
	})
	return nil
}

func TestGenerationWorkerWakesCoalescesAndRejectsInFlightArtifact(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	configs, sources, policies := NewConfigService(host), NewSourceService(host), NewPoliciesService(host)
	validator := &blockingValidator{started: make(chan struct{}), release: make(chan struct{})}
	configs.validator = validator
	var worker sync.WaitGroup
	worker.Go(func() { configs.generationLoop(ctx) })
	defer func() { cancel(); worker.Wait() }()
	draft := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{Name: "Worker", Kind: "text", Text: "ss://aes-128-gcm:fixture@127.0.0.1:8742#node"}))
	src := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: draft.Token}))
	routing := requireGenerationResult(t, policies.CreateRouting(ctx, RoutingDraft{Name: "Route", Classifications: []resources.Classification{{Name: "兜底", Final: true}}}))
	cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name: "Worker", Scope: []resources.Ref{{Kind: "source", ID: src.SourceID}},
		RoutingPolicyID: routing.ID, RoutingBindings: []resources.Binding{{RequirementID: routing.Classifications[0].ID, Outbound: resources.Ref{Kind: "builtin", ID: "REJECT"}}},
		Targets: []resources.Target{{Format: "mihomo"}},
	}}))
	select {
	case <-validator.started:
	case <-ctx.Done():
		t.Fatal("committed changes did not wake worker")
	}
	for _, selection := range []string{"DIRECT", "REJECT", "DIRECT"} {
		cfg.RoutingBindings[0].Outbound.ID = selection
		cfg = requireGenerationResult(t, configs.Update(ctx, ConfigDraft{Definition: *cfg, ExpectedRevision: cfg.Revision}))
	}
	close(validator.release)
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
	token := base64.RawURLEncoding.EncodeToString(entry.Token)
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
	if err := writeArtifact(path, state.Artifact); err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(file)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	server := configs.subscriptionHTTP(address)
	defer server.Close()
	go func() { _ = server.Serve(listener) }()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/s/"+token, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	served, err := io.ReadAll(response.Body)
	defer clear(served)
	if err != nil || response.StatusCode != http.StatusOK || !bytes.Equal(served, file) {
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

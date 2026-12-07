package desktop

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

// generatePending drains every pending publication on the calling goroutine.
// The shipped runtime is woken by the workspace notification and waits out the
// debounce window; a test that asserts on persisted artifacts wants the same
// planning and execution without that wait.
func (s *ConfigService) generatePending(ctx context.Context) {
	jobs, _ := s.generationRuntime.Pending(ctx, nil)
	for _, job := range jobs {
		s.generationRuntime.Execute(ctx, job)
	}
}

// resumeFixture opens a workspace under root with one source and one mihomo
// target that has not been rendered yet.
func resumeFixture(t *testing.T, ctx context.Context, root string) (*WorkspaceService, *ConfigService, string) {
	t.Helper()
	workspace, err := sqlite.OpenWorkspace(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	host := NewWorkspaceService(workspace)
	sources, configs := NewSourceService(host), NewConfigService(host)
	draft := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{
		Name: "Resume", Kind: "text", Text: "ss://aes-128-gcm:fixture@127.0.0.1:8742#node",
	}))
	source := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: draft.Token}))
	config := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:    "Resume",
		Scope:   []resources.Ref{{Kind: "source", ID: source.SourceID}},
		Targets: []resources.Target{{Format: "mihomo"}},
	}}))
	return host, configs, config.Targets[0].ID
}

// TestGenerationResumesAPendingTargetAfterRestart pins the durable-plan
// recovery path: a process that stopped between reserving a plan and publishing
// it leaves the desired epoch ahead of the applied one, and the next process
// publishes from that plan instead of waiting for another edit.
func TestGenerationResumesAPendingTargetAfterRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	root := filepath.Join(t.TempDir(), "workspace")
	host, configs, targetID := resumeFixture(t, ctx, root)
	// Plan without publishing, which is the state a crash between reservation
	// and commit leaves behind.
	jobs, retry := configs.generationRuntime.Pending(ctx, nil)
	if retry || len(jobs) != 1 {
		t.Fatalf("expected one pending job, got %d (retry %v)", len(jobs), retry)
	}
	plan, err := host.workspace.ReadGenerationPlan(ctx, targetID)
	if err != nil || plan.DesiredEpoch != 1 || plan.AppliedEpoch != 0 {
		t.Fatalf("pending plan was not persisted: %+v %v", plan, err)
	}
	if err := host.workspace.Close(); err != nil {
		t.Fatal(err)
	}

	workspace, err := sqlite.OpenWorkspace(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	configs = NewConfigService(NewWorkspaceService(workspace))
	if err := configs.ServiceStartup(ctx, application.ServiceOptions{}); err != nil {
		t.Fatal(err)
	}
	defer configs.ServiceShutdown()
	i18WaitArtifact(t, ctx, configs, targetID, func(status ArtifactStatus) bool { return status.State == "current" })
	plan, err = workspace.ReadGenerationPlan(ctx, targetID)
	if err != nil || plan.DesiredEpoch != 1 || plan.AppliedEpoch != 1 {
		t.Fatalf("recovered plan did not settle: %+v %v", plan, err)
	}
}

// TestGenerationDropsASnapshotFromASupersededWorkspace covers the restore
// window. A restore bumps the workspace generation before it replaces the
// database, so a job planned in the previous generation describes a workspace
// that no longer exists; committing it would publish an artifact for the wrong
// configuration set.
func TestGenerationDropsASnapshotFromASupersededWorkspace(t *testing.T) {
	ctx := t.Context()
	host, configs, targetID := resumeFixture(t, ctx, filepath.Join(t.TempDir(), "workspace"))
	defer host.workspace.Close()
	jobs, retry := configs.generationRuntime.Pending(ctx, nil)
	if retry || len(jobs) != 1 {
		t.Fatalf("expected one pending job, got %d (retry %v)", len(jobs), retry)
	}
	host.mu.Lock()
	host.generation++
	host.mu.Unlock()
	configs.generationRuntime.Execute(ctx, jobs[0])

	status := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: targetID}))
	if status.State != "missing" || status.Digest != "" || status.LastSuccess != "" {
		t.Fatalf("superseded snapshot was published: %+v", status)
	}
	state, err := host.workspace.GenerationState(ctx, targetID)
	if err != nil || len(state.Artifact) != 0 || state.LastSuccess != "" {
		t.Fatalf("superseded snapshot reached the artifact record: %+v %v", state, err)
	}
}

// TestGenerationStopsPublishingAfterShutdown pins the shutdown order the host
// depends on: once ServiceShutdown returns, the loop has stopped, so a later
// write cannot trigger a publication against a workspace the host is about to
// close.
func TestGenerationStopsPublishingAfterShutdown(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	host, configs, targetID := resumeFixture(t, ctx, filepath.Join(t.TempDir(), "workspace"))
	defer host.workspace.Close()
	if err := configs.ServiceStartup(ctx, application.ServiceOptions{}); err != nil {
		t.Fatal(err)
	}
	i18WaitArtifact(t, ctx, configs, targetID, func(status ArtifactStatus) bool { return status.State == "current" })
	if err := configs.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-configs.generationStopped:
	case <-ctx.Done():
		t.Fatal("the runtime loop outlived the service shutdown")
	}

	// A target created after shutdown must stay unpublished: the loop is gone and
	// the host closes the database right after this point.
	sources := NewSourceService(host)
	draft := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{
		Name: "Later", Kind: "text", Text: "ss://aes-128-gcm:fixture@127.0.0.1:8743#later",
	}))
	later := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: draft.Token}))
	laterConfig := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:    "Later",
		Scope:   []resources.Ref{{Kind: "source", ID: later.SourceID}},
		Targets: []resources.Target{{Format: "mihomo"}},
	}}))
	time.Sleep(500 * time.Millisecond)
	status := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: laterConfig.Targets[0].ID}))
	if status.State != "missing" {
		t.Fatalf("the stopped runtime published after shutdown: %+v", status)
	}
}

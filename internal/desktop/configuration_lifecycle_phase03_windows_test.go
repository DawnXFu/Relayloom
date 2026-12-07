package desktop

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

// TestConfigurationImpactConfirmationExpiresWhenWorkspaceMoves pins the
// handshake: a preview prepared against one workspace revision cannot be
// confirmed after another write moved that revision.
func TestConfigurationImpactConfirmationExpiresWhenWorkspaceMoves(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	configs := NewConfigService(NewWorkspaceService(workspace))

	created := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:    "Move target",
		Targets: []resources.Target{{Format: "mihomo"}},
	}}))
	draft := *created
	draft.Targets = nil
	preview := requireGenerationResult(t, configs.PreviewImpact(ctx, ConfigDraft{Definition: draft, ExpectedRevision: created.Revision}))
	if !slices.Equal(preview.RemovedTargets, []string{created.Targets[0].ID}) {
		t.Fatalf("preview did not describe the removed target: %+v", preview)
	}

	requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{Name: "Unrelated write"}}))

	stale := configs.ConfirmImpact(ctx, GroupConfirmation{Token: preview.Token})
	if stale.OK || stale.Error.Code != "STALE_CONFIRMATION" || stale.Error.MessageKey != "err.configurations.staleConfirmation" {
		t.Fatalf("confirmation survived a workspace move: %+v", stale)
	}
}

// TestConfigurationDeleteRetiresTargets checks the delete handshake reaches the
// repository cascade: the definition and its owned target identities are gone.
func TestConfigurationDeleteRetiresTargets(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	configs := NewConfigService(NewWorkspaceService(workspace))

	created := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:    "Delete me",
		Targets: []resources.Target{{Format: "mihomo"}},
	}}))
	targetID := created.Targets[0].ID
	preview := requireGenerationResult(t, configs.PreviewDelete(ctx, RuleImpactRequest{
		ID: created.ID, ExpectedRevision: created.Revision,
	}))
	if !slices.Equal(preview.RemovedTargets, []string{targetID}) {
		t.Fatalf("delete preview did not list the target: %+v", preview)
	}
	sequence := requireGenerationResult(t, configs.Delete(ctx, GroupConfirmation{Token: preview.Token}))
	if *sequence == "" {
		t.Fatal("delete returned no change sequence")
	}

	if _, err := workspace.ConfigurationByID(ctx, created.ID); !errors.Is(err, sqlite.ErrNotFound) {
		t.Fatalf("deleted configuration is still readable: %v", err)
	}
	catalog, err := workspace.WorkspaceCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	identity, ok := catalog.Identities[targetID]
	if !ok || !identity.Missing || identity.Kind != "target" {
		t.Fatalf("target identity was not retired with the definition: %+v", identity)
	}
}

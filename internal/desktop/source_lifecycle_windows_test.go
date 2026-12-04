package desktop

import (
	"bytes"
	"path/filepath"
	"slices"
	"testing"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func TestSourceRenameAndConfirmedOwnershipDeletePreserveReferencingTargets(t *testing.T) {
	ctx := t.Context()
	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	sources, configs, policies := NewSourceService(host), NewConfigService(host), NewPolicyService(host)
	first := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{Name: "Regular source", Kind: "text",
		Text: "ss://aes-128-gcm:fixture@127.0.0.1:8100#first"}))
	imported := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: first.Token}))
	// A second source stays independent (0030). It exists to prove that
	// deleting the referenced source does not touch unrelated sources.
	second := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{Name: "Second source", Kind: "text",
		Text: "ss://aes-128-gcm:fixture@127.0.0.1:8101#second"}))
	secondImport := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: second.Token}))
	rp := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Surviving Routing", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "final", Name: "Final", Final: true}},
	}}))
	cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:  "Surviving config",
		Scope: []resources.Ref{{Kind: "source", ID: imported.SourceID}},
		Groups: []resources.Group{
			{ID: "leaf", Name: "Leaf", Mode: "select", Members: []resources.Ref{{Kind: "source", ID: imported.SourceID}}},
		},
		RoutingPolicyRef: rp.ID,
		CategoryBindings: map[string]resources.Ref{"final": {Kind: "group", ID: "leaf"}},
		Targets:          []resources.Target{{Format: "uri_base64"}},
	}}))
	configs.generatePending(ctx)
	target := cfg.Targets[0].ID
	old, err := w.GenerationState(ctx, target)
	if err != nil || len(old.Artifact) == 0 {
		t.Fatal("expected initial valid artifact")
	}
	page := requireGenerationResult(t, sources.List(ctx, PageRequest{}))
	if len(page.Items) != 2 {
		t.Fatal("expected two independent sources")
	}
	var current SourceSummary
	for _, item := range page.Items {
		if item.ID == imported.SourceID {
			current = item
		}
	}
	if current.ID != imported.SourceID {
		t.Fatal("imported source missing from the list")
	}
	request := SourceImpactRequest{ID: current.ID, ExpectedRevision: current.Revision}
	checkImpact := func() *SourceDeleteImpact {
		t.Helper()
		impact := requireGenerationResult(t, sources.PreviewDelete(ctx, request))
		if impact.EntryCount != 1 || impact.NodeCount != 1 ||
			!slices.Equal(impact.ConfigurationIDs, []string{cfg.ID}) {
			t.Fatalf("incomplete source deletion impact: %+v", impact)
		}
		return impact
	}
	previousPreview := checkImpact()
	renamed := requireGenerationResult(t, sources.Update(ctx, SourceUpdate{ID: current.ID, Name: "Renamed source", ExpectedRevision: current.Revision}))
	if renamed.Name != "Renamed source" || renamed.ID != current.ID || renamed.Revision == current.Revision {
		t.Fatal("renaming changed identity or omitted revision")
	}
	if retry := sources.Update(ctx, SourceUpdate{ID: current.ID, Name: "Stale", ExpectedRevision: current.Revision}); retry.OK || retry.Error.Code != "REVISION_CONFLICT" {
		t.Fatal("stale rename was accepted")
	}
	if result := sources.Delete(ctx, GroupConfirmation{Token: previousPreview.Token}); result.OK || result.Error.Code != "STALE_CONFIRMATION" {
		t.Fatal("stale source confirmation was accepted")
	}
	configs.generatePending(ctx)
	if state, err := w.GenerationState(ctx, target); err != nil || state.LastSuccess != old.LastSuccess {
		t.Fatal("renamed source regenerated unrelated output")
	}

	catalog, err := w.WorkspaceCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	nodeIDs := catalog.SourceNodes[current.ID]
	if len(nodeIDs) != 1 {
		t.Fatalf("unexpected source nodes: %v", nodeIDs)
	}
	request.ExpectedRevision = renamed.Revision
	confirmed := checkImpact()
	_ = requireGenerationResult(t, sources.Delete(ctx, GroupConfirmation{Token: confirmed.Token}))
	if replay := sources.Delete(ctx, GroupConfirmation{Token: confirmed.Token}); replay.OK {
		t.Fatal("source confirmation was reusable")
	}
	catalog, err = w.WorkspaceCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !catalog.Identities[current.ID].Missing || !catalog.Identities[nodeIDs[0]].Missing {
		t.Fatal("source or node was not tombstoned")
	}
	if listed := requireGenerationResult(t, sources.List(ctx, PageRequest{})); len(listed.Items) != 1 || listed.Items[0].ID != secondImport.SourceID {
		t.Fatal("deleted source remains visible or an independent source was removed")
	}
	if payload, err := w.ReadSourceGraph(ctx, current.ID); err != nil || len(payload) != 0 {
		t.Fatal("deleted source graph payload remains")
	}
	configs.generatePending(ctx)
	stale, err := w.GenerationState(ctx, target)
	if err != nil || !bytes.Equal(stale.Artifact, old.Artifact) || stale.LastSuccess != old.LastSuccess ||
		!slices.ContainsFunc(stale.Diagnostics, func(d generation.Diagnostic) bool { return d.Code == "MISSING_REFERENCE" }) {
		t.Fatalf("dependent target failed to preserve and diagnose the last valid artifact: %+v, %v", stale.Diagnostics, err)
	}
}

func TestSourceDeleteUsesSameOwnershipForManualConnections(t *testing.T) {
	ctx := t.Context()
	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	sources := NewSourceService(NewWorkspaceService(w))
	manual := requireGenerationResult(t, sources.CreateManualDefinition(ctx, ManualDefinitionDraft{
		Name: "Manual", URI: "ss://aes-128-gcm:fixture@127.0.0.1:8100",
	}))
	impact := requireGenerationResult(t, sources.PreviewDelete(ctx, SourceImpactRequest{ID: manual.SourceID, ExpectedRevision: manual.Revision}))
	if impact.EntryCount != 1 || impact.NodeCount != 1 {
		t.Fatalf("manual source ownership was incomplete: %+v", impact)
	}
	_ = requireGenerationResult(t, sources.Delete(ctx, GroupConfirmation{Token: impact.Token}))
	catalog, err := w.WorkspaceCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !catalog.Identities[manual.SourceID].Missing || !catalog.Identities[manual.NodeID].Missing || !catalog.Identities[manual.ID].Missing {
		t.Fatal("manual source, node and definition must share deletion semantics")
	}
}

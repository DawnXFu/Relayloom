package sqlite

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/uuid"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

func openTestWorkspace(t *testing.T) (*Workspace, context.Context) {
	t.Helper()
	ctx := t.Context()
	workspace, err := OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { workspace.Close() })
	return workspace, ctx
}

func TestSelfContainedConfigurationAndSourceImpact(t *testing.T) {
	workspace, ctx := openTestWorkspace(t)
	settings, err := workspace.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	srcID := uuid.NewString()
	entryID := uuid.NewString()
	nodeID := uuid.NewString()
	defID := uuid.NewString()
	if _, err := workspace.CommitSourceInput(ctx, SourceEntryImport{
		SourceID: srcID,
		EntryID:  entryID,
		Name:     "Sub A",
		Kind:     "text",
		Payload:  []byte(`{}`),
		Revision: settings.Revision,
		Graph:    []byte(`{}`),
		Identity: source.IdentityState{
			Nodes:       []source.NodeAnchor{{ID: nodeID, Present: true, Names: []string{"Node 1"}}},
			Definitions: []source.DefinitionAnchor{{ID: defID, NodeID: nodeID, Present: true}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := workspace.SaveRuleSet(ctx, resources.RuleSet{
		ID: "rs1", Name: "Direct", SourceKind: "manual",
		Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "example.com"}},
	}, nil); err != nil {
		t.Fatal(err)
	}
	rp, err := workspace.SaveRoutingPolicy(ctx, resources.RoutingPolicy{
		ID: "rp1", Name: "Main Routing", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{
			{ID: "r1", Name: "Direct", RuleSetIDs: []string{"rs1"}, OutboundHint: "DIRECT"},
			{ID: "rf", Name: "Final", Final: true},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := resources.Configuration{
		ID:               uuid.NewString(),
		Name:             "Main",
		Scope:            []resources.Ref{{Kind: "source", ID: srcID}},
		Groups:           []resources.Group{{ID: "g1", Name: "Auto", Mode: "urltest", Members: []resources.Ref{{Kind: "source", ID: srcID}}}},
		RoutingPolicyRef: rp.ID,
		CategoryBindings: map[string]resources.Ref{
			"r1": {Kind: "builtin", ID: "DIRECT"},
			"rf": {Kind: "group", ID: "g1"},
		},
		Targets: []resources.Target{{ID: uuid.NewString(), Format: "mihomo"}},
	}
	saved, err := workspace.SaveConfiguration(ctx, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}

	catalog, err := workspace.WorkspaceCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(catalog.SourceNodes[srcID], nodeID) {
		t.Fatalf("expected %s in catalog.SourceNodes[%s]: %+v", nodeID, srcID, catalog.SourceNodes)
	}

	impact, err := workspace.SourceImpact(ctx, srcID)
	if err != nil {
		t.Fatal(err)
	}
	if impact.EntryCount != 1 || impact.NodeCount != 1 || !slices.Equal(impact.ConfigurationIDs, []string{saved.ID}) {
		t.Fatalf("unexpected source impact: %+v", impact)
	}

	settings, err = workspace.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.DeleteConfiguration(ctx, saved.ID, settings.Revision); err != nil {
		t.Fatal(err)
	}
	impactAfter, err := workspace.SourceImpact(ctx, srcID)
	if err != nil {
		t.Fatal(err)
	}
	if len(impactAfter.ConfigurationIDs) != 0 {
		t.Fatalf("expected no referencing configs after delete, got %+v", impactAfter.ConfigurationIDs)
	}
}

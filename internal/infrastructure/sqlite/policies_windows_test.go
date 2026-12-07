package sqlite

import (
	"errors"
	"path/filepath"
	"testing"

	"relayloom/internal/domain/resources"
)

func TestRoutingRefreshCommitsSourceAndDependentsAtomically(t *testing.T) {
	ctx := t.Context()
	ws, err := OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	source, err := ws.SaveConfiguration(ctx, resources.Configuration{ID: "source-config", Name: "Source"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	target, err := ws.SaveConfiguration(ctx, resources.Configuration{ID: "target-config", Name: "Target"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	original, err := ws.SaveRoutingPolicy(ctx, resources.RoutingPolicy{
		ID: "target-policy", ConfigID: target.ID, ExplicitUpstream: true,
		Origin:            &resources.PolicyOrigin{SourceConfigID: source.ID, OriginID: "origin"},
		SubscriptionRules: []resources.RoutingRule{{ID: "final", Final: true, Outbound: resources.Ref{Kind: "builtin", ID: "DIRECT"}}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	nextSource := source
	nextSource.Snapshot = &resources.ConfigurationSnapshot{
		Routing: &resources.ImportedRoutingSnapshot{OriginID: "origin", Revision: "next"},
	}
	nextPolicy := original
	nextPolicy.SubscriptionRules = []resources.RoutingRule{{ID: "final", Final: true, Outbound: resources.Ref{Kind: "builtin", ID: "REJECT"}}}
	stale := original
	stale.Revision = "stale"
	commit := ConfigurationRefreshCommit{
		Configuration: nextSource, PrevConfiguration: &source,
		DependentRouting: []RoutingPolicyUpdate{{Policy: nextPolicy, Previous: original}, {Policy: nextPolicy, Previous: stale}},
	}
	if _, err := ws.CommitConfigurationRefresh(ctx, commit); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("expected a revision conflict, got %v", err)
	}
	storedSource, err := ws.ConfigurationByID(ctx, source.ID)
	if err != nil || storedSource.Revision != source.Revision || storedSource.Snapshot != nil {
		t.Fatalf("source changed after conflict: %+v (%v)", storedSource, err)
	}
	storedPolicy, err := ws.RoutingPolicy(ctx, original.ID)
	if err != nil || storedPolicy.Revision != original.Revision {
		t.Fatalf("dependent changed after conflict: %+v (%v)", storedPolicy, err)
	}
	commit.DependentRouting = commit.DependentRouting[:1]
	saved, err := ws.CommitConfigurationRefresh(ctx, commit)
	if err != nil {
		t.Fatal(err)
	}
	storedPolicy, err = ws.RoutingPolicy(ctx, original.ID)
	if err != nil || storedPolicy.Revision != saved.Revision || storedPolicy.SubscriptionRules[0].Outbound.ID != "REJECT" {
		t.Fatalf("dependent did not commit with source: %+v (%v)", storedPolicy, err)
	}
	settings, err := ws.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.DeleteConfiguration(ctx, source.ID, settings.Revision); err != nil {
		t.Fatal(err)
	}
	storedPolicy, err = ws.RoutingPolicy(ctx, original.ID)
	if err != nil || storedPolicy.Origin.SourceConfigID != source.ID || len(storedPolicy.SubscriptionRules) != 0 {
		t.Fatalf("source deletion did not preserve the missing selection: %+v (%v)", storedPolicy, err)
	}
}

func TestImportRuleSetsRollsBackBatchOnFailure(t *testing.T) {
	ctx := t.Context()
	ws, err := OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	first := resources.RuleSet{ID: "dup-id", Name: "First"}
	// A second set reusing the first ID makes the batch fail on its second
	// insert, after the first one already landed inside the transaction.
	second := resources.RuleSet{ID: "dup-id", Name: "Second"}
	if _, err := ws.ImportRuleSets(ctx, []resources.RuleSet{first, second}); err == nil {
		t.Fatal("expected duplicate-id batch import to fail")
	}

	sets, err := ws.RuleSets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sets) != 0 {
		t.Fatalf("expected the whole batch to roll back, found %d rule sets", len(sets))
	}
}

func TestImportRuleSetsCommitsWholeBatch(t *testing.T) {
	ctx := t.Context()
	ws, err := OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	saved, err := ws.ImportRuleSets(ctx, []resources.RuleSet{
		{ID: "set-a", Name: "A"},
		{ID: "set-b", Name: "B"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 2 || saved[0].Revision != saved[1].Revision {
		t.Fatalf("expected both sets to share one batch revision, got %+v", saved)
	}
	sets, err := ws.RuleSets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sets) != 2 {
		t.Fatalf("expected two committed rule sets, got %d", len(sets))
	}
}

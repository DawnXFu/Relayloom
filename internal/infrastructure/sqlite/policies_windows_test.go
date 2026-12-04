package sqlite

import (
	"path/filepath"
	"testing"

	"relayloom/internal/domain/resources"
)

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

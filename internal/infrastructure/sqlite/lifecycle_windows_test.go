package sqlite

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/google/uuid"
	"relayloom/internal/domain/resources"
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

func saveRuleSet(t *testing.T, ctx context.Context, workspace *Workspace, name string) resources.RuleSet {
	t.Helper()
	set := resources.RuleSet{ID: uuid.NewString(), Name: name, SourceKind: "manual", Atoms: []resources.RuleAtom{{Kind: "domain", Value: "example.test"}}}
	saved, err := workspace.SaveRuleSet(ctx, set, true)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func labelByName(labels []TombstoneLabel) map[string]TombstoneLabel {
	result := make(map[string]TombstoneLabel, len(labels))
	for _, label := range labels {
		result[label.ID] = label
	}
	return result
}

func TestTombstoneLabelsCaptureDeletedRuleNames(t *testing.T) {
	workspace, ctx := openTestWorkspace(t)
	set := saveRuleSet(t, ctx, workspace, "AI Rules")
	settings, err := workspace.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.DeleteRule(ctx, set.ID, settings.Revision); err != nil {
		t.Fatal(err)
	}
	labels, err := workspace.TombstoneLabels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if label := labelByName(labels)[set.ID]; label.Name != set.Name || label.Kind != "rule_set" {
		t.Fatalf("missing rule set label: %+v", label)
	}
}

func TestCreateRuleSetsRollsBackOnIdentityConflict(t *testing.T) {
	workspace, ctx := openTestWorkspace(t)
	existing := saveRuleSet(t, ctx, workspace, "Existing")
	before, err := workspace.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first := resources.RuleSet{ID: uuid.NewString(), Name: "First", SourceKind: "manual"}
	if err := workspace.CreateRuleSets(ctx, []resources.RuleSet{first, existing}); err == nil {
		t.Fatal("duplicate workspace identity accepted")
	}
	after, err := workspace.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	graph, err := workspace.RuleGraph(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != before.Revision || len(graph.Sets) != 1 || graph.Sets[existing.ID].Name != existing.Name {
		t.Fatal("failed import changed the workspace")
	}
}

func TestBatchDeleteRulesIsAtomicAndKeepsIncomingReferences(t *testing.T) {
	workspace, ctx := openTestWorkspace(t)
	selected := saveRuleSet(t, ctx, workspace, "A")
	untouched := saveRuleSet(t, ctx, workspace, "B")
	setA := saveRuleSet(t, ctx, workspace, "Set A")
	setB := saveRuleSet(t, ctx, workspace, "Set B")
	if _, err := workspace.db.ExecContext(ctx, `INSERT INTO object_identity(id,kind) VALUES ('policy-batch','routing_policy')`); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.db.ExecContext(ctx, `CREATE TABLE routing_policy (
		id TEXT PRIMARY KEY REFERENCES object_identity(id),payload BLOB NOT NULL
	) STRICT`); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.db.ExecContext(ctx, `CREATE TABLE routing_rule_reference (
		policy_id TEXT NOT NULL REFERENCES routing_policy(id) ON DELETE CASCADE,
		classification_id TEXT NOT NULL REFERENCES object_identity(id),
		rule_set_id TEXT NOT NULL REFERENCES object_identity(id),
		PRIMARY KEY(classification_id,rule_set_id)
	) STRICT`); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.db.ExecContext(ctx, `INSERT INTO object_identity(id,kind) VALUES ('classification-batch','classification')`); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.db.ExecContext(ctx, `INSERT INTO routing_policy VALUES ('policy-batch',x'00')`); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.db.ExecContext(ctx, `INSERT INTO routing_rule_reference VALUES ('policy-batch','classification-batch',?)`, setA.ID); err != nil {
		t.Fatal(err)
	}
	settings, err := workspace.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before := settings.Revision
	seq, err := workspace.BatchDeleteRules(ctx, []string{selected.ID, setA.ID}, settings.Revision)
	if err != nil {
		t.Fatal(err)
	}
	after, err := workspace.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != before+1 || seq != strconv.FormatInt(after.Revision, 10) {
		t.Fatalf("batch delete advanced %d revisions (seq %s)", after.Revision-before, seq)
	}
	graph, err := workspace.RuleGraph(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !graph.Identities[selected.ID].Missing || !graph.Identities[setA.ID].Missing {
		t.Fatal("selected rules were not tombstoned")
	}
	if graph.Identities[untouched.ID].Missing || graph.Identities[setB.ID].Missing {
		t.Fatal("unselected resources were deleted")
	}
	if _, exists := graph.Sets[setB.ID]; !exists {
		t.Fatal("unselected rule set payload was deleted")
	}
	var references int
	if err := workspace.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM routing_rule_reference WHERE rule_set_id=?`, setA.ID).Scan(&references); err != nil {
		t.Fatal(err)
	}
	if references != 1 {
		t.Fatal("incoming policy reference was removed with the deleted set")
	}
	labels, err := workspace.TombstoneLabels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := labelByName(labels)
	if byID[selected.ID].Name != "A" || byID[setA.ID].Name != "Set A" {
		t.Fatalf("batch delete did not record labels: %+v", byID)
	}
	if _, err := workspace.BatchDeleteRules(ctx, []string{untouched.ID}, before); err == nil {
		t.Fatal("stale revision was accepted")
	}
}

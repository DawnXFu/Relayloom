package desktop

import (
	"context"
	"slices"
	"strings"
	"testing"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

// categoryNotifications records the definition.changed notifications a call
// published, so a test can assert what the frontend would have learned.
type categoryNotifications struct {
	subjects []string
	seqs     []string
}

func recordCategoryNotifications(service *PolicyService) *categoryNotifications {
	recorder := &categoryNotifications{}
	service.emitDefinition = func(kind, id, seq string) {
		recorder.subjects = append(recorder.subjects, kind+"/"+id)
		recorder.seqs = append(recorder.seqs, seq)
	}
	return recorder
}

// seedRuleSet creates one rule set through the transport and returns it.
func seedRuleSet(t *testing.T, ctx context.Context, service *PolicyService, name, category string) resources.RuleSet {
	t.Helper()
	created := requireGenerationResult(t, service.CreateRuleSet(ctx, RuleSetDraft{Definition: resources.RuleSet{
		Name: name, Category: category, SourceKind: "manual",
	}}))
	return *created
}

// corruptRuleSet rewrites a stored rule set behind the use case so a later
// category write fails domain validation. It keeps the current revision, so the
// batch reaches validation instead of failing the revision check.
func corruptRuleSet(t *testing.T, ctx context.Context, workspace *sqlite.Workspace, id string) {
	t.Helper()
	stored, err := workspace.RuleSetByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	broken := stored
	broken.Name = strings.Repeat("x", 200)
	if _, err := workspace.SaveRuleSet(ctx, broken, &stored); err != nil {
		t.Fatalf("could not stage the failing rule set: %v", err)
	}
}

// TestSetRuleSetCategoryNotifiesEveryCommittedSetOnSuccess pins the normal batch
// path: each set the call changed is announced with its new revision.
func TestSetRuleSetCategoryNotifiesEveryCommittedSetOnSuccess(t *testing.T) {
	ctx := t.Context()
	policies, _, _, _ := policyFixture(t)
	first := seedRuleSet(t, ctx, policies, "One", "old")
	second := seedRuleSet(t, ctx, policies, "Two", "old")
	notifications := recordCategoryNotifications(policies)

	changed := requireGenerationResult(t, policies.SetRuleSetCategory(ctx, RuleSetCategoryRequest{
		RuleSetIDs: []string{first.ID, second.ID}, Category: "Cat",
	}))
	if *changed != 2 {
		t.Fatalf("category change reported %d sets, want 2", *changed)
	}
	if len(notifications.subjects) != 2 {
		t.Fatalf("expected one notification per changed set, got %+v", notifications.subjects)
	}
	for _, want := range []string{"rule_set/" + first.ID, "rule_set/" + second.ID} {
		if !slices.Contains(notifications.subjects, want) {
			t.Fatalf("missing notification for %s in %+v", want, notifications.subjects)
		}
	}
	for i, seq := range notifications.seqs {
		if seq == "" {
			t.Fatalf("notification %d carried no revision: %+v", i, notifications.seqs)
		}
	}
}

// TestSetRuleSetCategoryNotifiesTheSetsCommittedBeforeAFailure covers the
// regression from the use-case migration: the batch commits set by set, so a
// failure on a later member must still announce the members already stored even
// though the call itself fails.
func TestSetRuleSetCategoryNotifiesTheSetsCommittedBeforeAFailure(t *testing.T) {
	ctx := t.Context()
	policies, _, workspace, _ := policyFixture(t)
	first := seedRuleSet(t, ctx, policies, "One", "old")
	second := seedRuleSet(t, ctx, policies, "Two", "old")
	corruptRuleSet(t, ctx, workspace, second.ID)
	notifications := recordCategoryNotifications(policies)

	result := policies.SetRuleSetCategory(ctx, RuleSetCategoryRequest{
		RuleSetIDs: []string{first.ID, second.ID}, Category: "Cat",
	})
	if result.OK || result.Error == nil {
		t.Fatalf("mid-batch validation failure was reported as success: %+v", result)
	}
	if len(result.Error.FieldIssues) == 0 || result.Error.FieldIssues[0].Code != "INVALID_INPUT" {
		t.Fatalf("failure lost its validation detail: %+v", result.Error)
	}
	if len(notifications.subjects) != 1 || notifications.subjects[0] != "rule_set/"+first.ID {
		t.Fatalf("committed set was not announced alone: %+v", notifications.subjects)
	}
	stored, err := workspace.RuleSetByID(ctx, first.ID)
	if err != nil || stored.Category != "Cat" {
		t.Fatalf("announced set was not the stored one: %+v (%v)", stored, err)
	}
	if notifications.seqs[0] != stored.Revision {
		t.Fatalf("notification revision %q does not match the stored revision %q", notifications.seqs[0], stored.Revision)
	}
	refused, err := workspace.RuleSetByID(ctx, second.ID)
	if err != nil || refused.Category != "old" {
		t.Fatalf("refused set changed anyway: %+v (%v)", refused, err)
	}
}

// TestSetRuleSetCategoryNotifiesNothingWhenTheFirstSetFails keeps the failure
// path silent when no set was stored, so a failed batch never wakes the list.
func TestSetRuleSetCategoryNotifiesNothingWhenTheFirstSetFails(t *testing.T) {
	ctx := t.Context()
	policies, _, workspace, _ := policyFixture(t)
	first := seedRuleSet(t, ctx, policies, "One", "old")
	second := seedRuleSet(t, ctx, policies, "Two", "old")
	corruptRuleSet(t, ctx, workspace, first.ID)
	notifications := recordCategoryNotifications(policies)

	result := policies.SetRuleSetCategory(ctx, RuleSetCategoryRequest{
		RuleSetIDs: []string{first.ID, second.ID}, Category: "Cat",
	})
	if result.OK || result.Error == nil {
		t.Fatalf("first-set validation failure was reported as success: %+v", result)
	}
	if len(notifications.subjects) != 0 {
		t.Fatalf("a batch that stored nothing published notifications: %+v", notifications.subjects)
	}
	for _, id := range []string{first.ID, second.ID} {
		stored, err := workspace.RuleSetByID(ctx, id)
		if err != nil {
			t.Fatalf("rule set %s disappeared: %v", id, err)
		}
		if stored.Category != "old" {
			t.Fatalf("rule set %s changed after a refused first write: %+v", id, stored)
		}
	}
}

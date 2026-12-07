package desktop

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func policyFixture(t *testing.T) (*PolicyService, *ConfigService, *sqlite.Workspace, resources.Configuration) {
	t.Helper()
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { workspace.Close() })
	host := NewWorkspaceService(workspace)
	configs := NewConfigService(host)
	policies := NewPolicyService(host)
	config := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:    "Policy owner",
		Targets: []resources.Target{{Format: "mihomo"}},
	}}))
	return policies, configs, workspace, *config
}

func TestPolicyDeleteConfirmationExpiresAfterWorkspaceMove(t *testing.T) {
	ctx := t.Context()
	policies, _, _, _ := policyFixture(t)
	policy := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Routing", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "final", Name: "Final", Final: true, Outbound: resources.Ref{Kind: "builtin", ID: "DIRECT"}}},
	}}))
	impact := requireGenerationResult(t, policies.GetRoutingPolicyDeleteImpact(ctx, PolicyDeleteImpactRequest{
		ID: policy.ID, ExpectedRevision: policy.Revision,
	}))
	if impact.Token == "" || impact.ExpiresAt == "" {
		t.Fatalf("delete impact did not mint a confirmation token: %+v", impact)
	}
	policies.pending[impact.Token].expires = time.Now().Add(-time.Minute)
	expired := policies.DeleteRoutingPolicy(ctx, PolicyDeleteRequest{
		ID: policy.ID, ExpectedRevision: policy.Revision, Token: impact.Token, Confirmed: true,
	})
	if expired.OK || expired.Error.Code != "CONFIRMATION_EXPIRED" || expired.Error.MessageKey != "err.policy.confirmationExpired" {
		t.Fatalf("expired confirmation was accepted: %+v", expired)
	}

	moved := requireGenerationResult(t, policies.GetRoutingPolicyDeleteImpact(ctx, PolicyDeleteImpactRequest{
		ID: policy.ID, ExpectedRevision: policy.Revision,
	}))
	requireGenerationResult(t, policies.CreateRuleSet(ctx, RuleSetDraft{Definition: resources.RuleSet{
		Name: "Unrelated write", SourceKind: "manual",
	}}))
	stale := policies.DeleteRoutingPolicy(ctx, PolicyDeleteRequest{
		ID: policy.ID, ExpectedRevision: policy.Revision, Token: moved.Token, Confirmed: true,
	})
	if stale.OK || stale.Error.Code != "CONFIRMATION_EXPIRED" {
		t.Fatalf("confirmation survived a workspace move: %+v", stale)
	}
}

func TestPolicyDeleteClearsOwnerReferenceAndKeepsConfigurationTargets(t *testing.T) {
	ctx := t.Context()
	policies, _, workspace, config := policyFixture(t)
	policy := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		ConfigID: config.ID, Name: "Owned routing", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "final", Name: "Final", Final: true, Outbound: resources.Ref{Kind: "builtin", ID: "DIRECT"}}},
	}}))
	stored, err := workspace.ConfigurationByID(ctx, config.ID)
	if err != nil || stored.RoutingPolicyRef != policy.ID {
		t.Fatalf("create did not attach the policy to its configuration: %+v (%v)", stored, err)
	}
	impact := requireGenerationResult(t, policies.GetRoutingPolicyDeleteImpact(ctx, PolicyDeleteImpactRequest{
		ID: policy.ID, ExpectedRevision: policy.Revision,
	}))
	if !slices.Equal(impact.ReferencingIDs, []string{config.ID}) {
		t.Fatalf("delete impact omitted the owning configuration: %+v", impact)
	}
	sequence := requireGenerationResult(t, policies.DeleteRoutingPolicy(ctx, PolicyDeleteRequest{
		ID: policy.ID, ExpectedRevision: policy.Revision, Token: impact.Token, Confirmed: true,
	}))
	if *sequence == "" {
		t.Fatal("delete returned no change sequence")
	}
	stored, err = workspace.ConfigurationByID(ctx, config.ID)
	if err != nil {
		t.Fatalf("configuration disappeared with its policy: %v", err)
	}
	if stored.RoutingPolicyRef != "" {
		t.Fatalf("owner reference was not cleared: %+v", stored.RoutingPolicyRef)
	}
	if len(stored.Targets) != len(config.Targets) || stored.Targets[0].ID != config.Targets[0].ID {
		t.Fatalf("policy delete changed the configuration targets: %+v", stored.Targets)
	}
	if _, err := workspace.RoutingPolicy(ctx, policy.ID); err == nil {
		t.Fatal("deleted policy is still readable")
	}
}

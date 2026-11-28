package desktop

import (
	"path/filepath"
	"slices"
	"testing"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func TestConfigurationCopyAndTargetLifecycle(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	configs, groups, policies := NewConfigService(host), NewResourcesService(host), NewPoliciesService(host)
	policy := policies.CreateRouting(ctx, RoutingDraft{Name: "Base", Classifications: []resources.Classification{{Name: "Final", Final: true}}})
	if !policy.OK {
		t.Fatal(policy.Error)
	}
	created := configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{Name: "Main", RoutingPolicyID: policy.Data.ID, Targets: []resources.Target{{Format: "uri_base64"}}}})
	if !created.OK {
		t.Fatal(created.Error)
	}
	config := *created.Data
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	child := groups.CreateGroup(ctx, GroupDraft{Name: "Child", Owner: config.ID, Mode: "select", Members: []resources.Ref{direct}})
	if !child.OK {
		t.Fatal(child.Error)
	}
	childRef := resources.Ref{Kind: "group", ID: child.Data.ID}
	parent := groups.CreateGroup(ctx, GroupDraft{Name: "Parent", Owner: config.ID, Mode: "fixed", Members: []resources.Ref{childRef}, Selected: &childRef})
	if !parent.OK {
		t.Fatal(parent.Error)
	}
	config.RoutingBindings = []resources.Binding{{RequirementID: policy.Data.Classifications[0].ID, Outbound: resources.Ref{Kind: "group", ID: parent.Data.ID}}}
	updated := configs.Update(ctx, ConfigDraft{Definition: config, ExpectedRevision: config.Revision})
	if !updated.OK {
		t.Fatal(updated.Error)
	}
	copy := configs.Copy(ctx, GroupEdit{ID: config.ID, Name: "Copy", ExpectedRevision: updated.Data.Revision})
	if !copy.OK {
		t.Fatal(copy.Error)
	}
	if copy.Data.ID == config.ID || copy.Data.RoutingPolicyID != config.RoutingPolicyID || copy.Data.Targets[0].ID == config.Targets[0].ID {
		t.Fatal("copy did not isolate configuration and target identities")
	}
	graph, err := workspace.GroupGraph(ctx)
	if err != nil {
		t.Fatal(err)
	}
	copiedParent := graph.Groups[copy.Data.RoutingBindings[0].Outbound.ID]
	if copiedParent.Owner != copy.Data.ID || copiedParent.ID == parent.Data.ID || copiedParent.Selected == nil || *copiedParent.Selected != copiedParent.Members[0] || copiedParent.Selected.ID == child.Data.ID || graph.Groups[copiedParent.Selected.ID].Owner != copy.Data.ID {
		t.Fatal("copy did not remap owned groups and selected member")
	}
	impact := policies.PreviewDeleteRouting(ctx, RuleImpactRequest{ID: policy.Data.ID, ExpectedRevision: policy.Data.Revision})
	if !impact.OK || !slices.Contains(impact.Data.Dependents, config.ID) || !slices.Contains(impact.Data.Dependents, copy.Data.ID) {
		t.Fatal("shared policy impact omits configurations")
	}
	config = *updated.Data
	targetID := config.Targets[0].ID
	config.Targets = nil
	draft := ConfigDraft{Definition: config, ExpectedRevision: config.Revision}
	if denied := configs.Update(ctx, draft); denied.OK || denied.Error.Code != "CONFIRMATION_REQUIRED" {
		t.Fatal("target removed without confirmation")
	}
	preview := configs.PreviewImpact(ctx, draft)
	if !preview.OK || !slices.Equal(preview.Data.RemovedTargets, []string{targetID}) {
		t.Fatal("missing target removal impact")
	}
	removed := configs.ConfirmImpact(ctx, GroupConfirmation{Token: preview.Data.Token})
	if !removed.OK || len(removed.Data.Targets) != 0 {
		t.Fatal("confirmed removal failed")
	}
	config = *removed.Data
	config.Targets = []resources.Target{{Format: "uri_base64"}}
	added := configs.Update(ctx, ConfigDraft{Definition: config, ExpectedRevision: config.Revision})
	if !added.OK || added.Data.Targets[0].ID == targetID {
		t.Fatal("readded target reused identity")
	}
}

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

func TestBindingPreviewUsesUnsavedScopeAndPrivateGroups(t *testing.T) {
	ctx := t.Context()
	w, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	host := NewWorkspaceService(w)
	configs, sources, groups := NewConfigService(host), NewSourceService(host), NewResourcesService(host)
	manual := requireGenerationResult(t, sources.CreateManualDefinition(ctx, ManualDefinitionDraft{
		Name: "New node", URI: "ss://aes-128-gcm:fixture@127.0.0.1:8000",
	}))
	route := requireGenerationResult(t, NewPoliciesService(host).CreateRouting(ctx, RoutingDraft{
		Name: "Route", Classifications: []resources.Classification{{Name: "Final", Final: true}},
	}))
	cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{Name: "Unsaved scope", RoutingPolicyID: route.ID}}))
	node := resources.Ref{Kind: "node", ID: manual.NodeID}
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	private := requireGenerationResult(t, groups.CreateGroup(ctx, GroupDraft{Name: "Private", Owner: cfg.ID, Mode: "select", Members: []resources.Ref{direct}}))
	empty := requireGenerationResult(t, groups.CreateGroup(ctx, GroupDraft{Name: "Empty", Mode: "select"}))
	outer := requireGenerationResult(t, groups.CreateGroup(ctx, GroupDraft{Name: "Nested empty", Mode: "select", Members: []resources.Ref{{Kind: "group", ID: empty.ID}}}))
	before := requireGenerationResult(t, configs.ListBindingCandidates(ctx, GroupRequest{ID: cfg.ID}))
	if slices.Contains(*before, node) {
		t.Fatal("saved candidates already included an out-of-scope node")
	}
	cfg.Scope = []resources.Ref{{Kind: "source", ID: manual.SourceID}, {Kind: "group", ID: outer.ID}}
	want := append(slices.Clone(*before), node)
	preview := requireGenerationResult(t, configs.PreviewBindingCandidates(ctx, ScopePreviewRequest{ConfigID: cfg.ID, Scope: cfg.Scope}))
	if len(*preview) != len(want) || !slices.Contains(*preview, resources.Ref{Kind: "group", ID: private.ID}) {
		t.Fatalf("unexpected draft candidates: %v", *preview)
	}
	for _, candidate := range want {
		if !slices.Contains(*preview, candidate) {
			t.Fatalf("draft candidates omitted %v", candidate)
		}
	}
	saved := requireGenerationResult(t, configs.getConfiguration(ctx, GroupRequest{ID: cfg.ID}))
	if len(saved.Scope) != 0 || saved.Revision != cfg.Revision {
		t.Fatal("preview changed saved scope")
	}
	cfg.RoutingBindings = []resources.Binding{{RequirementID: route.Classifications[0].ID, Outbound: node}}
	updated := requireGenerationResult(t, configs.Update(ctx, ConfigDraft{Definition: *cfg, ExpectedRevision: cfg.Revision}))
	if !slices.Equal(updated.Scope, cfg.Scope) || !slices.Equal(updated.RoutingBindings, cfg.RoutingBindings) {
		t.Fatal("single save lost the draft scope or binding")
	}
}

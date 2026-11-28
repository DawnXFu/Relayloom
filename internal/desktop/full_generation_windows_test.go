package desktop

import (
	"bytes"
	"path/filepath"
	"testing"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func TestFullTargetsCompileFixtureAndRequireExplicitBinding(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	sources, configs, policies := NewSourceService(host), NewConfigService(host), NewPoliciesService(host)
	draft := sources.PreviewImport(ctx, ImportDraft{Name: "Local fixture", Kind: "text", Text: "ss://aes-128-gcm:fixture-credential@127.0.0.1:12345#loopback"})
	if !draft.OK {
		t.Fatal(draft.Error)
	}
	imported := sources.CommitImport(ctx, ImportConfirmation{Token: draft.Data.Token})
	if !imported.OK {
		t.Fatal(imported.Error)
	}
	policy := policies.CreateRouting(ctx, RoutingDraft{Name: "Final", Classifications: []resources.Classification{{Name: "Final", Final: true}}})
	if !policy.OK {
		t.Fatal(policy.Error)
	}
	config := configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{Name: "Complete fixture", RoutingPolicyID: policy.Data.ID, Scope: []resources.Ref{{Kind: "source", ID: imported.Data.SourceID}}, Targets: []resources.Target{{Format: "mihomo"}, {Format: "singbox"}}}})
	if !config.OK {
		t.Fatal(config.Error)
	}
	for _, target := range config.Data.Targets {
		_, data, issues, err := configs.compileTarget(ctx, *config.Data, target, nil)
		if err != nil || len(data) != 0 || len(issues) != 1 || issues[0].Code != "BINDING_MISSING" {
			t.Fatalf("%s accepted unbound final: %v %v", target.Format, issues, err)
		}
	}
	config.Data.RoutingBindings = []resources.Binding{{RequirementID: policy.Data.Classifications[0].ID, Outbound: resources.Ref{Kind: "builtin", ID: "REJECT"}}}
	for _, target := range config.Data.Targets {
		_, data, issues, err := configs.compileTarget(ctx, *config.Data, target, nil)
		if err != nil || len(issues) != 0 || !bytes.Contains(data, []byte("127.0.0.1")) {
			t.Fatalf("%s compile: %v %v", target.Format, issues, err)
		}
		final := `"action": "reject"`
		if target.Format == "mihomo" {
			final = "MATCH,REJECT"
		}
		if !bytes.Contains(data, []byte(final)) {
			t.Fatalf("%s omitted explicit reject", target.Format)
		}
	}
}

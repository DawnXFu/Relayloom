package desktop

import (
	"path/filepath"
	"testing"

	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/adapters/targeturi"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func TestURITargetResolvesEffectiveNodesAndHonorsManualChoice(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	sources, configs := NewSourceService(host), NewConfigService(host)
	input := "ss://aes-128-gcm:fixture@first.example:443#shared\nss://aes-128-gcm:fixture@second.example:443#shared"
	draft := sources.PreviewImport(ctx, ImportDraft{Name: "Fixture", Kind: "text", Text: input})
	if !draft.OK {
		t.Fatal(draft.Error)
	}
	imported := sources.CommitImport(ctx, ImportConfirmation{Token: draft.Data.Token})
	if !imported.OK {
		t.Fatal(imported.Error)
	}
	nodes := sources.ListRawRecords(ctx, RawRecordRequest{EntryID: imported.Data.EntryID})
	if !nodes.OK || len(nodes.Data.Items) != 2 {
		t.Fatal("missing raw records")
	}
	node := nodes.Data.Items[0]
	if node.NodeID != nodes.Data.Items[1].NodeID {
		t.Fatal("expected one logical node")
	}
	config := configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{Name: "Fixture", Scope: []resources.Ref{{Kind: "source", ID: imported.Data.SourceID}, {Kind: "node", ID: node.NodeID}}, Targets: []resources.Target{{Format: "uri_base64"}}}})
	if !config.OK {
		t.Fatal(config.Error)
	}
	target := config.Data.Targets[0]
	view := configs.preflightTarget(ctx, GroupRequest{ID: target.ID})
	if !view.OK || len(view.Data.Diagnostics) != 0 || len(view.Data.Selections) != 1 {
		t.Fatalf("unexpected preflight: %+v", view)
	}
	previous := map[string]string{node.NodeID: node.DefinitionID}
	snapshot, issues, err := configs.resolveURI(ctx, *config.Data, target, previous)
	if err != nil || len(issues) != 0 || len(snapshot.Nodes) != 1 || snapshot.Nodes[0].Reason != "previous" {
		t.Fatal("previous compatible selection was lost")
	}
	artifact, _, err := targeturi.Compile(generation.FullSnapshot{Snapshot: snapshot})
	if err != nil {
		t.Fatal(err)
	}
	parsed := sourceinput.Parse(artifact)
	if parsed.Format != "base64" || len(parsed.Records) != 1 || parsed.Records[0].Connection == nil || parsed.Records[0].Connection.Server != "first.example" {
		t.Fatal("compiled target failed round trip")
	}
	config.Data.ConnectionPreferences = []resources.ConnectionPreference{{TargetID: target.ID, NodeID: node.NodeID, DefinitionID: "missing"}}
	snapshot, issues, err = configs.resolveURI(ctx, *config.Data, target, previous)
	if err != nil || len(snapshot.Nodes) != 0 || len(issues) != 1 || issues[0].Code != "MANUAL_DEFINITION_INCOMPATIBLE" {
		t.Fatal("manual choice did not block fallback")
	}
}

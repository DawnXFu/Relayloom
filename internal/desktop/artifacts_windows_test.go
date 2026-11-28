package desktop

import (
	"bytes"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func TestGenerationRetainsLastValidAndRevokesRemovedTarget(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "workspace")
	workspace, err := sqlite.OpenWorkspace(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { workspace.Close() }()
	host := NewWorkspaceService(workspace)
	configs, sources := NewConfigService(host), NewSourceService(host)
	draft := sources.PreviewImport(ctx, ImportDraft{Name: "Fixture", Kind: "text", Text: "ss://aes-128-gcm:fixture-credential@127.0.0.1:12345#fixture"})
	if !draft.OK {
		t.Fatal(draft.Error)
	}
	imported := sources.CommitImport(ctx, ImportConfirmation{Token: draft.Data.Token})
	if !imported.OK {
		t.Fatal(imported.Error)
	}
	created := configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{Name: "Fixture", Scope: []resources.Ref{{Kind: "source", ID: imported.Data.SourceID}}, Targets: []resources.Target{{Format: "uri_base64"}}}})
	if !created.OK {
		t.Fatal(created.Error)
	}
	configs.generatePending(ctx)
	config := *created.Data
	id := config.Targets[0].ID
	target := GroupRequest{ID: id}
	first := configs.GetArtifactStatus(ctx, target)
	if !first.OK || first.Data.State != "current" || first.Data.Digest == "" || first.Data.LastSuccess == "" {
		t.Fatal("missing initial artifact")
	}
	if !configs.SetSubscriptionEnabled(ctx, SubscriptionChange{ID: id, Enabled: true}).OK {
		t.Fatal("enable subscription failed")
	}
	entry, err := workspace.Subscription(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(entry.Token)
	clear(entry.Token)
	config.Scope = nil
	updated := configs.Update(ctx, ConfigDraft{Definition: config, ExpectedRevision: config.Revision})
	if !updated.OK {
		t.Fatal(updated.Error)
	}
	configs.generatePending(ctx)
	if err := workspace.Close(); err != nil {
		t.Fatal(err)
	}
	workspace, err = sqlite.OpenWorkspace(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	configs = NewConfigService(NewWorkspaceService(workspace))
	stale := configs.GetArtifactStatus(ctx, target)
	if !stale.OK || stale.Data.State != "stale" || stale.Data.Digest != first.Data.Digest || stale.Data.LastSuccess != first.Data.LastSuccess {
		t.Fatal("restart lost last valid artifact")
	}
	state, err := workspace.GenerationState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(state.Artifact)
	path = filepath.Join(t.TempDir(), "export.txt")
	if err := writeArtifact(path, state.Artifact); err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(file)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	server := configs.subscriptionHTTP(address)
	defer server.Close()
	go func() { _ = server.Serve(listener) }()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/s/"+token, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	served, err := io.ReadAll(response.Body)
	defer clear(served)
	if err != nil || response.StatusCode != http.StatusOK || !bytes.Equal(served, file) {
		t.Fatal("persisted subscription and file export differ after restart")
	}
	config = *updated.Data
	config.Targets = nil
	impact := configs.PreviewImpact(ctx, ConfigDraft{Definition: config, ExpectedRevision: config.Revision})
	if !impact.OK || !configs.ConfirmImpact(ctx, GroupConfirmation{Token: impact.Data.Token}).OK {
		t.Fatal("removal failed")
	}
	removed, err := workspace.GenerationState(ctx, id)
	if err != nil || removed.Digest != "" || len(removed.Artifact) != 0 {
		t.Fatal("removed target retains artifact")
	}
}

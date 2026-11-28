package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"relayloom/internal/infrastructure/sqlite"
)

func TestFirstImportPersistsSealedOriginalAndExposesRedactedRecords(t *testing.T) {
	ctx := t.Context()
	directory := filepath.Join(t.TempDir(), "workspace")
	workspace, err := sqlite.OpenWorkspace(ctx, directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if workspace != nil {
			workspace.Close()
		}
	}()
	sources := NewSourceService(NewWorkspaceService(workspace))
	const input = "ss://aes-128-gcm:synthetic-sensitive-marker@proxy.example:443#fixture-name\nunknown://invalid"
	preview := sources.PreviewImport(ctx, ImportDraft{Name: "试验来源", Kind: "text", Text: input})
	if !preview.OK || preview.Data.CompleteCount != 1 || preview.Data.IssueCount != 1 || preview.Data.Token == "" {
		t.Fatalf("unexpected import summary: %+v", preview)
	}
	if page := sources.List(ctx, PageRequest{}); !page.OK || len(page.Data.Items) != 0 {
		t.Fatal("preview wrote business state")
	}
	reference := ImportConfirmation{Token: preview.Data.Token}
	committed := sources.CommitImport(ctx, reference)
	if !committed.OK || committed.Data.ChangeSeq != "1" {
		t.Fatalf("commit failed: %+v", committed.Error)
	}
	if repeated := sources.CommitImport(ctx, reference); !repeated.OK || *repeated.Data != *committed.Data {
		t.Fatal("same confirmation did not return the original receipt")
	}
	var saved storedSourceInput
	raw, err := workspace.ReadSourceInput(ctx, committed.Data.EntryID)
	if err != nil || json.Unmarshal(raw, &saved) != nil || string(saved.Input.Raw) != input {
		t.Fatal("workspace did not preserve original input")
	}
	clear(raw)
	if err := workspace.Close(); err != nil {
		t.Fatal(err)
	}
	workspace = nil
	physical, err := os.ReadFile(filepath.Join(directory, "workspace.sqlite"))
	if err != nil || bytes.Contains(physical, []byte("synthetic-sensitive-marker")) {
		t.Fatalf("unexpected cleartext fixture in workspace: %v", err)
	}
	workspace, err = sqlite.OpenWorkspace(ctx, directory)
	if err != nil {
		t.Fatal(err)
	}
	sources = NewSourceService(NewWorkspaceService(workspace))
	page := sources.List(ctx, PageRequest{})
	if !page.OK || len(page.Data.Items) != 1 || page.Data.Items[0].Name != "试验来源" {
		t.Fatal("reopened source did not match")
	}
	data := sources.ListRawRecords(ctx, RawRecordRequest{EntryID: committed.Data.EntryID, Limit: 1})
	if !data.OK || len(data.Data.Items) != 1 || data.Data.Items[0].Protocol != "ss" || data.Data.Next != 1 {
		t.Fatal("record page did not match")
	}
	response, err := json.Marshal(data)
	if err != nil || strings.Contains(string(response), "synthetic-sensitive-marker") ||
		strings.Contains(string(response), "proxy.example") || strings.Contains(string(response), "fixture-name") {
		t.Fatal("record response contained a raw or sensitive field")
	}
}

func TestMultiEntryRefreshRetainsOtherEntryAndStableNode(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	shared := "ss://aes-128-gcm:fixture@proxy.example:443#shared"
	extra := "ss://aes-128-gcm:fixture@other.example:443#extra"
	var mu sync.Mutex
	bodies := map[string]string{"/one": shared + "\n" + extra, "/two": shared}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("ETag", `"`+r.URL.Path+`"`)
		fmt.Fprint(w, bodies[r.URL.Path])
	}))
	defer server.Close()
	service := NewSourceService(NewWorkspaceService(workspace))
	importEntry := func(path, sourceID string) ImportedSourceChange {
		t.Helper()
		preview := service.PreviewImport(ctx, ImportDraft{
			Name: "fixture", Kind: "url", URL: server.URL + path, SourceID: sourceID,
		})
		if !preview.OK || preview.Data.Token == "" {
			t.Fatalf("preview failed: %+v", preview)
		}
		imported := service.CommitImport(ctx, ImportConfirmation{Token: preview.Data.Token})
		if !imported.OK {
			t.Fatalf("import failed: %+v", imported.Error)
		}
		return *imported.Data
	}
	one := importEntry("/one", "")
	two := importEntry("/two", one.SourceID)
	rowOne := service.ListRawRecords(ctx, RawRecordRequest{EntryID: one.EntryID})
	rowTwo := service.ListRawRecords(ctx, RawRecordRequest{EntryID: two.EntryID})
	if !rowOne.OK || !rowTwo.OK || rowOne.Data.Items[0].NodeID == "" ||
		rowOne.Data.Items[0].NodeID != rowTwo.Data.Items[0].NodeID {
		t.Fatal("shared entry observations did not retain the same source-local node")
	}
	mu.Lock()
	bodies["/one"], bodies["/two"] = shared, "<html>invalid</html>"
	mu.Unlock()
	result := service.RefreshSource(ctx, SourceRequest{SourceID: one.SourceID})
	if !result.OK || len(result.Data.Entries) != 2 {
		t.Fatalf("refresh failed: %+v", result)
	}
	refresh := make(map[string]RefreshState)
	for _, entry := range result.Data.Entries {
		refresh[entry.EntryID] = entry.Result
	}
	if refresh[one.EntryID].State != "updated" || refresh[one.EntryID].Removed != 1 ||
		refresh[two.EntryID].State != "failed" || refresh[two.EntryID].LastSuccess == "" {
		t.Fatalf("unexpected refresh outcomes: %+v", refresh)
	}
	remove := service.PreviewRemoveEntry(ctx, EntryRequest{EntryID: one.EntryID})
	if !remove.OK || remove.Data.MissingNodes != 0 {
		t.Fatal("second entry did not protect the shared node")
	}
	if removed := service.RemoveEntry(ctx, EntryRemovalConfirmation{Token: remove.Data.Token}); !removed.OK {
		t.Fatal("could not remove entry after confirmation")
	}
	remaining := service.ListRawRecords(ctx, RawRecordRequest{EntryID: two.EntryID})
	if !remaining.OK || remaining.Data.Items[0].NodeID != rowOne.Data.Items[0].NodeID {
		t.Fatal("removing an entry changed the surviving node identity")
	}
}

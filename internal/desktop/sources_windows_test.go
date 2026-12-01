package desktop

import (
	"bytes"
	"encoding/base64"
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

func TestIndependentSourcesStayIsolatedAndPreserveSnapshots(t *testing.T) {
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
	importEntry := func(name, path string) ImportedSourceChange {
		t.Helper()
		preview := service.PreviewImport(ctx, ImportDraft{Name: name, Kind: "url", URL: server.URL + path})
		if !preview.OK || preview.Data.Token == "" {
			t.Fatalf("preview failed: %+v", preview.Error)
		}
		imported := service.CommitImport(ctx, ImportConfirmation{Token: preview.Data.Token})
		if !imported.OK {
			t.Fatalf("import failed: %+v", imported.Error)
		}
		return *imported.Data
	}
	one := importEntry("One", "/one")
	two := importEntry("Two", "/two")
	if appended := service.PreviewImport(ctx, ImportDraft{Name: "Append", Kind: "url", URL: server.URL + "/two", SourceID: one.SourceID}); appended.OK || appended.Error.Code != "INVALID_INPUT" {
		t.Fatal("a second entry was accepted for an existing source")
	}
	page := service.List(ctx, PageRequest{})
	if !page.OK || len(page.Data.Items) != 2 {
		t.Fatalf("expected two independent sources: %+v", page)
	}
	for _, source := range []ImportedSourceChange{one, two} {
		if rows := service.ListEntries(ctx, SourceRequest{SourceID: source.SourceID}); !rows.OK || len(*rows.Data) != 1 {
			t.Fatal("a source did not keep exactly one entry")
		}
	}
	rowOne := service.ListRawRecords(ctx, RawRecordRequest{EntryID: one.EntryID})
	rowTwo := service.ListRawRecords(ctx, RawRecordRequest{EntryID: two.EntryID})
	if !rowOne.OK || !rowTwo.OK || rowOne.Data.Items[0].NodeID == "" || rowOne.Data.Items[0].NodeID == rowTwo.Data.Items[0].NodeID {
		t.Fatal("cross-source nodes must not be merged")
	}
	mu.Lock()
	bodies["/one"], bodies["/two"] = shared, "<html>invalid</html>"
	mu.Unlock()
	oneRefresh := service.RefreshSource(ctx, SourceRequest{SourceID: one.SourceID})
	twoRefresh := service.RefreshSource(ctx, SourceRequest{SourceID: two.SourceID})
	if !oneRefresh.OK || !twoRefresh.OK || len(oneRefresh.Data.Entries) != 1 || len(twoRefresh.Data.Entries) != 1 {
		t.Fatal("refresh did not stay source-local")
	}
	if result := oneRefresh.Data.Entries[0].Result; result.State != "updated" || result.Removed != 1 {
		t.Fatalf("unexpected first-source refresh: %+v", result)
	}
	if result := twoRefresh.Data.Entries[0].Result; result.State != "failed" || result.LastSuccess == "" {
		t.Fatalf("failed source did not keep its last success: %+v", result)
	}
	if remaining := service.ListRawRecords(ctx, RawRecordRequest{EntryID: two.EntryID}); !remaining.OK || len(remaining.Data.Items) != 1 {
		t.Fatal("failed refresh discarded the last valid snapshot")
	}
	if one := service.ListRawRecords(ctx, RawRecordRequest{EntryID: one.EntryID}); !one.OK || len(one.Data.Items) != 1 {
		t.Fatal("independent source lost its updated snapshot")
	}
}

func TestSourceSummaryExposesCardFields(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	service := NewSourceService(NewWorkspaceService(workspace))
	preview := service.PreviewImport(ctx, ImportDraft{Name: "Card source", Kind: "text",
		Text: "ss://aes-128-gcm:fixture@proxy.example:443#one\nss://aes-128-gcm:fixture@proxy.example:8443#two\nunknown://invalid"})
	committed := service.CommitImport(ctx, ImportConfirmation{Token: preview.Data.Token})
	if !committed.OK {
		t.Fatalf("import failed: %+v", committed.Error)
	}
	page := service.List(ctx, PageRequest{})
	if !page.OK || len(page.Data.Items) != 1 {
		t.Fatalf("unexpected list: %+v", page)
	}
	item := page.Data.Items[0]
	if item.NodeCount != 2 || item.IssueCount != 1 || item.Manual || item.Refresh != "static" ||
		item.EntryRevision != item.Revision || item.EntryID != committed.Data.EntryID {
		t.Fatalf("card summary is incomplete: %+v", item)
	}
}

func TestStaticSourceNodeEditingKeepsManualFlagClear(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	service := NewSourceService(NewWorkspaceService(workspace))
	a := "ss://aes-128-gcm:fixture@127.0.0.1:8401#A"
	b := "ss://aes-128-gcm:fixture@127.0.0.1:8402#B"
	c := "ss://aes-128-gcm:fixture@127.0.0.1:8403#C"

	preview := service.PreviewImport(ctx, ImportDraft{Name: "静态来源", Kind: "text", Text: a + "\n" + b})
	imported := service.CommitImport(ctx, ImportConfirmation{Token: preview.Data.Token})
	if !preview.OK || !imported.OK {
		t.Fatalf("import failed: %+v %+v", preview.Error, imported.Error)
	}
	sourceID := imported.Data.SourceID

	listed := service.ListEditableDefinitions(ctx, SourceRequest{SourceID: sourceID})
	if !listed.OK || listed.Data.SourceID != sourceID || len(listed.Data.Items) != 2 {
		t.Fatalf("static source was not editable: %+v", listed)
	}
	items := listed.Data.Items

	appended := service.BatchImportManualDefinitions(ctx, BatchManualDraft{
		Text: c, SourceID: sourceID, ExpectedRevision: listed.Data.Revision,
	})
	if !appended.OK || appended.Data.SourceID != sourceID || len(appended.Data.Added) != 1 || len(appended.Data.Items) != 3 {
		t.Fatalf("append into static source failed: %+v", appended)
	}
	if appended.Data.Items[2].SourceID != sourceID || appended.Data.Items[2].Manual {
		t.Fatalf("appended node lost its owner or was marked manual: %+v", appended.Data.Items[2])
	}

	// Renaming without a URI keeps the stored connection parameters.
	renamed := service.UpdateManualDefinition(ctx, ManualDefinitionDraft{
		Name: "A2", DefinitionID: items[0].ID, ExpectedRevision: appended.Data.Revision, SourceID: sourceID,
	})
	if !renamed.OK || renamed.Data.Name != "A2" || renamed.Data.Protocol != "ss" || renamed.Data.Manual {
		t.Fatalf("rename-only update failed: %+v", renamed)
	}
	if renamed.Data.Transport != items[0].Transport || renamed.Data.TLS != items[0].TLS {
		t.Fatalf("rename-only update dropped connection parameters: %+v", renamed.Data)
	}

	reordered := service.ReorderManualDefinitions(ctx, ManualReorderDraft{
		DefinitionIDs:    []string{appended.Data.Items[2].ID, appended.Data.Items[1].ID, items[0].ID},
		ExpectedRevision: renamed.Data.Revision, SourceID: sourceID,
	})
	if !reordered.OK || len(reordered.Data.Items) != 3 || reordered.Data.Items[0].Name != "C" || reordered.Data.Items[2].Name != "A2" {
		t.Fatalf("reorder inside static source failed: %+v", reordered)
	}

	impact := service.PreviewDeleteManualDefinition(ctx, SourceImpactRequest{
		ID: reordered.Data.Items[2].ID, ExpectedRevision: reordered.Data.Revision, SourceID: sourceID,
	})
	if !impact.OK {
		t.Fatalf("delete preview failed: %+v", impact.Error)
	}
	if removed := service.DeleteManualDefinition(ctx, GroupConfirmation{Token: impact.Data.Token}); !removed.OK {
		t.Fatalf("delete failed: %+v", removed.Error)
	}
	afterDelete := service.ListEditableDefinitions(ctx, SourceRequest{SourceID: sourceID})
	if !afterDelete.OK || len(afterDelete.Data.Items) != 2 {
		t.Fatalf("delete did not shrink the static source: %+v", afterDelete)
	}

	replaced := service.ReplaceManualDefinitions(ctx, ManualReplaceDraft{
		Text: b + "\n" + c, SourceID: sourceID, ExpectedRevision: afterDelete.Data.Revision,
	})
	if !replaced.OK || len(replaced.Data.Items) != 2 || replaced.Data.Items[0].Name != "B" || replaced.Data.Items[1].Name != "C" {
		t.Fatalf("replace inside static source failed: %+v", replaced)
	}

	page := service.List(ctx, PageRequest{})
	if !page.OK || len(page.Data.Items) != 1 || page.Data.Items[0].Manual || page.Data.Items[0].NodeCount != 2 {
		t.Fatalf("static source summary changed after node edits: %+v", page)
	}
}

func TestURLSubscriptionRejectsInPlaceNodeEditing(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "ss://aes-128-gcm:fixture@proxy.example:443#remote\n")
	}))
	defer server.Close()
	service := NewSourceService(NewWorkspaceService(workspace))
	preview := service.PreviewImport(ctx, ImportDraft{Name: "订阅", Kind: "url", URL: server.URL + "/sub"})
	imported := service.CommitImport(ctx, ImportConfirmation{Token: preview.Data.Token})
	if !preview.OK || !imported.OK {
		t.Fatalf("import failed: %+v %+v", preview.Error, imported.Error)
	}
	result := service.BatchImportManualDefinitions(ctx, BatchManualDraft{
		Text: "ss://aes-128-gcm:fixture@127.0.0.1:8404#local", SourceID: imported.Data.SourceID,
	})
	if result.OK || result.Error.Code != "INVALID_INPUT" {
		t.Fatalf("remote subscription accepted in-place node editing: %+v", result)
	}
	if listed := service.ListEditableDefinitions(ctx, SourceRequest{SourceID: imported.Data.SourceID}); listed.OK {
		t.Fatalf("remote subscription was reported editable: %+v", listed)
	}
}

func TestManualBatchImportReplaceAndReorder(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	service := NewSourceService(NewWorkspaceService(workspace))
	a := "ss://aes-128-gcm:fixture@127.0.0.1:8301#A"
	b := "ss://aes-128-gcm:fixture@127.0.0.1:8302#B"
	c := "ss://aes-128-gcm:fixture@127.0.0.1:8303#C"

	batch := service.BatchImportManualDefinitions(ctx, BatchManualDraft{Text: a + "\nunknown://invalid\n" + b})
	if !batch.OK || len(batch.Data.Added) != 2 || len(batch.Data.Issues) != 1 || batch.Data.Issues[0].Line != 2 {
		t.Fatalf("batch import did not report per-line results: %+v", batch)
	}
	if batch.Data.NodeCount != 2 {
		t.Fatalf("unexpected manual node count: %+v", batch.Data)
	}
	for _, item := range batch.Data.Items {
		if item.SourceID != batch.Data.SourceID || item.SourceID == "" {
			t.Fatalf("manual item lost its owning source: %+v", item)
		}
	}
	page := service.List(ctx, PageRequest{})
	if !page.OK || len(page.Data.Items) != 1 || !page.Data.Items[0].Manual || page.Data.Items[0].NodeCount != 2 {
		t.Fatalf("manual source summary is incomplete: %+v", page)
	}
	manualSource := page.Data.Items[0]
	if batch.Data.SourceID != manualSource.ID {
		t.Fatal("batch import did not target the dedicated manual source")
	}

	encoded := base64.StdEncoding.EncodeToString([]byte(c + "\n"))
	prepended := service.BatchImportManualDefinitions(ctx, BatchManualDraft{Text: encoded, Position: "prepend", ExpectedRevision: batch.Data.Revision})
	if !prepended.OK || len(prepended.Data.Added) != 1 || len(prepended.Data.Issues) != 0 {
		t.Fatalf("base64 prepend failed: %+v", prepended)
	}
	items := prepended.Data.Items
	if len(items) != 3 || items[0].Name != "C" || items[1].Name != "A" || items[2].Name != "B" {
		t.Fatalf("prepend order is wrong: %+v", items)
	}

	unchanged := service.ReplaceManualDefinitions(ctx, ManualReplaceDraft{Text: a + "\nunknown://invalid", ExpectedRevision: prepended.Data.Revision})
	if !unchanged.OK || len(unchanged.Data.Issues) != 1 || len(unchanged.Data.Items) != 0 {
		t.Fatalf("invalid replace was not rejected atomically: %+v", unchanged)
	}
	current := service.ListManualDefinitions(ctx)
	if !current.OK || len(current.Data.Items) != 3 {
		t.Fatal("rejected replace changed the manual list")
	}

	reordered := service.ReorderManualDefinitions(ctx, ManualReorderDraft{
		DefinitionIDs: []string{items[2].ID, items[1].ID, items[0].ID}, ExpectedRevision: current.Data.Revision,
	})
	if !reordered.OK || len(reordered.Data.Items) != 3 ||
		reordered.Data.Items[0].Name != "B" || reordered.Data.Items[1].Name != "A" || reordered.Data.Items[2].Name != "C" {
		t.Fatalf("reorder failed: %+v", reordered)
	}

	impact := service.PreviewDeleteManualDefinition(ctx, SourceImpactRequest{ID: reordered.Data.Items[1].ID, ExpectedRevision: reordered.Data.Revision})
	if !impact.OK {
		t.Fatalf("manual delete preview failed: %+v", impact.Error)
	}
	if removed := service.DeleteManualDefinition(ctx, GroupConfirmation{Token: impact.Data.Token}); !removed.OK {
		t.Fatalf("manual delete failed: %+v", removed.Error)
	}
	after := service.ListManualDefinitions(ctx)
	if !after.OK || len(after.Data.Items) != 2 || after.Data.Items[0].Name != "B" || after.Data.Items[1].Name != "C" {
		t.Fatalf("delete did not leave the expected order: %+v", *after.Data)
	}
}

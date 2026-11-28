package desktop

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

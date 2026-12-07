package sources_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"relayloom/internal/application/sources"
	"relayloom/internal/domain/source"
)

func TestPreviewAndCommitImportReconcileOnceAndReplayTheReceipt(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	input := connectionInput("fixture", connectionRecord(1, "A", "127.0.0.1"), connectionRecord(2, "B", "127.0.0.2"))

	preview, err := f.service.PreviewImport(ctx, sources.PreviewRequest{
		Name: "One", Kind: "text", Revision: 5, State: sources.EntryState{Input: input},
	})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Token == "" || preview.Format != "uri" || preview.CompleteCount != 2 || preview.IssueCount != 0 || preview.OtherCount != 0 {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	if commits := f.store.importCommitCount(); commits != 0 {
		t.Fatalf("preview wrote %d commits", commits)
	}

	receipt, err := f.service.CommitImport(ctx, preview.Token)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.SourceID == "" || receipt.EntryID == "" || receipt.Sequence != 1 {
		t.Fatalf("unexpected receipt: %+v", receipt)
	}
	detections, imported, failures, _, definitions, _ := f.effects.counts()
	if detections != 1 || imported != 1 || failures != 0 || definitions != 1 {
		t.Fatalf("unexpected effects: detections=%d imported=%d failures=%d definitions=%d", detections, imported, failures, definitions)
	}
	f.effects.mu.Lock()
	next := f.effects.detections[0].next
	f.effects.mu.Unlock()
	if len(next.Definitions) != 2 {
		t.Fatalf("detection did not receive the reconciled identities: %+v", next)
	}

	replayed, err := f.service.CommitImport(ctx, preview.Token)
	if err != nil || replayed != receipt {
		t.Fatalf("replay did not return the original receipt: %+v %v", replayed, err)
	}
	if commits := f.store.importCommitCount(); commits != 1 {
		t.Fatalf("replay wrote again: %d commits", commits)
	}
}

func TestPreviewOfUnusableInputKeepsNoConfirmation(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	first, err := f.service.PreviewImport(ctx, sources.PreviewRequest{
		Name: "Old", Kind: "text", State: sources.EntryState{Input: connectionInput("fixture", connectionRecord(1, "A", "127.0.0.1"))},
	})
	if err != nil || first.Token == "" {
		t.Fatalf("first preview failed: %v", err)
	}
	second, err := f.service.PreviewImport(ctx, sources.PreviewRequest{
		Name: "New", Kind: "text", State: sources.EntryState{Input: source.Input{Format: "uri", Code: "EMPTY_INPUT"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.Token != "" || second.Code != "EMPTY_INPUT" {
		t.Fatalf("unusable preview kept a token: %+v", second)
	}
	if _, err := f.service.CommitImport(ctx, first.Token); !errors.Is(err, sources.ErrStaleConfirmation) {
		t.Fatalf("previous token survived a new preview: %v", err)
	}
}

func TestCommitImportRejectsExpiredTokenAndRevisionConflict(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()

	expired, err := f.service.PreviewImport(ctx, sources.PreviewRequest{
		Name: "Expired", Kind: "text", State: sources.EntryState{Input: connectionInput("fixture", connectionRecord(1, "A", "127.0.0.1"))},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.advance(6 * time.Minute)
	if _, err := f.service.CommitImport(ctx, expired.Token); !errors.Is(err, sources.ErrStaleConfirmation) {
		t.Fatalf("expired token accepted: %v", err)
	}

	f.store.commitImportErr = sources.ErrRevisionConflict
	conflicted, err := f.service.PreviewImport(ctx, sources.PreviewRequest{
		Name: "Moved", Kind: "text", Revision: 7, State: sources.EntryState{Input: connectionInput("fixture", connectionRecord(1, "A", "127.0.0.1"))},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.CommitImport(ctx, conflicted.Token); !errors.Is(err, sources.ErrStaleWorkspacePreview) {
		t.Fatalf("revision conflict not reported: %v", err)
	}
	detections, _, failures, _, definitions, _ := f.effects.counts()
	if detections != 0 || definitions != 0 || failures != 0 {
		t.Fatalf("failed commit ran effects: detections=%d definitions=%d failures=%d", detections, definitions, failures)
	}

	f.store.commitImportErr = nil
	recovered, err := f.service.PreviewImport(ctx, sources.PreviewRequest{
		Name: "Recovered", Kind: "text", Revision: 8, State: sources.EntryState{Input: connectionInput("fixture", connectionRecord(1, "A", "127.0.0.1"))},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.CommitImport(ctx, recovered.Token); err != nil {
		t.Fatalf("workspace did not recover after a conflict: %v", err)
	}
}

func TestFailedImportRecordsOneFailureAndDoesNotEnqueueDetection(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	f.store.commitImportErr = errSynthetic
	preview, err := f.service.PreviewImport(ctx, sources.PreviewRequest{
		Name: "Broken", Kind: "text", State: sources.EntryState{Input: connectionInput("fixture", connectionRecord(1, "A", "127.0.0.1"))},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.CommitImport(ctx, preview.Token); !errors.Is(err, sources.ErrImportFailed) {
		t.Fatalf("unexpected commit result: %v", err)
	}
	detections, _, failures, _, definitions, _ := f.effects.counts()
	if detections != 0 || definitions != 0 || failures != 1 {
		t.Fatalf("unexpected failure effects: detections=%d definitions=%d failures=%d", detections, definitions, failures)
	}
	f.effects.mu.Lock()
	failure := f.effects.importFailures[0]
	f.effects.mu.Unlock()
	if !strings.HasSuffix(failure, "/Broken/IMPORT_FAILED") {
		t.Fatalf("unexpected failure subject: %q", failure)
	}
}

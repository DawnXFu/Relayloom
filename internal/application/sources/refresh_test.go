package sources_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"relayloom/internal/application/sources"
	"relayloom/internal/domain/source"
)

func seedRefreshState(t *testing.T, f *fixture, kind string, state sources.EntryState) {
	t.Helper()
	payload, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	f.store.seed(sources.Entry{ID: "entry-1", SourceID: "source-1", Kind: kind}, payload)
}

func refreshableState(raw string, records ...source.Record) sources.EntryState {
	return sources.EntryState{
		Input:      connectionInput(raw, records...),
		Profile:    &sources.RequestProfile{URL: "https://example.test/sub"},
		Validators: sources.Validators{Identity: "identity", ETag: "etag", HasSnapshot: true},
		Refresh:    sources.RefreshState{State: "updated", LastSuccess: "2026-12-01T00:00:00Z"},
	}
}

func storedState(t *testing.T, f *fixture) sources.EntryState {
	t.Helper()
	f.store.mu.Lock()
	payload := cloneBytes(f.store.inputs["entry-1"])
	f.store.mu.Unlock()
	var state sources.EntryState
	if err := json.Unmarshal(payload, &state); err != nil {
		t.Fatal(err)
	}
	return state
}

func TestRefreshEntryUpdatesSnapshotReconcilesAndNotifies(t *testing.T) {
	f := newFixture(t)
	seedRefreshState(t, f, "url", refreshableState("old", connectionRecord(1, "A", "127.0.0.1")))
	upload := uint64(1024)
	f.fetcher.result = sources.FetchResult{
		Input:      connectionInput("new", connectionRecord(1, "B", "127.0.0.2"), connectionRecord(2, "C", "127.0.0.3")),
		Validators: sources.Validators{Identity: "next", ETag: "next", HasSnapshot: true},
		Metadata:   sources.ServiceMetadata{Upload: &upload},
	}

	result, err := f.service.RefreshEntry(t.Context(), "entry-1")
	if err != nil {
		t.Fatal(err)
	}
	if result.Refresh.State != "updated" || result.Sequence != 1 || result.EntryID != "entry-1" {
		t.Fatalf("unexpected refresh result: %+v", result)
	}
	detections, _, _, refreshed, _, refreshEvents := f.effects.counts()
	if detections != 1 || refreshed != 1 || refreshEvents != 1 {
		t.Fatalf("unexpected effects: detections=%d refreshed=%d events=%d", detections, refreshed, refreshEvents)
	}
	f.store.mu.Lock()
	commits := len(f.store.refreshCommits)
	graph := cloneBytes(f.store.graphs["source-1"])
	f.store.mu.Unlock()
	if commits != 1 || len(graph) == 0 {
		t.Fatalf("refresh did not commit a graph: commits=%d graph=%d", commits, len(graph))
	}
	state := storedState(t, f)
	if string(state.Input.Raw) != "new" || state.Validators.Identity != "next" || state.Refresh.State != "updated" {
		t.Fatalf("stored snapshot is stale: %+v", state)
	}
	if state.Refresh.Added != 2 || state.Refresh.Removed != 0 {
		t.Fatalf("unexpected reconciliation counts: %+v", state.Refresh)
	}
	if state.Metadata.Upload == nil || *state.Metadata.Upload != upload {
		t.Fatalf("metadata was not stored: %+v", state.Metadata)
	}
	if call := f.fetcher.lastCall(); call.cache.Identity != "identity" || call.profile.URL == "" {
		t.Fatalf("fetch did not receive the stored profile and validators: %+v", call)
	}
}

func TestRefreshEntryUnchangedKeepsSnapshotAndSkipsGraph(t *testing.T) {
	f := newFixture(t)
	seedRefreshState(t, f, "url", refreshableState("old", connectionRecord(1, "A", "127.0.0.1")))
	f.fetcher.result = sources.FetchResult{Unchanged: true, Validators: sources.Validators{Identity: "identity", HasSnapshot: true}}

	result, err := f.service.RefreshEntry(t.Context(), "entry-1")
	if err != nil {
		t.Fatal(err)
	}
	if result.Refresh.State != "unchanged" {
		t.Fatalf("unexpected unchanged status: %+v", result.Refresh)
	}
	detections, _, _, refreshed, _, _ := f.effects.counts()
	if detections != 0 || refreshed != 1 {
		t.Fatalf("unexpected effects: detections=%d refreshed=%d", detections, refreshed)
	}
	f.store.mu.Lock()
	graph := f.store.graphs["source-1"]
	f.store.mu.Unlock()
	if len(graph) != 0 {
		t.Fatal("unchanged refresh rebuilt the identity graph")
	}
	if state := storedState(t, f); string(state.Input.Raw) != "old" {
		t.Fatalf("unchanged refresh replaced the snapshot: %q", state.Input.Raw)
	}
}

func TestRefreshEntryFailurePersistsStatusAndKeepsLastValidSnapshot(t *testing.T) {
	f := newFixture(t)
	state := refreshableState("old", connectionRecord(1, "A", "127.0.0.1"))
	state.Refresh = sources.RefreshState{State: "updated", LastSuccess: "2026-12-01T00:00:00Z", Failures: 1}
	seedRefreshState(t, f, "url", state)
	f.fetcher.result = sources.FetchResult{Code: "SOURCE_GONE"}

	result, err := f.service.RefreshEntry(t.Context(), "entry-1")
	if err != nil {
		t.Fatal(err)
	}
	if result.Refresh.State != "failed" || result.Refresh.Code != "SOURCE_GONE" ||
		result.Refresh.LastSuccess != "2026-12-01T00:00:00Z" || result.Refresh.Failures != 2 {
		t.Fatalf("unexpected failed status: %+v", result.Refresh)
	}
	detections, _, _, refreshed, _, _ := f.effects.counts()
	if detections != 0 || refreshed != 1 {
		t.Fatalf("unexpected effects: detections=%d refreshed=%d", detections, refreshed)
	}
	stored := storedState(t, f)
	if string(stored.Input.Raw) != "old" || stored.Refresh.State != "failed" {
		t.Fatalf("failed refresh replaced the last valid snapshot: %+v", stored)
	}
}

func TestRefreshEntryRejectsStaticEntryWithoutFetching(t *testing.T) {
	f := newFixture(t)
	seedRefreshState(t, f, "text", sources.EntryState{Input: connectionInput("static", connectionRecord(1, "A", "127.0.0.1"))})
	if _, err := f.service.RefreshEntry(t.Context(), "entry-1"); !errors.Is(err, sources.ErrStaticInputUnsupported) {
		t.Fatalf("static entry was refreshed: %v", err)
	}
	if calls := f.fetcher.callCount(); calls != 0 {
		t.Fatalf("static entry performed %d fetches", calls)
	}
}

func TestRefreshEntryRevisionConflictLeavesWorkspaceUntouched(t *testing.T) {
	f := newFixture(t)
	seedRefreshState(t, f, "url", refreshableState("old", connectionRecord(1, "A", "127.0.0.1")))
	f.fetcher.hook = func(context.Context) sources.FetchResult {
		competing, err := json.Marshal(refreshableState("competing", connectionRecord(1, "Z", "127.0.0.9")))
		if err != nil {
			t.Error(err)
		}
		f.store.setInput("entry-1", competing)
		return sources.FetchResult{Input: connectionInput("new", connectionRecord(1, "B", "127.0.0.2")), Validators: sources.Validators{Identity: "next"}}
	}
	if _, err := f.service.RefreshEntry(t.Context(), "entry-1"); !errors.Is(err, sources.ErrRevisionConflict) {
		t.Fatalf("concurrent write was not detected: %v", err)
	}
	detections, _, _, _, _, _ := f.effects.counts()
	if detections != 0 {
		t.Fatal("conflicted refresh enqueued detection")
	}
	f.store.mu.Lock()
	commits := len(f.store.refreshCommits)
	f.store.mu.Unlock()
	if commits != 0 {
		t.Fatal("conflicted refresh wrote the workspace")
	}
	if state := storedState(t, f); string(state.Input.Raw) != "competing" {
		t.Fatalf("conflicted refresh overwrote the competing writer: %q", state.Input.Raw)
	}
}

func TestRefreshEntryIsNotReenteredAndHonoursCancellation(t *testing.T) {
	f := newFixture(t)
	seedRefreshState(t, f, "url", refreshableState("old", connectionRecord(1, "A", "127.0.0.1")))
	started, release := make(chan struct{}), make(chan struct{})
	f.fetcher.hook = func(context.Context) sources.FetchResult {
		close(started)
		<-release
		return sources.FetchResult{Unchanged: true}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := f.service.RefreshEntry(t.Context(), "entry-1"); err != nil {
			t.Error(err)
		}
	}()
	<-started
	if _, err := f.service.RefreshEntry(t.Context(), "entry-1"); !errors.Is(err, sources.ErrSourceBusy) {
		t.Fatalf("second refresh was accepted: %v", err)
	}
	close(release)
	<-done

	ctx, cancel := context.WithCancel(t.Context())
	f.fetcher.hook = func(context.Context) sources.FetchResult {
		cancel()
		return sources.FetchResult{Input: connectionInput("late", connectionRecord(1, "C", "127.0.0.3"))}
	}
	if _, err := f.service.RefreshEntry(ctx, "entry-1"); !errors.Is(err, sources.ErrRequestCancelled) {
		t.Fatalf("cancelled refresh committed: %v", err)
	}
}

func TestDueEntriesHonoursPolicyOrderingAndLimit(t *testing.T) {
	f := newFixture(t)
	now := f.currentTime()
	due := sources.RefreshState{LastAttempt: now.Add(-2 * time.Hour).Format(time.RFC3339Nano)}
	fresh := sources.RefreshState{LastAttempt: now.Add(-time.Minute).Format(time.RFC3339Nano)}
	f.store.seed(sources.Entry{ID: "entry-1", SourceID: "source-1", Kind: "url"}, mustJSON(t, sources.EntryState{Refresh: due}))
	f.store.seed(sources.Entry{ID: "entry-2", SourceID: "source-1", Kind: "url"}, mustJSON(t, sources.EntryState{Refresh: fresh}))
	f.store.seed(sources.Entry{ID: "entry-3", SourceID: "source-2", Kind: "url"}, mustJSON(t, sources.EntryState{}))
	f.store.seed(sources.Entry{ID: "entry-4", SourceID: "source-2", Kind: "text"}, mustJSON(t, sources.EntryState{}))
	f.store.policy = sources.RefreshPolicy{IntervalMinutes: 60}

	entries, err := f.service.DueEntries(t.Context(), sources.RefreshConcurrency, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0] != "entry-1" || entries[1] != "entry-3" {
		t.Fatalf("unexpected due entries: %v", entries)
	}
	limited, err := f.service.DueEntries(t.Context(), 1, now)
	if err != nil || len(limited) != 1 || limited[0] != "entry-1" {
		t.Fatalf("limit was not honoured: %v %v", limited, err)
	}
	f.store.policy = sources.RefreshPolicy{Disabled: true}
	if entries, err := f.service.DueEntries(t.Context(), sources.RefreshConcurrency, now); err != nil || len(entries) != 0 {
		t.Fatalf("disabled policy scheduled work: %v %v", entries, err)
	}
}

func TestRefreshEntryWorkspaceEpochChangeConflicts(t *testing.T) {
	f := newFixture(t)
	seedRefreshState(t, f, "url", refreshableState("old", connectionRecord(1, "A", "127.0.0.1")))
	f.fetcher.hook = func(context.Context) sources.FetchResult {
		f.store.epoch++
		return sources.FetchResult{Input: connectionInput("new", connectionRecord(1, "B", "127.0.0.2"))}
	}
	if _, err := f.service.RefreshEntry(t.Context(), "entry-1"); !errors.Is(err, sources.ErrRevisionConflict) {
		t.Fatalf("workspace generation change was not detected: %v", err)
	}
	f.store.mu.Lock()
	commits := len(f.store.refreshCommits)
	f.store.mu.Unlock()
	if commits != 0 {
		t.Fatal("refresh committed after the workspace generation changed")
	}
}

func TestRefreshSourceReportsPerEntryFailureAndKeepsBatchSuccessful(t *testing.T) {
	f := newFixture(t)
	state := refreshableState("old", connectionRecord(1, "A", "127.0.0.1"))
	payload := mustJSON(t, state)
	f.store.seed(sources.Entry{ID: "entry-1", SourceID: "source-1", Kind: "url"}, payload)
	f.store.seed(sources.Entry{ID: "entry-2", SourceID: "source-1", Kind: "url"}, payload)
	f.fetcher.result = sources.FetchResult{Unchanged: true}

	results, err := f.service.RefreshSource(t.Context(), "source-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("unexpected batch results: %+v", results)
	}
	for _, result := range results {
		if result.Refresh.State != "unchanged" {
			t.Fatalf("batch entry did not refresh: %+v", result)
		}
	}
}

func TestRefreshSourceTurnsOneErroredEntryIntoAFailedResult(t *testing.T) {
	f := newFixture(t)
	state := refreshableState("old", connectionRecord(1, "A", "127.0.0.1"))
	payload := mustJSON(t, state)
	f.store.seed(sources.Entry{ID: "entry-1", SourceID: "source-1", Kind: "url"}, payload)
	f.fetcher.hook = func(context.Context) sources.FetchResult {
		f.store.setInput("entry-1", mustJSON(t, refreshableState("competing", connectionRecord(1, "Z", "127.0.0.9"))))
		return sources.FetchResult{Input: connectionInput("new", connectionRecord(1, "B", "127.0.0.2"))}
	}

	results, err := f.service.RefreshSource(t.Context(), "source-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].EntryID != "entry-1" || results[0].Refresh.State != "failed" ||
		results[0].Refresh.Code != "REVISION_CONFLICT" || results[0].Sequence != 0 {
		t.Fatalf("unexpected failed batch result: %+v", results)
	}
	f.effects.mu.Lock()
	failures := append([]string(nil), f.effects.refreshFailures...)
	f.effects.mu.Unlock()
	if len(failures) != 1 || failures[0] != "entry-1/REVISION_CONFLICT" {
		t.Fatalf("batch failure was not recorded once: %v", failures)
	}
	f.store.mu.Lock()
	commits := len(f.store.refreshCommits)
	f.store.mu.Unlock()
	if commits != 0 {
		t.Fatal("errored batch entry wrote the workspace")
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

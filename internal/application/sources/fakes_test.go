package sources_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"relayloom/internal/application/sources"
	"relayloom/internal/domain/source"
)

type fakeStore struct {
	mu               sync.Mutex
	entries          []sources.Entry
	inputs           map[string][]byte
	graphs           map[string][]byte
	name             string
	epoch            uint64
	policy           sources.RefreshPolicy
	commitImportErr  error
	commitRefreshErr error
	importCommits    []sources.ImportCommit
	refreshCommits   []sources.RefreshCommit
	sequence         int64
}

func newFakeStore() *fakeStore {
	return &fakeStore{inputs: map[string][]byte{}, graphs: map[string][]byte{}, name: "Fixture", epoch: 1}
}

func (f *fakeStore) ReadSourceGraph(_ context.Context, sourceID string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return cloneBytes(f.graphs[sourceID]), nil
}

func (f *fakeStore) SourceEntries(_ context.Context, sourceID string, urlOnly bool) ([]sources.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var result []sources.Entry
	for _, entry := range f.entries {
		if sourceID != "" && entry.SourceID != sourceID {
			continue
		}
		if urlOnly && entry.Kind != "url" {
			continue
		}
		result = append(result, entry)
	}
	return result, nil
}

func (f *fakeStore) SourceRequestKey(context.Context) ([]byte, error) {
	return []byte("0123456789abcdef0123456789abcdef"), nil
}

func (f *fakeStore) ReadSourceInput(_ context.Context, entryID string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	value, ok := f.inputs[entryID]
	if !ok {
		return nil, sources.ErrNotFound
	}
	return cloneBytes(value), nil
}

func (f *fakeStore) SourceEntry(_ context.Context, entryID string) (sources.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, entry := range f.entries {
		if entry.ID == entryID {
			return entry, nil
		}
	}
	return sources.Entry{}, sources.ErrNotFound
}

func (f *fakeStore) HasSourceEntry(_ context.Context, entryID string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, entry := range f.entries {
		if entry.ID == entryID {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeStore) SourceName(context.Context, string) (string, error) { return f.name, nil }

func (f *fakeStore) Epoch() uint64 { return f.epoch }

func (f *fakeStore) CommitImport(_ context.Context, value sources.ImportCommit) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.commitImportErr != nil {
		return 0, f.commitImportErr
	}
	f.sequence++
	f.importCommits = append(f.importCommits, value)
	f.inputs[value.EntryID] = cloneBytes(value.Payload)
	f.graphs[value.SourceID] = cloneBytes(value.Graph)
	f.entries = append(f.entries, sources.Entry{ID: value.EntryID, SourceID: value.SourceID, Kind: value.Kind})
	return f.sequence, nil
}

func (f *fakeStore) CommitRefresh(_ context.Context, value sources.RefreshCommit) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.commitRefreshErr != nil {
		return 0, f.commitRefreshErr
	}
	f.sequence++
	f.refreshCommits = append(f.refreshCommits, value)
	f.inputs[value.EntryID] = cloneBytes(value.Payload)
	f.graphs[value.SourceID] = cloneBytes(value.Graph)
	return f.sequence, nil
}

func (f *fakeStore) RefreshPolicy(context.Context) (sources.RefreshPolicy, error) {
	return f.policy, nil
}

func (f *fakeStore) setInput(entryID string, value []byte) {
	f.mu.Lock()
	f.inputs[entryID] = cloneBytes(value)
	f.mu.Unlock()
}

func (f *fakeStore) seed(entry sources.Entry, value []byte) {
	f.mu.Lock()
	f.entries = append(f.entries, entry)
	f.inputs[entry.ID] = cloneBytes(value)
	f.mu.Unlock()
}

func (f *fakeStore) importCommitCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.importCommits)
}

type fetchCall struct {
	profile sources.RequestProfile
	cache   sources.Validators
}

type fakeFetcher struct {
	mu     sync.Mutex
	result sources.FetchResult
	hook   func(context.Context) sources.FetchResult
	calls  []fetchCall
	keys   [][]byte
}

func (f *fakeFetcher) Fetch(ctx context.Context, key []byte, profile sources.RequestProfile, cache sources.Validators) sources.FetchResult {
	f.mu.Lock()
	f.calls = append(f.calls, fetchCall{profile: profile, cache: cache})
	f.keys = append(f.keys, cloneBytes(key))
	hook := f.hook
	result := f.result
	f.mu.Unlock()
	if hook != nil {
		return hook(ctx)
	}
	return result
}

func (f *fakeFetcher) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeFetcher) lastCall() fetchCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return fetchCall{}
	}
	return f.calls[len(f.calls)-1]
}

type detectionCall struct {
	sourceID string
	prior    source.IdentityState
	next     source.IdentityState
}

type refreshActivity struct {
	sourceID string
	name     string
	status   sources.RefreshState
}

type fakeEffects struct {
	mu              sync.Mutex
	detections      []detectionCall
	imported        []string
	importFailures  []string
	refreshed       []refreshActivity
	definitionSeqs  []int64
	refreshSeqs     []int64
	refreshFailures []string
}

func (f *fakeEffects) Detection(_ context.Context, sourceID string, prior, next source.IdentityState) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.detections = append(f.detections, detectionCall{sourceID: sourceID, prior: prior, next: next})
}

func (f *fakeEffects) Imported(_ context.Context, sourceID, name string, _ int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.imported = append(f.imported, sourceID+"/"+name)
}

func (f *fakeEffects) ImportFailed(_ context.Context, sourceID, name, code string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.importFailures = append(f.importFailures, sourceID+"/"+name+"/"+code)
}

func (f *fakeEffects) Refreshed(_ context.Context, sourceID, name string, status sources.RefreshState) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refreshed = append(f.refreshed, refreshActivity{sourceID: sourceID, name: name, status: status})
}

func (f *fakeEffects) DefinitionChanged(_ context.Context, _ string, sequence int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.definitionSeqs = append(f.definitionSeqs, sequence)
}

func (f *fakeEffects) RefreshChanged(_ context.Context, _ string, sequence int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refreshSeqs = append(f.refreshSeqs, sequence)
}

func (f *fakeEffects) RefreshFailure(_ context.Context, entryID, code string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refreshFailures = append(f.refreshFailures, entryID+"/"+code)
}

func (f *fakeEffects) counts() (detections, imported, failures, refreshed, definitions, refreshEvents int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.detections), len(f.imported), len(f.importFailures), len(f.refreshed), len(f.definitionSeqs), len(f.refreshSeqs)
}

type fixture struct {
	service *sources.Service
	store   *fakeStore
	fetcher *fakeFetcher
	effects *fakeEffects
	now     *time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	store := newFakeStore()
	fetcher := &fakeFetcher{}
	effects := &fakeEffects{}
	clock := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	ids := 0
	service := sources.NewService(sources.Dependencies{
		Ports:   store,
		Fetcher: fetcher,
		Effects: effects,
		Lock:    &sync.Mutex{},
		NewID: func() (string, error) {
			ids++
			return fmt.Sprintf("id-%d", ids), nil
		},
		Normalize: func(value string) string { return value },
		Now:       func() time.Time { return clock },
	})
	return &fixture{service: service, store: store, fetcher: fetcher, effects: effects, now: &clock}
}

func (f *fixture) advance(duration time.Duration) { *f.now = f.now.Add(duration) }

func (f *fixture) currentTime() time.Time { return *f.now }

func cloneBytes(value []byte) []byte {
	if value == nil {
		return nil
	}
	return append([]byte(nil), value...)
}

func connectionRecord(index int, name, server string) source.Record {
	return source.Record{
		Index: index, State: source.Complete, Name: name,
		Connection: &source.Connection{
			Protocol: "ss", Server: server, Port: 8388,
			Cipher: "aes-128-gcm", Credential: "synthetic",
		},
	}
}

func connectionInput(raw string, records ...source.Record) source.Input {
	return source.Input{Raw: []byte(raw), Format: "uri", Records: records, Usable: true}
}

var errSynthetic = errors.New("synthetic failure")

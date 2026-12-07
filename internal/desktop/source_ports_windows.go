package desktop

import (
	"context"
	"errors"

	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/application/sources"
	"relayloom/internal/infrastructure/sqlite"
)

// sourceStoreError translates the repository sentinels the use cases select on,
// so the application layer never imports the SQLite package for them.
func sourceStoreError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, sqlite.ErrNotFound):
		return sources.ErrNotFound
	case errors.Is(err, sqlite.ErrRevisionConflict):
		return sources.ErrRevisionConflict
	default:
		return err
	}
}

// sourcePort adapts the sqlite workspace and its generation counter to the
// source use-case ports.
type sourcePort struct{ workspace *WorkspaceService }

func (p sourcePort) ReadSourceGraph(ctx context.Context, sourceID string) ([]byte, error) {
	return p.workspace.workspace.ReadSourceGraph(ctx, sourceID)
}

func (p sourcePort) SourceEntries(ctx context.Context, sourceID string, urlOnly bool) ([]sources.Entry, error) {
	rows, err := p.workspace.workspace.SourceEntries(ctx, sourceID, urlOnly)
	if err != nil {
		return nil, sourceStoreError(err)
	}
	entries := make([]sources.Entry, len(rows))
	for i, row := range rows {
		entries[i] = sources.Entry{ID: row.ID, SourceID: row.SourceID, Kind: row.Kind}
	}
	return entries, nil
}

func (p sourcePort) SourceRequestKey(ctx context.Context) ([]byte, error) {
	return p.workspace.workspace.SourceRequestKey(ctx)
}

func (p sourcePort) ReadSourceInput(ctx context.Context, entryID string) ([]byte, error) {
	value, err := p.workspace.workspace.ReadSourceInput(ctx, entryID)
	return value, sourceStoreError(err)
}

func (p sourcePort) SourceEntry(ctx context.Context, entryID string) (sources.Entry, error) {
	row, err := p.workspace.workspace.SourceEntry(ctx, entryID)
	if err != nil {
		return sources.Entry{}, sourceStoreError(err)
	}
	return sources.Entry{ID: row.ID, SourceID: row.SourceID, Kind: row.Kind}, nil
}

func (p sourcePort) HasSourceEntry(ctx context.Context, entryID string) (bool, error) {
	exists, err := p.workspace.workspace.HasSourceEntry(ctx, entryID)
	return exists, sourceStoreError(err)
}

func (p sourcePort) SourceName(ctx context.Context, sourceID string) (string, error) {
	imported, err := p.workspace.workspace.ImportedSource(ctx, sourceID)
	if err != nil {
		return "", sourceStoreError(err)
	}
	return imported.Name, nil
}

func (p sourcePort) Epoch() uint64 { return p.workspace.generation }

func (p sourcePort) CommitImport(ctx context.Context, value sources.ImportCommit) (int64, error) {
	sequence, err := p.workspace.workspace.CommitSourceInput(ctx, sqlite.SourceEntryImport{
		SourceID: value.SourceID, EntryID: value.EntryID, Name: value.Name, Kind: value.Kind,
		Payload: value.Payload, Revision: value.Revision, Graph: value.Graph, Identity: value.Identity,
	})
	return sequence, sourceStoreError(err)
}

func (p sourcePort) CommitRefresh(ctx context.Context, value sources.RefreshCommit) (int64, error) {
	sequence, err := p.workspace.workspace.CommitSourceRefresh(ctx, sqlite.SourceEntryImport{
		SourceID: value.SourceID, EntryID: value.EntryID, Payload: value.Payload, Graph: value.Graph,
		Identity: value.Identity, ExpectedRevision: value.ExpectedRevision,
	})
	return sequence, sourceStoreError(err)
}

func (p sourcePort) RefreshPolicy(ctx context.Context) (sources.RefreshPolicy, error) {
	settings, err := p.workspace.workspace.Settings(ctx)
	if err != nil {
		return sources.RefreshPolicy{}, err
	}
	runtime, err := loadRuntimeSettings(ctx, p.workspace.workspace)
	if err != nil {
		return sources.RefreshPolicy{}, err
	}
	return sources.RefreshPolicy{IntervalMinutes: settings.RefreshMinutes, Disabled: runtime.AutoRefreshDisabled}, nil
}

// sourceFetchPort adapts the subscription adapter to the refresh fetch port.
type sourceFetchPort struct{ fetcher *sourceinput.Fetcher }

func (p sourceFetchPort) Fetch(ctx context.Context, key []byte, profile sources.RequestProfile, cache sources.Validators) sources.FetchResult {
	fetched := p.fetcher.Fetch(ctx, key,
		sourceinput.RequestProfile{URL: profile.URL, UserAgent: profile.UserAgent, Accept: profile.Accept, Authorization: profile.Authorization},
		sourceinput.Validators{Identity: cache.Identity, ETag: cache.ETag, LastModified: cache.LastModified, HasSnapshot: cache.HasSnapshot})
	return sources.FetchResult{
		Input:      fetched.Input,
		Validators: sources.Validators{Identity: fetched.Validators.Identity, ETag: fetched.Validators.ETag, LastModified: fetched.Validators.LastModified, HasSnapshot: fetched.Validators.HasSnapshot},
		Metadata: sources.ServiceMetadata{
			Upload: fetched.Metadata.Upload, Download: fetched.Metadata.Download,
			Total: fetched.Metadata.Total, Expires: fetched.Metadata.Expires,
		},
		Unchanged: fetched.Unchanged,
		Code:      fetched.Code,
	}
}

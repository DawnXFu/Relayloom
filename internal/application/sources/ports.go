package sources

import (
	"context"

	"relayloom/internal/domain/source"
)

// Ports are the persistence capabilities the source use cases consume. The
// Windows transport adapts the SQLite workspace; nothing here names SQLite,
// Wails or a subscription adapter.
type Ports interface {
	// Graph reconciliation reads.
	ReadSourceGraph(ctx context.Context, sourceID string) ([]byte, error)
	SourceEntries(ctx context.Context, sourceID string, urlOnly bool) ([]Entry, error)
	SourceRequestKey(ctx context.Context) ([]byte, error)
	ReadSourceInput(ctx context.Context, entryID string) ([]byte, error)
	// Import and refresh writes.
	SourceEntry(ctx context.Context, entryID string) (Entry, error)
	HasSourceEntry(ctx context.Context, entryID string) (bool, error)
	SourceName(ctx context.Context, sourceID string) (string, error)
	Epoch() uint64
	CommitImport(ctx context.Context, value ImportCommit) (int64, error)
	CommitRefresh(ctx context.Context, value RefreshCommit) (int64, error)
	RefreshPolicy(ctx context.Context) (RefreshPolicy, error)
}

// Fetcher performs one subscription request. The adapter keeps transport,
// parsing and conditional-request details; the use case decides what the result
// means for the stored entry.
type Fetcher interface {
	Fetch(ctx context.Context, key []byte, profile RequestProfile, cache Validators) FetchResult
}

// Effects are the host actions a committed change triggers. The use case decides
// when and how often each runs, so a commit never enqueues detection twice:
//
//   - Detection runs once per committed commit, while the workspace lock is held,
//     which is what the detection queue expects.
//   - Imported and ImportFailed record the import activity after the lock is
//     released, matching where the transport used to write it.
//   - Refreshed records the per-entry refresh activity while the lock is held.
//   - DefinitionChanged and RefreshChanged emit the two existing events.
//   - RefreshFailure records the warning a batch refresh leaves for one entry
//     that could not be refreshed; a direct RefreshEntry leaves that to the
//     transport, exactly as before.
type Effects interface {
	Detection(ctx context.Context, sourceID string, prior, next source.IdentityState)
	Imported(ctx context.Context, sourceID, name string, nodes int)
	ImportFailed(ctx context.Context, sourceID, name, code string)
	Refreshed(ctx context.Context, sourceID, name string, status RefreshState)
	DefinitionChanged(ctx context.Context, sourceID string, sequence int64)
	RefreshChanged(ctx context.Context, sourceID string, sequence int64)
	RefreshFailure(ctx context.Context, entryID, code string)
}

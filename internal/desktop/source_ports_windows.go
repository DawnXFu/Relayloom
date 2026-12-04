package desktop

import (
	"context"

	"relayloom/internal/application/sources"
	"relayloom/internal/infrastructure/sqlite"
)

// sourcePort adapts the sqlite workspace to the source use-case ports.
type sourcePort struct{ workspace *sqlite.Workspace }

func (p sourcePort) ReadSourceGraph(ctx context.Context, sourceID string) ([]byte, error) {
	return p.workspace.ReadSourceGraph(ctx, sourceID)
}

func (p sourcePort) SourceEntries(ctx context.Context, sourceID string) ([]sources.EntryRef, error) {
	rows, err := p.workspace.SourceEntries(ctx, sourceID, false)
	if err != nil {
		return nil, err
	}
	refs := make([]sources.EntryRef, len(rows))
	for i, row := range rows {
		refs[i] = sources.EntryRef{ID: row.ID}
	}
	return refs, nil
}

func (p sourcePort) SourceRequestKey(ctx context.Context) ([]byte, error) {
	return p.workspace.SourceRequestKey(ctx)
}

func (p sourcePort) ReadSourceInput(ctx context.Context, entryID string) ([]byte, error) {
	return p.workspace.ReadSourceInput(ctx, entryID)
}

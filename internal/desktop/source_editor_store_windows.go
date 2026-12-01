package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"relayloom/internal/domain/source"
	"relayloom/internal/infrastructure/sqlite"
)

// Manual nodes live in one dedicated source with exactly one entry. The entry
// text is the ordered URI list shown by the dual-pane editor, so batch import,
// replace and reorder are single atomic commits against that entry.
const manualCollectionName = "手动节点"

type editableSource struct {
	id      string
	entryID string
	input   storedSourceInput
	graph   source.Reconciliation
}

func (s *SourceService) readManualCollection(ctx context.Context) (editableSource, bool) {
	w := s.workspace.workspace
	id, err := w.ManualSourceID(ctx)
	if err != nil {
		return editableSource{}, false
	}
	if exists, err := w.HasProxySource(ctx, id); err != nil || !exists {
		return editableSource{}, false
	}
	entries, err := w.SourceEntries(ctx, id, false)
	if err != nil || len(entries) != 1 {
		return editableSource{}, false
	}
	input, err := s.savedEntry(ctx, entries[0].ID)
	if err != nil || !input.Manual {
		return editableSource{}, false
	}
	graph, err := s.readGraph(ctx, id)
	if err != nil {
		return editableSource{}, false
	}
	return editableSource{id: id, entryID: entries[0].ID, input: input, graph: graph}, true
}

// readEditableSource resolves a source whose single entry is an ordered URI
// list, so node operations can target any static text/file source in place.
// An empty sourceID keeps using the dedicated manual collection. Remote URL
// subscriptions are rejected: their nodes come from the remote document.
func (s *SourceService) readEditableSource(ctx context.Context, sourceID string) (editableSource, string) {
	if sourceID == "" {
		collection, ok := s.readManualCollection(ctx)
		if !ok {
			return editableSource{}, "NOT_FOUND"
		}
		return collection, ""
	}
	if !validUUID(sourceID) {
		return editableSource{}, "INVALID_INPUT"
	}
	w := s.workspace.workspace
	if exists, err := w.HasProxySource(ctx, sourceID); err != nil || !exists {
		return editableSource{}, "NOT_FOUND"
	}
	entries, err := w.SourceEntries(ctx, sourceID, false)
	if err != nil || len(entries) != 1 {
		return editableSource{}, "NOT_FOUND"
	}
	if entries[0].Kind == "url" {
		return editableSource{}, "REMOTE_SOURCE"
	}
	input, err := s.savedEntry(ctx, entries[0].ID)
	if err != nil {
		return editableSource{}, "SOURCE_READ_FAILED"
	}
	if input.Profile != nil {
		return editableSource{}, "REMOTE_SOURCE"
	}
	if input.Input.Format != "uri" {
		return editableSource{}, "NOT_URI_LIST"
	}
	graph, err := s.readGraph(ctx, sourceID)
	if err != nil {
		return editableSource{}, "SOURCE_READ_FAILED"
	}
	return editableSource{id: sourceID, entryID: entries[0].ID, input: input, graph: graph}, ""
}

// prepareEditableSource may create the dedicated manual source on first use.
func (s *SourceService) prepareEditableSource(ctx context.Context, sourceID string) (editableSource, string) {
	if sourceID != "" {
		return s.readEditableSource(ctx, sourceID)
	}
	collection, err := s.ensureManualCollection(ctx)
	if err != nil {
		return editableSource{}, "SOURCE_SAVE_FAILED"
	}
	return collection, ""
}

func editableSourceProblem[T any](code string) Result[T] {
	switch code {
	case "REMOTE_SOURCE":
		return problemKey[T]("INVALID_INPUT", "err.sourceeditorstore.invalidInput", nil)
	case "NOT_URI_LIST":
		return problemKey[T]("INVALID_INPUT", "err.sourceeditorstore.invalidInput2", nil)
	case "NOT_FOUND":
		return problemKey[T]("NOT_FOUND", "err.sourceeditorstore.notFound", nil)
	case "SOURCE_SAVE_FAILED":
		return problemKey[T]("SOURCE_SAVE_FAILED", "err.sourceeditorstore.sourceSaveFailed", nil)
	case "SOURCE_READ_FAILED":
		return problemKey[T]("SOURCE_READ_FAILED", "err.sourceeditorstore.sourceReadFailed", nil)
	default:
		return problemKey[T]("INVALID_INPUT", "err.sourceeditorstore.invalidInput3", nil)
	}
}

// ensureManualCollection returns the dedicated manual source, creating it with
// one empty entry on first use. The caller holds the workspace lock.
func (s *SourceService) ensureManualCollection(ctx context.Context) (editableSource, error) {
	if collection, ok := s.readManualCollection(ctx); ok {
		return collection, nil
	}
	w := s.workspace.workspace
	settings, err := w.Settings(ctx)
	if err != nil {
		return editableSource{}, err
	}
	sourceID, sourceErr := uuid.NewRandom()
	entryID, entryErr := uuid.NewRandom()
	if errors.Join(sourceErr, entryErr) != nil {
		return editableSource{}, errors.New("allocate manual source")
	}
	input := storedSourceInput{Input: source.Input{Format: "uri"}, Manual: true}
	payload, err := json.Marshal(input)
	if err != nil {
		return editableSource{}, err
	}
	defer clear(payload)
	graphBytes, reconciled, err := s.sourceGraph(ctx, sourceID.String(), entryID.String(), payload)
	if err != nil {
		return editableSource{}, err
	}
	_, err = w.CommitSourceInput(ctx, sqlite.SourceEntryImport{
		SourceID: sourceID.String(), EntryID: entryID.String(), Name: manualCollectionName, Kind: "text",
		Payload: payload, Revision: settings.Revision, Graph: graphBytes, Identity: reconciled.State, Manual: true,
	})
	if err != nil {
		return editableSource{}, err
	}
	return editableSource{id: sourceID.String(), entryID: entryID.String(), input: input, graph: reconciled}, nil
}

// commitManualInput writes one reconciled manual entry snapshot and returns the
// new revision and graph.
func (s *SourceService) commitManualInput(ctx context.Context, collection editableSource, next storedSourceInput, expected int64) (int64, source.Reconciliation, error) {
	payload, err := json.Marshal(next)
	if err != nil {
		return 0, source.Reconciliation{}, err
	}
	defer clear(payload)
	graphBytes, reconciled, err := s.sourceGraph(ctx, collection.id, collection.entryID, payload)
	if err != nil {
		return 0, source.Reconciliation{}, err
	}
	seq, err := s.workspace.workspace.CommitSourceRefresh(ctx, sqlite.SourceEntryImport{
		SourceID: collection.id, EntryID: collection.entryID, Payload: payload, Graph: graphBytes,
		Identity: reconciled.State, ExpectedRevision: expected,
	})
	if err != nil {
		return 0, source.Reconciliation{}, err
	}
	return seq, reconciled, nil
}

// Call after a snapshot is committed while the workspace lock is held.
func (s *SourceService) notifyEditedSource(ctx context.Context, sourceID string, seq int64, prior, next source.IdentityState) string {
	if s.workspace.autoDetection != nil {
		s.workspace.autoDetection(ctx, sourceID, sourceIdentityDelta{prior: prior, next: next})
	}
	revision := strconv.FormatInt(seq, 10)
	emitSourceDefinition(sourceID, revision)
	return revision
}

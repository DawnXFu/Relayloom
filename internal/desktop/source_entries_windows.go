package desktop

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/application/sources"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

type EntryUpdate struct {
	EntryID          string `json:"entryId"`
	URL              string `json:"url"`
	ExpectedRevision string `json:"expectedRevision"`
}

type EntryStatus struct {
	Revision string       `json:"revision"`
	Refresh  RefreshState `json:"refresh"`
}

type EntryRemovalPreview struct {
	Token        string          `json:"token"`
	MissingNodes int             `json:"missingNodes"`
	Dependents   []resources.Ref `json:"dependents"`
}

type EntryRemovalConfirmation struct {
	Token string `json:"token"`
}

type pendingEntryRemoval struct {
	token   string
	value   sqlite.SourceEntryImport
	expires time.Time
	manual  bool
}

func (s *SourceService) UpdateEntry(ctx context.Context, request EntryUpdate) Result[EntryStatus] {
	profile := sourceinput.RequestProfile{URL: strings.TrimSpace(request.URL)}
	revision, parseErr := strconv.ParseInt(request.ExpectedRevision, 10, 64)
	if !validUUID(request.EntryID) || parseErr != nil || revision < 0 ||
		request.ExpectedRevision != strconv.FormatInt(revision, 10) || !sourceinput.ValidRequestProfile(profile) {
		return problemKey[EntryStatus]("INVALID_INPUT", "err.sourceentries.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	entry, err := s.workspace.workspace.SourceEntry(ctx, request.EntryID)
	if err != nil || entry.Kind != "url" {
		return problemKey[EntryStatus]("NOT_FOUND", "err.sourceentries.notFound", nil)
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[EntryStatus]("WORKSPACE_UNAVAILABLE", "err.sourceentries.workspaceUnavailable", nil)
	}
	if settings.Revision != revision {
		result := problemKey[EntryStatus]("REVISION_CONFLICT", "err.sourceentries.revisionConflict", nil)
		result.Error.CurrentRevision = strconv.FormatInt(settings.Revision, 10)
		return result
	}
	value, err := s.savedEntry(ctx, entry.ID)
	if err != nil {
		return problemKey[EntryStatus]("SOURCE_READ_FAILED", "err.sourceentries.sourceReadFailed", nil)
	}
	value.Profile = &sources.RequestProfile{URL: profile.URL}
	value.Refresh = refreshStateTo(RefreshState{State: "pending", LastSuccess: value.Refresh.LastSuccess})
	payload, err := json.Marshal(value)
	if err != nil {
		return problemKey[EntryStatus]("INTERNAL_ERROR", "err.sourceentries.internalError", nil)
	}
	defer clear(payload)
	next, err := s.workspace.workspace.CommitSourceRefresh(ctx, sqlite.SourceEntryImport{
		SourceID: entry.SourceID, EntryID: entry.ID, Payload: payload,
	})
	if err != nil {
		return problemKey[EntryStatus]("SOURCE_SAVE_FAILED", "err.sourceentries.sourceSaveFailed", nil)
	}
	seq := strconv.FormatInt(next, 10)
	emitSourceDefinition(entry.SourceID, seq)
	return success(EntryStatus{Revision: seq, Refresh: refreshStateFrom(value.Refresh)})
}

func (s *SourceService) PreviewRemoveEntry(ctx context.Context, request EntryRequest) Result[EntryRemovalPreview] {
	if !validUUID(request.EntryID) {
		return problemKey[EntryRemovalPreview]("INVALID_INPUT", "err.sourceentries.entryIDInvalid", nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.previewEntryRemoval(ctx, request.EntryID, "", false)
}

func (s *SourceService) previewEntryRemoval(ctx context.Context, entryID, expectedRevision string, manual bool) Result[EntryRemovalPreview] {
	entry, err := s.workspace.workspace.SourceEntry(ctx, entryID)
	if err != nil {
		return problemKey[EntryRemovalPreview]("NOT_FOUND", "err.sourceentries.entryMissing", nil)
	}
	if !manual {
		if input, err := s.savedEntry(ctx, entryID); err == nil && input.Manual {
			return problemKey[EntryRemovalPreview]("INVALID_INPUT", "err.sourceentries.manualNodeEditRequired", nil)
		}
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[EntryRemovalPreview]("WORKSPACE_UNAVAILABLE", "err.sourceentries.workspaceUnavailable", nil)
	}
	if manual && expectedRevision != strconv.FormatInt(settings.Revision, 10) {
		return sourceRevisionConflict[EntryRemovalPreview](strconv.FormatInt(settings.Revision, 10))
	}
	graph, result, err := s.sourceGraph(ctx, entry.SourceID, entry.ID, nil)
	if err != nil {
		return problemKey[EntryRemovalPreview]("INTERNAL_ERROR", "err.sourceentries.removalImpactFailed", nil)
	}
	roots := []string{entry.ID}
	for _, node := range result.State.Nodes {
		if !node.Present {
			roots = append(roots, node.ID)
		}
	}
	for _, definition := range result.State.Definitions {
		if !definition.Present {
			roots = append(roots, definition.ID)
		}
	}
	configIDs, err := s.workspace.workspace.ReferencingConfigurations(ctx, roots...)
	if err != nil {
		return problemKey[EntryRemovalPreview]("SOURCE_READ_FAILED", "err.sourceentries.entryReferenceReadFailed", nil)
	}
	dependents := make([]resources.Ref, 0, len(configIDs))
	for _, id := range configIDs {
		dependents = append(dependents, resources.Ref{Kind: "configuration", ID: id})
	}
	token, err := uuid.NewRandom()
	if err != nil {
		return problemKey[EntryRemovalPreview]("INTERNAL_ERROR", "err.sourceentries.removalConfirmationFailed", nil)
	}
	if s.removal != nil {
		clear(s.removal.value.Graph)
	}
	s.removal = &pendingEntryRemoval{
		token: token.String(), expires: time.Now().Add(5 * time.Minute), manual: manual,
		value: sqlite.SourceEntryImport{
			SourceID: entry.SourceID, EntryID: entry.ID, Revision: settings.Revision, Graph: graph, Identity: result.State,
		},
	}
	return success(EntryRemovalPreview{Token: s.removal.token, MissingNodes: result.Removed, Dependents: dependents})
}

func (s *SourceService) RemoveEntry(ctx context.Context, confirmation EntryRemovalConfirmation) Result[ImportedSourceChange] {
	return s.confirmEntryRemoval(ctx, confirmation.Token, false)
}

func (s *SourceService) confirmEntryRemoval(ctx context.Context, token string, manual bool) Result[ImportedSourceChange] {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	if s.removal == nil || s.removal.token != token || s.removal.manual != manual {
		return problemKey[ImportedSourceChange]("CONFIRMATION_REQUIRED", "err.sourceentries.confirmationRequired", nil)
	}
	pending := s.removal
	s.removal = nil
	if !time.Now().Before(pending.expires) {
		return problemKey[ImportedSourceChange]("STALE_CONFIRMATION", "err.sourceentries.staleConfirmation", nil)
	}
	value := pending.value
	defer clear(value.Graph)
	seq, err := s.workspace.workspace.RemoveSourceEntry(ctx, value)
	if notFoundError(err) {
		return problemKey[ImportedSourceChange]("STALE_CONFIRMATION", "err.sourceentries.staleWorkspacePreview", nil)
	}
	if err != nil {
		return problemKey[ImportedSourceChange]("SOURCE_SAVE_FAILED", "err.sourceentries.entryRemoveFailed", nil)
	}
	revision := strconv.FormatInt(seq, 10)
	emitSourceDefinition(value.SourceID, revision)
	return success(ImportedSourceChange{SourceID: value.SourceID, EntryID: value.EntryID, ChangeSeq: revision})
}

func (s *SourceService) savedEntry(ctx context.Context, id string) (storedSourceInput, error) {
	var value storedSourceInput
	encoded, err := s.workspace.workspace.ReadSourceInput(ctx, id)
	if err != nil {
		return value, err
	}
	defer clear(encoded)
	err = json.Unmarshal(encoded, &value)
	return value, err
}

func emitSourceDefinition(id, seq string) {
	if app := application.Get(); app != nil {
		app.Event.Emit("definition.changed", ChangeEvent{
			Type: "definition.changed", Seq: seq, SubjectKind: "source", SubjectID: id, Revision: seq,
		})
	}
}

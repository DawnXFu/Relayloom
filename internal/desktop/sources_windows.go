package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/text/unicode/norm"

	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/application/sources"
	"relayloom/internal/domain/source"
	"relayloom/internal/infrastructure/sqlite"
	"relayloom/locales"
)

type ImportDraft struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Text        string `json:"text,omitempty"`
	URL         string `json:"url,omitempty"`
	InputHandle string `json:"inputHandle,omitempty"`
	// SourceID is kept only to reject legacy "append to source" requests with
	// a clear validation problem. Every import creates its own 1:1 source.
	SourceID string `json:"sourceId,omitempty"`
}

type PickedImportFile struct {
	Handle    string `json:"handle,omitempty"`
	Cancelled bool   `json:"cancelled"`
}

type ImportPreview struct {
	Token         string `json:"token,omitempty"`
	Format        string `json:"format"`
	CompleteCount int    `json:"completeCount"`
	IssueCount    int    `json:"issueCount"`
	OtherCount    int    `json:"otherCount"`
	Code          string `json:"code,omitempty"`
}

type ImportConfirmation struct {
	Token string `json:"token"`
}

type ImportedSourceChange struct {
	SourceID  string `json:"sourceId"`
	EntryID   string `json:"entryId"`
	ChangeSeq string `json:"changeSeq"`
}

type PageRequest struct {
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// sourceDisplayName resolves a source's user-facing name for activity logs.
// The caller holds workspace.mu: the lookup reads the workspace repository, so
// it must not interleave with a restore that replaces the database.
func (s *SourceService) sourceDisplayName(ctx context.Context, sourceID string) string {
	if sourceID == "" {
		return ""
	}
	source, err := s.workspace.workspace.ImportedSource(ctx, sourceID)
	if err != nil {
		return ""
	}
	return source.Name
}

type SourceSummary struct {
	Revision   string `json:"revision"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	EntryID    string `json:"entryId"`
	Kind       string `json:"kind"`
	ImportedAt string `json:"importedAt"`
	// Card-facing summary fields. They spare the list view a second request
	// per source card and reflect the last persisted snapshot only.
	Manual          bool   `json:"manual"`
	NodeCount       int    `json:"nodeCount"`
	Refresh         string `json:"refreshState"`
	RefreshCode     string `json:"refreshCode,omitempty"`
	LastSuccess     string `json:"lastSuccess,omitempty"`
	Added           int    `json:"added"`
	Removed         int    `json:"removed"`
	Changed         int    `json:"changed"`
	Conflicts       int    `json:"conflicts"`
	MetadataChanged bool   `json:"metadataChanged"`
	IssueCount      int    `json:"issueCount"`
	// EntryRevision is the revision UpdateEntry expects for this source card.
	EntryRevision string `json:"entryRevision,omitempty"`
}

type SourcePage struct {
	Items       []SourceSummary `json:"items"`
	NextCursor  string          `json:"nextCursor,omitempty"`
	SnapshotSeq string          `json:"snapshotSeq"`
}

type RawRecordRequest struct {
	EntryID string `json:"entryId"`
	After   int    `json:"after"`
	Limit   int    `json:"limit,omitempty"`
}

type RawRecordSummary struct {
	Index            int    `json:"index"`
	State            string `json:"state"`
	Code             string `json:"code,omitempty"`
	Protocol         string `json:"protocol,omitempty"`
	NodeID           string `json:"nodeId,omitempty"`
	DefinitionID     string `json:"definitionId,omitempty"`
	IdentityConflict bool   `json:"identityConflict,omitempty"`
}

type RawRecordPage struct {
	Items       []RawRecordSummary `json:"items"`
	Next        int                `json:"next,omitempty"`
	SnapshotSeq string             `json:"snapshotSeq"`
}

type storedSourceInput = sources.EntryState

// SourceService serves the source pages. Lock ownership is fixed:
//
//   - mu guards the pending removal and deletion tokens on this struct. No
//     SourceService field is guarded by the workspace lock.
//   - The import and refresh use case owns its pending import token and its
//     per-entry refresh guard; it takes workspace.mu through its lock port.
//   - workspace.mu guards workspace views and database sequences only. When a
//     method needs both, it takes mu first and workspace.mu second; nothing
//     takes mu while holding workspace.mu.
type SourceService struct {
	workspace      *WorkspaceService
	fetcher        *sourceinput.Fetcher
	useCase        *sources.Service
	files          *FileHandles
	preview        chan struct{}
	mu             sync.Mutex
	removal        *pendingEntryRemoval
	manualRemoval  *pendingManualRemoval
	sourceDeletion *pendingSourceDeletion
	stop           context.CancelFunc
	stopped        chan struct{}
}

func NewSourceService(workspace *WorkspaceService) *SourceService {
	return workspace.sources()
}

func newSourceService(workspace *WorkspaceService) *SourceService {
	fetcher := sourceinput.NewFetcher()
	service := &SourceService{
		workspace: workspace, fetcher: fetcher, files: &workspace.files, preview: make(chan struct{}, 1),
	}
	service.useCase = sources.NewService(sources.Dependencies{
		Ports:     sourcePort{workspace: workspace},
		Fetcher:   sourceFetchPort{fetcher: fetcher},
		Effects:   sourceEffects{service: service},
		Lock:      &workspace.mu,
		NewID:     allocateConfigurationID,
		Normalize: norm.NFC.String,
	})
	return service
}

func (s *SourceService) PickImportFile() Result[PickedImportFile] {
	path, err := application.Get().Dialog.OpenFile().CanChooseFiles(true).CanChooseDirectories(false).
		AddFilter(locales.T("dialog.importSource", nil), "*.yaml;*.yml;*.json;*.txt").PromptForSingleSelection()
	if err != nil {
		return problemKey[PickedImportFile]("FILE_DIALOG_FAILED", "err.sources.fileDialogFailed", nil)
	}
	if path == "" {
		return success(PickedImportFile{Cancelled: true})
	}
	handle, err := s.files.AddSelection(path, "source-import")
	if err != nil {
		return problemKey[PickedImportFile]("FILE_INPUT_INVALID", "err.sources.fileInputInvalid", nil)
	}
	return success(PickedImportFile{Handle: handle})
}

func (s *SourceService) PreviewImport(ctx context.Context, draft ImportDraft) Result[ImportPreview] {
	// A source is exactly one entry (0030). Combining multiple sources is a
	// proxy-group concern, so appending to an existing source is rejected
	// instead of silently creating a second entry.
	if draft.SourceID != "" {
		return problemKey[ImportPreview]("INVALID_INPUT", "err.sources.invalidInput", nil)
	}
	name := strings.TrimSpace(draft.Name)
	if !validSourceName(name) {
		return problemKey[ImportPreview]("INVALID_INPUT", "err.sources.sourceNameInvalid", nil)
	}
	if !validImportDraft(draft) {
		return problemKey[ImportPreview]("INVALID_INPUT", "err.sources.inputRequired", nil)
	}
	select {
	case s.preview <- struct{}{}:
		defer func() { <-s.preview }()
	default:
		return problemKey[ImportPreview]("SOURCE_BUSY", "err.sources.sourceBusy", nil)
	}
	s.useCase.ResetPending()

	settings, key, err := s.importContext(ctx, draft.Kind == "url")
	if err != nil {
		return problemKey[ImportPreview]("WORKSPACE_UNAVAILABLE", "err.sources.workspaceUnavailable", nil)
	}
	defer clear(key)
	state := sources.EntryState{}
	switch draft.Kind {
	case "text":
		state.Input = sourceinput.Parse([]byte(draft.Text))
	case "file":
		input, err := s.files.Consume(draft.InputHandle, "source-import")
		if err != nil {
			return problemKey[ImportPreview]("FILE_HANDLE_INVALID", "err.sources.fileHandleInvalid", nil)
		}
		defer clear(input)
		state.Input = sourceinput.Parse(input)
	case "url":
		profile := sourceinput.RequestProfile{URL: strings.TrimSpace(draft.URL)}
		fetched := s.fetcher.Fetch(ctx, key, profile, sourceinput.Validators{})
		state = sources.EntryState{
			Input:   fetched.Input,
			Profile: &sources.RequestProfile{URL: profile.URL},
			Validators: sources.Validators{
				Identity: fetched.Validators.Identity, ETag: fetched.Validators.ETag,
				LastModified: fetched.Validators.LastModified, HasSnapshot: fetched.Validators.HasSnapshot,
			},
			Metadata: sources.ServiceMetadata{
				Upload: fetched.Metadata.Upload, Download: fetched.Metadata.Download,
				Total: fetched.Metadata.Total, Expires: fetched.Metadata.Expires,
			},
		}
		if fetched.Code != "" {
			state.Input.Code = fetched.Code
		}
	}
	preview, err := s.useCase.PreviewImport(ctx, sources.PreviewRequest{
		Name: name, Kind: draft.Kind, Revision: settings.Revision, State: state,
	})
	if err != nil {
		return previewProblem[ImportPreview](err)
	}
	return success(ImportPreview{
		Token: preview.Token, Format: preview.Format, CompleteCount: preview.CompleteCount,
		IssueCount: preview.IssueCount, OtherCount: preview.OtherCount, Code: preview.Code,
	})
}

func previewProblem[T any](err error) Result[T] {
	if errors.Is(err, sources.ErrPreviewSaveFailed) {
		return problemKey[T]("INTERNAL_ERROR", "err.sources.importPreviewSaveFailed", nil)
	}
	return problemKey[T]("INTERNAL_ERROR", "err.sources.internalError", nil)
}

func validImportDraft(draft ImportDraft) bool {
	switch draft.Kind {
	case "text":
		return draft.Text != "" && len(draft.Text) <= sourceinput.MaxInputBytes && draft.URL == "" && draft.InputHandle == ""
	case "file":
		return validUUID(draft.InputHandle) && draft.Text == "" && draft.URL == ""
	case "url":
		return draft.URL != "" && len(draft.URL) <= 8192 && draft.Text == "" && draft.InputHandle == ""
	default:
		return false
	}
}

func validUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id.String() == value
}

func (s *SourceService) importContext(ctx context.Context, withKey bool) (sqlite.Settings, []byte, error) {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	settings, err := s.workspace.workspace.Settings(ctx)
	if !withKey || err != nil {
		return settings, nil, err
	}
	key, err := s.workspace.workspace.SourceRequestKey(ctx)
	return settings, key, err
}

func (s *SourceService) CommitImport(ctx context.Context, confirm ImportConfirmation) Result[ImportedSourceChange] {
	receipt, err := s.useCase.CommitImport(ctx, confirm.Token)
	if err != nil {
		switch {
		case errors.Is(err, sources.ErrLastImportVerifyFailed):
			return problemKey[ImportedSourceChange]("WORKSPACE_UNAVAILABLE", "err.sources.lastImportVerifyFailed", nil)
		case errors.Is(err, sources.ErrStaleWorkspacePreview):
			return problemKey[ImportedSourceChange]("STALE_CONFIRMATION", "err.sources.staleWorkspacePreview", nil)
		case errors.Is(err, sources.ErrStaleConfirmation):
			return problemKey[ImportedSourceChange]("STALE_CONFIRMATION", "err.sources.staleConfirmation", nil)
		default:
			return problemKey[ImportedSourceChange]("IMPORT_FAILED", "err.sources.importFailed", nil)
		}
	}
	return success(ImportedSourceChange{
		SourceID: receipt.SourceID, EntryID: receipt.EntryID, ChangeSeq: strconv.FormatInt(receipt.Sequence, 10),
	})
}

func (s *SourceService) List(ctx context.Context, page PageRequest) Result[SourcePage] {
	limit := pageLimit(page.Limit)
	if limit == 0 || (page.Cursor != "" && !validUUID(page.Cursor)) {
		return problemKey[SourcePage]("INVALID_INPUT", "err.sources.scopeInvalid", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	rows, err := s.workspace.workspace.ImportedSources(ctx, page.Cursor, limit+1)
	if err != nil {
		return problemKey[SourcePage]("SOURCE_READ_FAILED", "err.sources.sourceReadFailed", nil)
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[SourcePage]("WORKSPACE_UNAVAILABLE", "err.sources.workspaceUnavailable", nil)
	}
	result := SourcePage{Items: make([]SourceSummary, 0), SnapshotSeq: strconv.FormatInt(settings.Revision, 10)}
	if len(rows) > limit {
		rows = rows[:limit]
		result.NextCursor = rows[len(rows)-1].ID
	}
	for _, row := range rows {
		result.Items = append(result.Items, s.sourceSummary(ctx, row, result.SnapshotSeq))
	}
	return success(result)
}

// sourceSummary builds the card-facing view of one source. Callers hold the
// workspace lock so the payload and graph reads see one consistent snapshot.
func (s *SourceService) sourceSummary(ctx context.Context, row sqlite.ImportedSource, snapshot string) SourceSummary {
	summary := SourceSummary{
		ID: row.ID, Name: row.Name, EntryID: row.EntryID, Kind: row.Kind, ImportedAt: row.ImportedAt, Revision: snapshot,
		Refresh: "static",
	}
	if row.EntryID == "" {
		return summary
	}
	if saved, err := s.savedEntry(ctx, row.EntryID); err == nil {
		summary.Manual = saved.Manual
		summary.IssueCount = issueCount(saved.Input)
		if saved.Profile != nil {
			summary.Refresh = saved.Refresh.State
			if summary.Refresh == "" {
				summary.Refresh = "pending"
			}
			summary.RefreshCode = saved.Refresh.Code
			summary.LastSuccess = saved.Refresh.LastSuccess
			summary.Added, summary.Removed = saved.Refresh.Added, saved.Refresh.Removed
			summary.Changed, summary.Conflicts = saved.Refresh.Changed, saved.Refresh.Conflicts
			summary.MetadataChanged = saved.Refresh.MetadataChanged
		}
		summary.EntryRevision = snapshot
	}
	if graph, err := s.readGraph(ctx, row.ID); err == nil {
		for _, node := range graph.State.Nodes {
			if node.Present {
				summary.NodeCount++
			}
		}
	}
	return summary
}

func issueCount(input source.Input) int {
	count := 0
	for _, record := range input.Records {
		if record.State != source.Complete && record.State != source.NonNode {
			count++
		}
	}
	return count
}

func (s *SourceService) ListRawRecords(ctx context.Context, query RawRecordRequest) Result[RawRecordPage] {
	limit := pageLimit(query.Limit)
	if !validUUID(query.EntryID) || query.After < 0 || limit == 0 {
		return problemKey[RawRecordPage]("INVALID_INPUT", "err.sources.scopeInvalid", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	encoded, err := s.workspace.workspace.ReadSourceInput(ctx, query.EntryID)
	if notFoundError(err) {
		return problemKey[RawRecordPage]("NOT_FOUND", "err.sources.notFound", nil)
	}
	if err != nil {
		return problemKey[RawRecordPage]("SOURCE_READ_FAILED", "err.sources.entryRecordReadFailed", nil)
	}
	defer clear(encoded)
	var saved storedSourceInput
	if json.Unmarshal(encoded, &saved) != nil {
		return problemKey[RawRecordPage]("SOURCE_READ_FAILED", "err.sources.entryRecordReadFailed", nil)
	}
	ref, err := s.workspace.workspace.SourceEntry(ctx, query.EntryID)
	if err != nil {
		return problemKey[RawRecordPage]("SOURCE_READ_FAILED", "err.sources.entryReadFailed", nil)
	}
	graph, err := s.readGraph(ctx, ref.SourceID)
	if err != nil {
		return problemKey[RawRecordPage]("SOURCE_READ_FAILED", "err.sources.entryNodeRelationshipReadFailed", nil)
	}
	links := make(map[int]source.ObservationLink)
	for _, link := range graph.Links {
		if link.EntryID == query.EntryID {
			links[link.Index] = link
		}
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[RawRecordPage]("WORKSPACE_UNAVAILABLE", "err.sources.workspaceUnavailable", nil)
	}
	result := RawRecordPage{Items: make([]RawRecordSummary, 0), SnapshotSeq: strconv.FormatInt(settings.Revision, 10)}
	for _, row := range saved.Input.Records {
		if row.Index <= query.After {
			continue
		}
		if len(result.Items) == limit {
			result.Next = result.Items[limit-1].Index
			break
		}
		link := links[row.Index]
		item := RawRecordSummary{Index: row.Index, State: string(row.State), Code: row.Code,
			NodeID: link.NodeID, DefinitionID: link.DefinitionID, IdentityConflict: link.Conflict}
		if row.Connection != nil {
			item.Protocol = row.Connection.Protocol
		}
		result.Items = append(result.Items, item)
	}
	return success(result)
}

func pageLimit(limit int) int {
	if limit == 0 {
		return 50
	}
	if limit < 0 || limit > 200 {
		return 0
	}
	return limit
}

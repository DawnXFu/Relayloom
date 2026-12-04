package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/adapters/sourceinput"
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
// Callers must not hold activity.mu; workspace.mu may be held.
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

type storedSourceInput struct {
	Input      source.Input
	Profile    *sourceinput.RequestProfile
	Validators sourceinput.Validators
	Metadata   sourceinput.ServiceMetadata
	Refresh    RefreshState
	Manual     bool
}

type pendingImport struct {
	token   string
	value   sqlite.SourceEntryImport
	expires time.Time
}

// SourceService serves the source pages. Lock ownership is fixed:
//
//   - mu guards every field of this struct (pending tokens, the last committed
//     change, pending removals and deletions). No SourceService field is
//     guarded by the workspace lock.
//   - refreshMu guards refreshing and is never held with mu.
//   - workspace.mu guards workspace views and database sequences only. When a
//     method needs both, it takes mu first and workspace.mu second; nothing
//     takes mu while holding workspace.mu.
type SourceService struct {
	workspace      *WorkspaceService
	fetcher        *sourceinput.Fetcher
	files          *FileHandles
	preview        chan struct{}
	mu             sync.Mutex
	pending        *pendingImport
	removal        *pendingEntryRemoval
	manualRemoval  *pendingManualRemoval
	sourceDeletion *pendingSourceDeletion
	lastToken      string
	last           ImportedSourceChange
	refreshMu      sync.Mutex
	refreshing     map[string]bool
	refreshSlots   chan struct{}
	stop           context.CancelFunc
	stopped        chan struct{}
}

func NewSourceService(workspace *WorkspaceService) *SourceService {
	return workspace.sources()
}

func newSourceService(workspace *WorkspaceService) *SourceService {
	return &SourceService{
		workspace: workspace, fetcher: sourceinput.NewFetcher(), files: &workspace.files, preview: make(chan struct{}, 1),
		refreshing: make(map[string]bool), refreshSlots: make(chan struct{}, 4),
	}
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
	s.mu.Lock()
	s.clearImport()
	s.mu.Unlock()

	settings, key, err := s.importContext(ctx, draft.Kind == "url")
	if err != nil {
		return problemKey[ImportPreview]("WORKSPACE_UNAVAILABLE", "err.sources.workspaceUnavailable", nil)
	}
	defer clear(key)
	var value storedSourceInput
	switch draft.Kind {
	case "text":
		value.Input = sourceinput.Parse([]byte(draft.Text))
	case "file":
		input, err := s.files.Consume(draft.InputHandle, "source-import")
		if err != nil {
			return problemKey[ImportPreview]("FILE_HANDLE_INVALID", "err.sources.fileHandleInvalid", nil)
		}
		defer clear(input)
		value.Input = sourceinput.Parse(input)
	case "url":
		profile := sourceinput.RequestProfile{URL: strings.TrimSpace(draft.URL)}
		fetched := s.fetcher.Fetch(ctx, key, profile, sourceinput.Validators{})
		value = storedSourceInput{Input: fetched.Input, Profile: &profile, Validators: fetched.Validators, Metadata: fetched.Metadata}
		if fetched.Code != "" {
			value.Input.Code = fetched.Code
		}
	}
	preview := summarizeImport(value.Input)
	if !value.Input.Usable {
		return success(preview)
	}
	if value.Profile != nil {
		now := time.Now().UTC().Format(time.RFC3339Nano)
		value.Refresh = RefreshState{State: "updated", LastAttempt: now, LastSuccess: now}
	}
	token, tokenErr := uuid.NewRandom()
	sourceID, sourceErr := uuid.NewRandom()
	entryID, entryErr := uuid.NewRandom()
	if errors.Join(tokenErr, sourceErr, entryErr) != nil {
		return problemKey[ImportPreview]("INTERNAL_ERROR", "err.sources.internalError", nil)
	}
	payload, err := json.Marshal(value)
	if err != nil {
		return problemKey[ImportPreview]("INTERNAL_ERROR", "err.sources.importPreviewSaveFailed", nil)
	}
	preview.Token = token.String()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = &pendingImport{token: preview.Token, expires: time.Now().Add(5 * time.Minute), value: sqlite.SourceEntryImport{
		SourceID: sourceID.String(), EntryID: entryID.String(), Name: name, Kind: draft.Kind,
		Payload: payload, Revision: settings.Revision,
	}}
	return success(preview)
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

func summarizeImport(input source.Input) ImportPreview {
	result := ImportPreview{Format: input.Format, Code: input.Code}
	for _, record := range input.Records {
		switch record.State {
		case source.Complete:
			result.CompleteCount++
		case source.NonNode:
			result.OtherCount++
		default:
			result.IssueCount++
		}
	}
	return result
}

func (s *SourceService) CommitImport(ctx context.Context, confirm ImportConfirmation) Result[ImportedSourceChange] {
	s.mu.Lock()
	defer s.mu.Unlock()
	if confirm.Token != "" && confirm.Token == s.lastToken {
		s.workspace.mu.Lock()
		exists, err := s.workspace.workspace.HasSourceEntry(ctx, s.last.EntryID)
		s.workspace.mu.Unlock()
		if err != nil {
			return problemKey[ImportedSourceChange]("WORKSPACE_UNAVAILABLE", "err.sources.lastImportVerifyFailed", nil)
		}
		if exists {
			return success(s.last)
		}
	}
	if s.pending == nil || s.pending.token != confirm.Token || !time.Now().Before(s.pending.expires) {
		return problemKey[ImportedSourceChange]("STALE_CONFIRMATION", "err.sources.staleConfirmation", nil)
	}
	value := s.pending.value
	s.workspace.mu.Lock()
	var revision int64
	var related source.Reconciliation
	var err error
	value.Graph, related, err = s.sourceGraph(ctx, value.SourceID, value.EntryID, value.Payload)
	if err == nil {
		value.Identity = related.State
		revision, err = s.workspace.workspace.CommitSourceInput(ctx, value)
		if err == nil {
			s.workspace.background.EnqueueDetection(ctx, value.SourceID, sourceIdentityDelta{next: related.State})
		}
	}
	s.workspace.mu.Unlock()
	if conflictError(err) {
		s.clearImport()
		return problemKey[ImportedSourceChange]("STALE_CONFIRMATION", "err.sources.staleWorkspacePreview", nil)
	}
	if err != nil {
		s.workspace.upsertActivity(ActivityLogEntry{Time: timestamp(), Level: "error", Category: "source",
			Title: locales.T("activity.source.importFailed", nil), TitleKey: "activity.source.importFailed",
			Detail: activityDetail("IMPORT_FAILED"), Code: "IMPORT_FAILED",
			SubjectID: value.SourceID, Subject: value.Name})
		return problemKey[ImportedSourceChange]("IMPORT_FAILED", "err.sources.importFailed", nil)
	}
	seq := strconv.FormatInt(revision, 10)
	s.lastToken = confirm.Token
	s.last = ImportedSourceChange{SourceID: value.SourceID, EntryID: value.EntryID, ChangeSeq: seq}
	nodes := 0
	for _, definition := range related.State.Definitions {
		if definition.Present {
			nodes++
		}
	}
	imported := activityEntry("info", "source", "activity.source.imported", "activity.source.importedDetail",
		map[string]string{"count": strconv.Itoa(nodes)})
	imported.SubjectID, imported.Subject = value.SourceID, value.Name
	s.workspace.upsertActivity(imported)
	s.clearImport()
	emitSourceDefinition(value.SourceID, seq)
	return success(s.last)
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

func (s *SourceService) clearImport() {
	if s.pending != nil {
		clear(s.pending.value.Payload)
		s.pending = nil
	}
}

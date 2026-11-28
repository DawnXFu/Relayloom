package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/domain/source"
	"relayloom/internal/infrastructure/sqlite"
)

type ImportDraft struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Text        string `json:"text,omitempty"`
	URL         string `json:"url,omitempty"`
	InputHandle string `json:"inputHandle,omitempty"`
	SourceID    string `json:"sourceId,omitempty"`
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

type SourceSummary struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	EntryID    string `json:"entryId"`
	Kind       string `json:"kind"`
	ImportedAt string `json:"importedAt"`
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

type SourceService struct {
	workspace    *WorkspaceService
	fetcher      *sourceinput.Fetcher
	files        FileHandles
	preview      chan struct{}
	mu           sync.Mutex
	pending      *pendingImport
	removal      *pendingEntryRemoval
	lastToken    string
	last         ImportedSourceChange
	refreshMu    sync.Mutex
	refreshing   map[string]bool
	refreshSlots chan struct{}
	stop         context.CancelFunc
	stopped      chan struct{}
}

func NewSourceService(workspace *WorkspaceService) *SourceService {
	return &SourceService{
		workspace: workspace, fetcher: sourceinput.NewFetcher(), preview: make(chan struct{}, 1),
		refreshing: make(map[string]bool), refreshSlots: make(chan struct{}, 4),
	}
}

func (s *SourceService) PickImportFile() Result[PickedImportFile] {
	path, err := application.Get().Dialog.OpenFile().CanChooseFiles(true).CanChooseDirectories(false).
		AddFilter("代理配置与订阅", "*.yaml;*.yml;*.json;*.txt").PromptForSingleSelection()
	if err != nil {
		return problem[PickedImportFile]("FILE_DIALOG_FAILED", "无法选择导入文件。")
	}
	if path == "" {
		return success(PickedImportFile{Cancelled: true})
	}
	handle, err := s.files.AddSelection(path, "source-import")
	if err != nil {
		return problem[PickedImportFile]("FILE_INPUT_INVALID", "无法读取文件，或文件超过 8 MiB。")
	}
	return success(PickedImportFile{Handle: handle})
}

func (s *SourceService) PreviewImport(ctx context.Context, draft ImportDraft) Result[ImportPreview] {
	name := strings.TrimSpace(draft.Name)
	if draft.SourceID == "" && (name == "" || len(name) > 160 || strings.Contains(name, "://") || strings.ContainsFunc(name, unicode.IsControl)) {
		return problem[ImportPreview]("INVALID_INPUT", "请填写有效的来源名称。")
	}
	if draft.SourceID != "" && !validUUID(draft.SourceID) {
		return problem[ImportPreview]("INVALID_INPUT", "来源标识无效。")
	}
	if !validImportDraft(draft) {
		return problem[ImportPreview]("INVALID_INPUT", "请提供一种有效的输入。")
	}
	if draft.SourceID != "" {
		s.workspace.mu.Lock()
		exists, err := s.workspace.workspace.HasProxySource(ctx, draft.SourceID)
		s.workspace.mu.Unlock()
		if err != nil || !exists {
			return problem[ImportPreview]("NOT_FOUND", "找不到要追加入口的来源。")
		}
	}
	select {
	case s.preview <- struct{}{}:
		defer func() { <-s.preview }()
	default:
		return problem[ImportPreview]("SOURCE_BUSY", "已有导入预览在进行。")
	}
	s.mu.Lock()
	s.clearImport()
	s.mu.Unlock()

	settings, key, err := s.importContext(ctx, draft.Kind == "url")
	if err != nil {
		return problem[ImportPreview]("WORKSPACE_UNAVAILABLE", "无法读取当前工作区。")
	}
	defer clear(key)
	var value storedSourceInput
	switch draft.Kind {
	case "text":
		value.Input = sourceinput.Parse([]byte(draft.Text))
	case "file":
		input, err := s.files.Consume(draft.InputHandle, "source-import")
		if err != nil {
			return problem[ImportPreview]("FILE_HANDLE_INVALID", "文件选择已失效，请重新选择。")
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
		return problem[ImportPreview]("INTERNAL_ERROR", "无法建立导入预览。")
	}
	if draft.SourceID != "" {
		sourceID = uuid.MustParse(draft.SourceID)
	}
	payload, err := json.Marshal(value)
	if err != nil {
		return problem[ImportPreview]("INTERNAL_ERROR", "无法保存导入预览。")
	}
	preview.Token = token.String()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = &pendingImport{token: preview.Token, expires: time.Now().Add(5 * time.Minute), value: sqlite.SourceEntryImport{
		SourceID: sourceID.String(), EntryID: entryID.String(), Name: name, Kind: draft.Kind,
		Payload: payload, Revision: settings.Revision, ExistingSource: draft.SourceID != "",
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
			return problem[ImportedSourceChange]("WORKSPACE_UNAVAILABLE", "无法核对上一次导入结果。")
		}
		if exists {
			return success(s.last)
		}
	}
	if s.pending == nil || s.pending.token != confirm.Token || !time.Now().Before(s.pending.expires) {
		return problem[ImportedSourceChange]("STALE_CONFIRMATION", "导入预览已失效，请重新预览。")
	}
	value := s.pending.value
	s.workspace.mu.Lock()
	prior, err := s.readGraph(ctx, value.SourceID)
	if err == nil && value.ExistingSource && len(prior.Links) > 0 {
		var first storedSourceInput
		first, err = s.savedEntry(ctx, prior.Links[0].EntryID)
		if err == nil && first.Manual {
			s.workspace.mu.Unlock()
			s.clearImport()
			return problem[ImportedSourceChange]("INVALID_INPUT", "自建连接请通过节点编辑操作修改。")
		}
	}
	var revision int64
	if err == nil {
		var related source.Reconciliation
		value.Graph, related, err = s.sourceGraph(ctx, value.SourceID, value.EntryID, value.Payload)
		if err == nil {
			value.Identity = related.State
			revision, err = s.workspace.workspace.CommitSourceInput(ctx, value)
			if err == nil && s.workspace.autoDetection != nil {
				s.workspace.autoDetection(ctx, value.SourceID, sourceIdentityDelta{prior.State, related.State})
			}
		}
	}
	s.workspace.mu.Unlock()
	if errors.Is(err, sqlite.ErrRevisionConflict) {
		s.clearImport()
		return problem[ImportedSourceChange]("STALE_CONFIRMATION", "工作区已更新，请重新预览。")
	}
	if err != nil {
		return problem[ImportedSourceChange]("IMPORT_FAILED", "无法保存来源。")
	}
	seq := strconv.FormatInt(revision, 10)
	s.lastToken = confirm.Token
	s.last = ImportedSourceChange{SourceID: value.SourceID, EntryID: value.EntryID, ChangeSeq: seq}
	s.clearImport()
	emitSourceDefinition(value.SourceID, seq)
	return success(s.last)
}

func (s *SourceService) List(ctx context.Context, page PageRequest) Result[SourcePage] {
	limit := pageLimit(page.Limit)
	if limit == 0 || (page.Cursor != "" && !validUUID(page.Cursor)) {
		return problem[SourcePage]("INVALID_INPUT", "读取范围无效。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	rows, err := s.workspace.workspace.ImportedSources(ctx, page.Cursor, limit+1)
	if err != nil {
		return problem[SourcePage]("SOURCE_READ_FAILED", "无法读取来源。")
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problem[SourcePage]("WORKSPACE_UNAVAILABLE", "无法读取当前工作区。")
	}
	result := SourcePage{Items: make([]SourceSummary, 0), SnapshotSeq: strconv.FormatInt(settings.Revision, 10)}
	if len(rows) > limit {
		rows = rows[:limit]
		result.NextCursor = rows[len(rows)-1].EntryID
		if result.NextCursor == "" {
			result.NextCursor = rows[len(rows)-1].ID
		}
	}
	for _, row := range rows {
		result.Items = append(result.Items, SourceSummary{
			ID: row.ID, Name: row.Name, EntryID: row.EntryID, Kind: row.Kind, ImportedAt: row.ImportedAt,
		})
	}
	return success(result)
}

func (s *SourceService) ListRawRecords(ctx context.Context, query RawRecordRequest) Result[RawRecordPage] {
	limit := pageLimit(query.Limit)
	if !validUUID(query.EntryID) || query.After < 0 || limit == 0 {
		return problem[RawRecordPage]("INVALID_INPUT", "读取范围无效。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	encoded, err := s.workspace.workspace.ReadSourceInput(ctx, query.EntryID)
	if errors.Is(err, sql.ErrNoRows) {
		return problem[RawRecordPage]("NOT_FOUND", "找不到入口。")
	}
	if err != nil {
		return problem[RawRecordPage]("SOURCE_READ_FAILED", "无法读取入口记录。")
	}
	defer clear(encoded)
	var saved storedSourceInput
	if json.Unmarshal(encoded, &saved) != nil {
		return problem[RawRecordPage]("SOURCE_READ_FAILED", "无法读取入口记录。")
	}
	ref, err := s.workspace.workspace.SourceEntry(ctx, query.EntryID)
	if err != nil {
		return problem[RawRecordPage]("SOURCE_READ_FAILED", "无法读取入口。")
	}
	graph, err := s.readGraph(ctx, ref.SourceID)
	if err != nil {
		return problem[RawRecordPage]("SOURCE_READ_FAILED", "无法读取入口节点关系。")
	}
	links := make(map[int]source.ObservationLink)
	for _, link := range graph.Links {
		if link.EntryID == query.EntryID {
			links[link.Index] = link
		}
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problem[RawRecordPage]("WORKSPACE_UNAVAILABLE", "无法读取当前工作区。")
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

package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/adapters/sourceinput"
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
	Token        string `json:"token"`
	MissingNodes int    `json:"missingNodes"`
}

type EntryRemovalConfirmation struct {
	Token string `json:"token"`
}

type pendingEntryRemoval struct {
	token   string
	value   sqlite.SourceEntryImport
	expires time.Time
}

func (s *SourceService) GetEntry(ctx context.Context, request EntryRequest) Result[EntryStatus] {
	if !validUUID(request.EntryID) {
		return problem[EntryStatus]("INVALID_INPUT", "入口标识无效。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	input, err := s.savedEntry(ctx, request.EntryID)
	if errors.Is(err, sql.ErrNoRows) {
		return problem[EntryStatus]("NOT_FOUND", "找不到入口。")
	}
	if err != nil {
		return problem[EntryStatus]("SOURCE_READ_FAILED", "无法读取入口。")
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problem[EntryStatus]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	status := input.Refresh
	if input.Profile == nil {
		status.State = "static"
	}
	return success(EntryStatus{Revision: strconv.FormatInt(settings.Revision, 10), Refresh: status})
}

func (s *SourceService) UpdateEntry(ctx context.Context, request EntryUpdate) Result[EntryStatus] {
	profile := sourceinput.RequestProfile{URL: strings.TrimSpace(request.URL)}
	revision, parseErr := strconv.ParseInt(request.ExpectedRevision, 10, 64)
	if !validUUID(request.EntryID) || parseErr != nil || revision < 0 ||
		request.ExpectedRevision != strconv.FormatInt(revision, 10) || !sourceinput.ValidRequestProfile(profile) {
		return problem[EntryStatus]("INVALID_INPUT", "请填写有效的订阅地址。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	entry, err := s.workspace.workspace.SourceEntry(ctx, request.EntryID)
	if err != nil || entry.Kind != "url" {
		return problem[EntryStatus]("NOT_FOUND", "找不到可编辑的订阅入口。")
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problem[EntryStatus]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	if settings.Revision != revision {
		result := problem[EntryStatus]("REVISION_CONFLICT", "入口已更新，请重新读取。")
		result.Error.CurrentRevision = strconv.FormatInt(settings.Revision, 10)
		return result
	}
	value, err := s.savedEntry(ctx, entry.ID)
	if err != nil {
		return problem[EntryStatus]("SOURCE_READ_FAILED", "无法读取入口。")
	}
	value.Profile = &profile
	value.Refresh = RefreshState{State: "pending", LastSuccess: value.Refresh.LastSuccess}
	payload, err := json.Marshal(value)
	if err != nil {
		return problem[EntryStatus]("INTERNAL_ERROR", "无法保存入口。")
	}
	defer clear(payload)
	next, err := s.workspace.workspace.CommitSourceRefresh(ctx, sqlite.SourceEntryImport{
		SourceID: entry.SourceID, EntryID: entry.ID, Payload: payload,
	})
	if err != nil {
		return problem[EntryStatus]("SOURCE_SAVE_FAILED", "无法保存入口。")
	}
	seq := strconv.FormatInt(next, 10)
	emitSourceDefinition(entry.SourceID, seq)
	return success(EntryStatus{Revision: seq, Refresh: value.Refresh})
}

func (s *SourceService) PreviewRemoveEntry(ctx context.Context, request EntryRequest) Result[EntryRemovalPreview] {
	if !validUUID(request.EntryID) {
		return problem[EntryRemovalPreview]("INVALID_INPUT", "入口标识无效。")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	entry, err := s.workspace.workspace.SourceEntry(ctx, request.EntryID)
	if err != nil {
		return problem[EntryRemovalPreview]("NOT_FOUND", "找不到入口。")
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problem[EntryRemovalPreview]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	graph, result, err := s.sourceGraph(ctx, entry.SourceID, entry.ID, nil)
	if err != nil {
		return problem[EntryRemovalPreview]("INTERNAL_ERROR", "无法计算移除影响。")
	}
	token, err := uuid.NewRandom()
	if err != nil {
		return problem[EntryRemovalPreview]("INTERNAL_ERROR", "无法生成移除确认。")
	}
	s.removal = &pendingEntryRemoval{
		token: token.String(), expires: time.Now().Add(5 * time.Minute),
		value: sqlite.SourceEntryImport{
			SourceID: entry.SourceID, EntryID: entry.ID, Revision: settings.Revision, Graph: graph, Identity: result.State,
		},
	}
	return success(EntryRemovalPreview{Token: s.removal.token, MissingNodes: result.Removed})
}

func (s *SourceService) RemoveEntry(ctx context.Context, confirmation EntryRemovalConfirmation) Result[ImportedSourceChange] {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.removal == nil || s.removal.token != confirmation.Token || !time.Now().Before(s.removal.expires) {
		return problem[ImportedSourceChange]("CONFIRMATION_REQUIRED", "请重新预览移除影响。")
	}
	value := s.removal.value
	s.removal = nil
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	seq, err := s.workspace.workspace.RemoveSourceEntry(ctx, value)
	if errors.Is(err, sql.ErrNoRows) {
		return problem[ImportedSourceChange]("STALE_CONFIRMATION", "工作区已更新，请重新预览。")
	}
	if err != nil {
		return problem[ImportedSourceChange]("SOURCE_SAVE_FAILED", "无法移除入口。")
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

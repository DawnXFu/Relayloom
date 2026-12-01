package desktop

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/domain/source"
	"relayloom/internal/infrastructure/sqlite"
)

// BatchManualDraft accepts plain multi-line URIs or a Base64-wrapped URI list.
// Position is "append" (default) or "prepend".
type BatchManualDraft struct {
	Text             string `json:"text"`
	Position         string `json:"position,omitempty"`
	ExpectedRevision string `json:"expectedRevision,omitempty"`
	SourceID         string `json:"sourceId,omitempty"`
}

type ManualReplaceDraft struct {
	Text             string `json:"text"`
	ExpectedRevision string `json:"expectedRevision,omitempty"`
	SourceID         string `json:"sourceId,omitempty"`
}

type ManualReorderDraft struct {
	DefinitionIDs    []string `json:"definitionIds"`
	ExpectedRevision string   `json:"expectedRevision,omitempty"`
	SourceID         string   `json:"sourceId,omitempty"`
}

type ManualImportIssue struct {
	Line    int    `json:"line"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ManualImportResult struct {
	SourceID  string              `json:"sourceId"`
	Revision  string              `json:"revision"`
	Added     []DefinitionSummary `json:"added"`
	Items     []DefinitionSummary `json:"items"`
	Issues    []ManualImportIssue `json:"issues"`
	NodeCount int                 `json:"nodeCount"`
}

func (s *SourceService) BatchImportManualDefinitions(ctx context.Context, draft BatchManualDraft) Result[ManualImportResult] {
	position := draft.Position
	if position == "" {
		position = "append"
	}
	if position != "append" && position != "prepend" {
		return problem[ManualImportResult]("INVALID_INPUT", "请选择追加或前置。")
	}
	if len(draft.Text) > sourceinput.MaxInputBytes {
		return problem[ManualImportResult]("INPUT_LIMIT", "输入超过 8 MiB。")
	}
	candidates, issues := parseManualBatch(draft.Text)
	if len(candidates) == 0 {
		if len(issues) == 0 {
			issues = append(issues, ManualImportIssue{Code: "EMPTY_INPUT", Message: manualParseMessage("EMPTY_INPUT")})
		}
		return success(ManualImportResult{Items: []DefinitionSummary{}, Added: []DefinitionSummary{}, Issues: issues})
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	settings, err := w.Settings(ctx)
	if err != nil {
		return problem[ManualImportResult]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	if draft.ExpectedRevision != "" && draft.ExpectedRevision != strconv.FormatInt(settings.Revision, 10) {
		return sourceRevisionConflict[ManualImportResult](strconv.FormatInt(settings.Revision, 10))
	}
	collection, code := s.prepareEditableSource(ctx, draft.SourceID)
	if code != "" {
		return editableSourceProblem[ManualImportResult](code)
	}
	key, err := w.SourceRequestKey(ctx)
	if err != nil {
		return problem[ManualImportResult]("WORKSPACE_UNAVAILABLE", "无法读取工作区密钥。")
	}
	defer clear(key)
	next, accepted, mergeIssues := buildManualInput(collection.input, collection.graph, candidates, position, key)
	issues = append(issues, mergeIssues...)
	if len(accepted) == 0 {
		revision := strconv.FormatInt(settings.Revision, 10)
		return success(collection.importResult(revision, issues))
	}
	result := s.saveEditableList(ctx, collection, next, settings.Revision, issues, "无法保存自建节点。")
	if !result.OK {
		return result
	}
	wanted := acceptedIndexes(len(collection.input.Input.Records), position, len(accepted))
	added := make([]DefinitionSummary, 0, len(accepted))
	for _, item := range result.Data.Items {
		if wanted[item.RecordIndex] {
			added = append(added, item)
		}
	}
	result.Data.Added = added
	return result
}

func (s *SourceService) ReplaceManualDefinitions(ctx context.Context, draft ManualReplaceDraft) Result[ManualImportResult] {
	if len(draft.Text) > sourceinput.MaxInputBytes {
		return problem[ManualImportResult]("INPUT_LIMIT", "输入超过 8 MiB。")
	}
	candidates, issues := parseManualBatch(draft.Text)
	if len(candidates) == 0 {
		if len(issues) == 0 {
			issues = append(issues, ManualImportIssue{Code: "EMPTY_INPUT", Message: manualParseMessage("EMPTY_INPUT")})
		}
		return success(ManualImportResult{Items: []DefinitionSummary{}, Added: []DefinitionSummary{}, Issues: issues})
	}
	if len(issues) > 0 {
		// Save is all-or-nothing: report every bad line without touching the
		// existing list.
		return success(ManualImportResult{Items: []DefinitionSummary{}, Added: []DefinitionSummary{}, Issues: issues})
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	settings, err := w.Settings(ctx)
	if err != nil {
		return problem[ManualImportResult]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	if draft.ExpectedRevision != "" && draft.ExpectedRevision != strconv.FormatInt(settings.Revision, 10) {
		return sourceRevisionConflict[ManualImportResult](strconv.FormatInt(settings.Revision, 10))
	}
	collection, code := s.prepareEditableSource(ctx, draft.SourceID)
	if code != "" {
		return editableSourceProblem[ManualImportResult](code)
	}
	key, err := w.SourceRequestKey(ctx)
	if err != nil {
		return problem[ManualImportResult]("WORKSPACE_UNAVAILABLE", "无法读取工作区密钥。")
	}
	defer clear(key)
	next, accepted, mergeIssues := buildManualInput(storedSourceInput{Manual: collection.input.Manual}, source.Reconciliation{}, candidates, "append", key)
	issues = append(issues, mergeIssues...)
	if len(accepted) == 0 {
		revision := strconv.FormatInt(settings.Revision, 10)
		return success(collection.importResult(revision, issues))
	}
	priorDefinitions := make(map[string]bool)
	for _, definition := range collection.graph.State.Definitions {
		if definition.Present {
			priorDefinitions[definition.ID] = true
		}
	}
	result := s.saveEditableList(ctx, collection, next, settings.Revision, issues, "无法保存自建节点。")
	if !result.OK {
		return result
	}
	added := make([]DefinitionSummary, 0)
	for _, item := range result.Data.Items {
		if !priorDefinitions[item.ID] {
			added = append(added, item)
		}
	}
	result.Data.Added = added
	return result
}

func (s *SourceService) ReorderManualDefinitions(ctx context.Context, draft ManualReorderDraft) Result[ManualImportResult] {
	if len(draft.DefinitionIDs) == 0 {
		return problem[ManualImportResult]("INVALID_INPUT", "请提供要排序的连接。")
	}
	seen := make(map[string]bool)
	for _, id := range draft.DefinitionIDs {
		if !validUUID(id) || seen[id] {
			return problem[ManualImportResult]("INVALID_INPUT", "连接标识无效或重复。")
		}
		seen[id] = true
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	settings, err := w.Settings(ctx)
	if err != nil {
		return problem[ManualImportResult]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	if draft.ExpectedRevision != "" && draft.ExpectedRevision != strconv.FormatInt(settings.Revision, 10) {
		return sourceRevisionConflict[ManualImportResult](strconv.FormatInt(settings.Revision, 10))
	}
	collection, code := s.readEditableSource(ctx, draft.SourceID)
	if code != "" {
		return editableSourceProblem[ManualImportResult](code)
	}
	byDefinition := make(map[string]int)
	for _, link := range collection.graph.Links {
		if link.DefinitionID != "" {
			if _, found := byDefinition[link.DefinitionID]; !found {
				byDefinition[link.DefinitionID] = link.Index
			}
		}
	}
	order := make([]int, 0, len(collection.input.Input.Records))
	used := make(map[int]bool)
	for _, id := range draft.DefinitionIDs {
		index, found := byDefinition[id]
		if !found || index <= 0 || index > len(collection.input.Input.Records) {
			return problem[ManualImportResult]("NOT_FOUND", "找不到要排序的连接。")
		}
		order = append(order, index)
		used[index] = true
	}
	for index := 1; index <= len(collection.input.Input.Records); index++ {
		if !used[index] {
			order = append(order, index)
		}
	}
	records := make([]source.Record, 0, len(order))
	for _, index := range order {
		records = append(records, collection.input.Input.Records[index-1])
	}
	next := normalizeManualInput(records, collection.input.Manual)
	return s.saveEditableList(ctx, collection, next, settings.Revision, []ManualImportIssue{}, "无法保存节点顺序。")
}

func (s *SourceService) saveEditableList(ctx context.Context, collection editableSource, next storedSourceInput, expected int64, issues []ManualImportIssue, failureMessage string) Result[ManualImportResult] {
	seq, reconciled, err := s.commitManualInput(ctx, collection, next, expected)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, sqlite.ErrRevisionConflict) {
		return sourceRevisionConflict[ManualImportResult](strconv.FormatInt(expected, 10))
	}
	if err != nil {
		return problem[ManualImportResult]("SOURCE_SAVE_FAILED", failureMessage)
	}
	revision := s.notifyEditedSource(ctx, collection.id, seq, collection.graph.State, reconciled.State)
	collection.input, collection.graph = next, reconciled
	return success(collection.importResult(revision, issues))
}

func (collection editableSource) importResult(revision string, issues []ManualImportIssue) ManualImportResult {
	return ManualImportResult{
		SourceID: collection.id, Revision: revision, Added: []DefinitionSummary{},
		Items: collection.definitionItems(revision), Issues: issues,
		NodeCount: manualNodeCount(collection.graph),
	}
}

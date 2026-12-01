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
		return problemKey[ManualImportResult]("INVALID_INPUT", "err.sourcebatchedit.invalidInput", nil)
	}
	if len(draft.Text) > sourceinput.MaxInputBytes {
		return problemKey[ManualImportResult]("INPUT_LIMIT", "err.sourcebatchedit.inputLimit", nil)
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
		return problemKey[ManualImportResult]("WORKSPACE_UNAVAILABLE", "err.sourcebatchedit.workspaceUnavailable", nil)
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
		return problemKey[ManualImportResult]("WORKSPACE_UNAVAILABLE", "err.sourcebatchedit.workspaceUnavailable2", nil)
	}
	defer clear(key)
	next, accepted, mergeIssues := buildManualInput(collection.input, collection.graph, candidates, position, key)
	issues = append(issues, mergeIssues...)
	if len(accepted) == 0 {
		revision := strconv.FormatInt(settings.Revision, 10)
		return success(collection.importResult(revision, issues))
	}
	result := s.saveEditableList(ctx, collection, next, settings.Revision, issues, "err.source.saveManual")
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
		return problemKey[ManualImportResult]("INPUT_LIMIT", "err.sourcebatchedit.inputLimit2", nil)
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
		return problemKey[ManualImportResult]("WORKSPACE_UNAVAILABLE", "err.sourcebatchedit.workspaceUnavailable3", nil)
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
		return problemKey[ManualImportResult]("WORKSPACE_UNAVAILABLE", "err.sourcebatchedit.workspaceUnavailable4", nil)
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
	result := s.saveEditableList(ctx, collection, next, settings.Revision, issues, "err.source.saveManual")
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
		return problemKey[ManualImportResult]("INVALID_INPUT", "err.sourcebatchedit.invalidInput2", nil)
	}
	seen := make(map[string]bool)
	for _, id := range draft.DefinitionIDs {
		if !validUUID(id) || seen[id] {
			return problemKey[ManualImportResult]("INVALID_INPUT", "err.sourcebatchedit.invalidInput3", nil)
		}
		seen[id] = true
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	settings, err := w.Settings(ctx)
	if err != nil {
		return problemKey[ManualImportResult]("WORKSPACE_UNAVAILABLE", "err.sourcebatchedit.workspaceUnavailable5", nil)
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
			return problemKey[ManualImportResult]("NOT_FOUND", "err.sourcebatchedit.notFound", nil)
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
	return s.saveEditableList(ctx, collection, next, settings.Revision, []ManualImportIssue{}, "err.source.saveOrder")
}

func (s *SourceService) saveEditableList(ctx context.Context, collection editableSource, next storedSourceInput, expected int64, issues []ManualImportIssue, failureKey string) Result[ManualImportResult] {
	seq, reconciled, err := s.commitManualInput(ctx, collection, next, expected)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, sqlite.ErrRevisionConflict) {
		return sourceRevisionConflict[ManualImportResult](strconv.FormatInt(expected, 10))
	}
	if err != nil {
		return problemKey[ManualImportResult]("SOURCE_SAVE_FAILED", failureKey, nil)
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

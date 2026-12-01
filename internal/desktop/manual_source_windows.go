package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"relayloom/internal/domain/source"
	"relayloom/internal/infrastructure/sqlite"
)

type ManualDefinitionDraft struct {
	Name             string `json:"name"`
	URI              string `json:"uri"`
	DefinitionID     string `json:"definitionId,omitempty"`
	ExpectedRevision string `json:"expectedRevision,omitempty"`
	// SourceID selects the source being edited. Empty keeps the dedicated
	// manual collection used by older callers.
	SourceID string `json:"sourceId,omitempty"`
}

type pendingManualRemoval struct {
	token            string
	value            sqlite.SourceEntryImport
	expires          time.Time
	expectedRevision int64
}

func (s *SourceService) CreateManualDefinition(ctx context.Context, draft ManualDefinitionDraft) Result[DefinitionSummary] {
	record, code := parseManual(draft)
	if code != "" || draft.DefinitionID != "" || draft.ExpectedRevision != "" {
		if code == "" {
			code = "INVALID_INPUT"
		}
		return problem[DefinitionSummary](code, manualParseMessage(code))
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	collection, err := s.ensureManualCollection(ctx)
	if err != nil {
		return problem[DefinitionSummary]("SOURCE_SAVE_FAILED", "无法准备自建节点。")
	}
	w := s.workspace.workspace
	settings, err := w.Settings(ctx)
	if err != nil {
		return problem[DefinitionSummary]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	key, err := w.SourceRequestKey(ctx)
	if err != nil {
		return problem[DefinitionSummary]("WORKSPACE_UNAVAILABLE", "无法读取工作区密钥。")
	}
	defer clear(key)
	candidate := manualCandidate{name: record.Name, record: record}
	next, accepted, issues := buildManualInput(collection.input, collection.graph, []manualCandidate{candidate}, "append", key)
	if len(accepted) == 0 {
		code := "INVALID_INPUT"
		message := manualParseMessage(code)
		if len(issues) > 0 {
			code, message = issues[0].Code, issues[0].Message
		}
		return problem[DefinitionSummary](code, message)
	}
	seq, reconciled, err := s.commitManualInput(ctx, collection, next, settings.Revision)
	if err != nil {
		return problem[DefinitionSummary]("SOURCE_SAVE_FAILED", "无法保存自建节点。")
	}
	revision := s.notifyEditedSource(ctx, collection.id, seq, collection.graph.State, reconciled.State)
	index := len(collection.input.Input.Records) + 1
	for _, link := range reconciled.Links {
		if link.EntryID == collection.entryID && link.Index == index {
			return success(definitionSummary(link, collection.id, next, revision))
		}
	}
	return problem[DefinitionSummary]("SOURCE_SAVE_FAILED", "无法计算节点关联。")
}

func (s *SourceService) UpdateManualDefinition(ctx context.Context, draft ManualDefinitionDraft) Result[DefinitionSummary] {
	name := strings.TrimSpace(draft.Name)
	if !validManualName(name) || !validUUID(draft.DefinitionID) {
		return problem[DefinitionSummary]("INVALID_INPUT", manualParseMessage("INVALID_INPUT"))
	}
	// An empty URI renames the node only and keeps its connection parameters.
	uri := strings.TrimSpace(draft.URI)
	var parsed source.Record
	if uri != "" {
		var parseCode string
		parsed, parseCode = parseManual(ManualDefinitionDraft{Name: name, URI: draft.URI})
		if parseCode != "" {
			return problem[DefinitionSummary](parseCode, manualParseMessage(parseCode))
		}
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	collection, code := s.readEditableSource(ctx, draft.SourceID)
	if code != "" {
		return editableSourceProblem[DefinitionSummary](code)
	}
	settings, err := w.Settings(ctx)
	if err != nil || strconv.FormatInt(settings.Revision, 10) != draft.ExpectedRevision {
		return problem[DefinitionSummary]("REVISION_CONFLICT", "工作区已更新，请重新读取。")
	}
	linkIndex := -1
	for i, link := range collection.graph.Links {
		if link.DefinitionID == draft.DefinitionID {
			linkIndex = i
			break
		}
	}
	if linkIndex < 0 || collection.graph.Links[linkIndex].Index <= 0 || collection.graph.Links[linkIndex].Index > len(collection.input.Input.Records) {
		return problem[DefinitionSummary]("NOT_FOUND", "找不到可编辑的连接。")
	}
	link := collection.graph.Links[linkIndex]
	key, err := w.SourceRequestKey(ctx)
	if err != nil {
		return problem[DefinitionSummary]("WORKSPACE_UNAVAILABLE", "无法读取工作区密钥。")
	}
	defer clear(key)
	oldRow := collection.input.Input.Records[link.Index-1]
	if oldRow.Connection == nil {
		return problem[DefinitionSummary]("NOT_FOUND", "找不到可编辑的连接。")
	}
	row := oldRow
	fingerprint, err := source.ConnectionFingerprint(key, *oldRow.Connection)
	if err != nil {
		return problem[DefinitionSummary]("INTERNAL_ERROR", "无法计算连接参数。")
	}
	if uri != "" {
		row = parsed
		fingerprint, err = source.ConnectionFingerprint(key, *row.Connection)
		if err != nil {
			return problem[DefinitionSummary]("INTERNAL_ERROR", "无法计算连接参数。")
		}
		for _, definition := range collection.graph.State.Definitions {
			if definition.Present && definition.ID != draft.DefinitionID && definition.Fingerprint == fingerprint {
				return problem[DefinitionSummary]("DUPLICATE_DEFINITION", manualParseMessage("DUPLICATE_DEFINITION"))
			}
		}
	}
	prior := collection.graph.State
	prior.Nodes = slices.Clone(prior.Nodes)
	prior.Definitions = slices.Clone(prior.Definitions)
	for i := range prior.Nodes {
		prior.Nodes[i].Names = slices.Clone(prior.Nodes[i].Names)
	}
	for i, definition := range collection.graph.State.Definitions {
		if definition.ID == draft.DefinitionID {
			collection.graph.State.Definitions[i].Fingerprint = fingerprint
		}
	}
	for i, node := range collection.graph.State.Nodes {
		if node.ID != link.NodeID {
			continue
		}
		names := make([]string, 0, len(node.Names))
		for _, existingName := range node.Names {
			if existingName != link.Name && existingName != oldRow.Name && !slices.Contains(names, existingName) {
				names = append(names, existingName)
			}
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
		collection.graph.State.Nodes[i].Names = names
	}
	collection.graph.Links[linkIndex].Name, collection.graph.Links[linkIndex].Fingerprint = name, fingerprint
	records := slices.Clone(collection.input.Input.Records)
	records[link.Index-1] = manualRecord(name, row)
	next := normalizeManualInput(records, collection.input.Manual)
	payload, err := json.Marshal(next)
	if err != nil {
		return problem[DefinitionSummary]("INTERNAL_ERROR", "无法编码自建连接。")
	}
	defer clear(payload)
	graphBytes, err := json.Marshal(collection.graph)
	if err != nil {
		return problem[DefinitionSummary]("INTERNAL_ERROR", "无法编码自建连接。")
	}
	defer clear(graphBytes)
	seq, err := w.CommitSourceRefresh(ctx, sqlite.SourceEntryImport{
		SourceID: collection.id, EntryID: collection.entryID, Payload: payload, Graph: graphBytes, Identity: collection.graph.State,
		ExpectedRevision: settings.Revision,
	})
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, sqlite.ErrRevisionConflict) {
		return problem[DefinitionSummary]("REVISION_CONFLICT", "工作区已更新，请重新读取。")
	}
	if err != nil {
		return problem[DefinitionSummary]("SOURCE_SAVE_FAILED", "无法保存自建连接。")
	}
	revision := s.notifyEditedSource(ctx, collection.id, seq, prior, collection.graph.State)
	return success(definitionSummary(collection.graph.Links[linkIndex], collection.id, next, revision))
}

func (s *SourceService) PreviewDeleteManualDefinition(ctx context.Context, request SourceImpactRequest) Result[EntryRemovalPreview] {
	if !validUUID(request.ID) {
		return problem[EntryRemovalPreview]("INVALID_INPUT", "连接标识无效。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	collection, code := s.readEditableSource(ctx, request.SourceID)
	if code != "" {
		return editableSourceProblem[EntryRemovalPreview](code)
	}
	settings, err := w.Settings(ctx)
	if err != nil {
		return problem[EntryRemovalPreview]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	if request.ExpectedRevision != strconv.FormatInt(settings.Revision, 10) {
		return sourceRevisionConflict[EntryRemovalPreview](strconv.FormatInt(settings.Revision, 10))
	}
	removeIndex := 0
	for _, link := range collection.graph.Links {
		if link.DefinitionID == request.ID {
			removeIndex = link.Index
			break
		}
	}
	if removeIndex <= 0 || removeIndex > len(collection.input.Input.Records) {
		return problem[EntryRemovalPreview]("NOT_FOUND", "找不到自建连接。")
	}
	records := make([]source.Record, 0, len(collection.input.Input.Records)-1)
	records = append(records, collection.input.Input.Records[:removeIndex-1]...)
	records = append(records, collection.input.Input.Records[removeIndex:]...)
	next := normalizeManualInput(records, collection.input.Manual)
	payload, err := json.Marshal(next)
	if err != nil {
		return problem[EntryRemovalPreview]("INTERNAL_ERROR", "无法计算移除影响。")
	}
	graphBytes, result, err := s.sourceGraph(ctx, collection.id, collection.entryID, payload)
	if err != nil {
		return problem[EntryRemovalPreview]("INTERNAL_ERROR", "无法计算移除影响。")
	}
	roots := removedIdentities(collection.graph.State, result.State)
	impact, err := s.workspace.deletionImpact(ctx, roots...)
	if err != nil {
		return problem[EntryRemovalPreview]("SOURCE_READ_FAILED", "无法读取连接引用。")
	}
	token, err := uuid.NewRandom()
	if err != nil {
		return problem[EntryRemovalPreview]("INTERNAL_ERROR", "无法生成移除确认。")
	}
	s.manualRemoval = &pendingManualRemoval{
		token: token.String(), expires: time.Now().Add(5 * time.Minute), expectedRevision: settings.Revision,
		value: sqlite.SourceEntryImport{SourceID: collection.id, EntryID: collection.entryID, Payload: payload, Graph: graphBytes, Identity: result.State},
	}
	return success(EntryRemovalPreview{Token: s.manualRemoval.token, MissingNodes: result.Removed, Dependents: impact.Dependents})
}

func removedIdentities(prior, next source.IdentityState) []string {
	present := make(map[string]bool)
	for _, node := range next.Nodes {
		if node.Present {
			present[node.ID] = true
		}
	}
	for _, definition := range next.Definitions {
		if definition.Present {
			present[definition.ID] = true
		}
	}
	var roots []string
	for _, node := range prior.Nodes {
		if node.Present && !present[node.ID] {
			roots = append(roots, node.ID)
		}
	}
	for _, definition := range prior.Definitions {
		if definition.Present && !present[definition.ID] {
			roots = append(roots, definition.ID)
		}
	}
	return roots
}

func (s *SourceService) DeleteManualDefinition(ctx context.Context, confirmation GroupConfirmation) Result[ImportedSourceChange] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.manualRemoval
	if pending == nil || pending.token != confirmation.Token {
		return problem[ImportedSourceChange]("CONFIRMATION_REQUIRED", "请重新预览移除影响。")
	}
	s.manualRemoval = nil
	if !time.Now().Before(pending.expires) {
		return problem[ImportedSourceChange]("STALE_CONFIRMATION", "移除确认已过期，请重新预览。")
	}
	value := pending.value
	seq, err := s.workspace.workspace.CommitSourceRefresh(ctx, sqlite.SourceEntryImport{
		SourceID: value.SourceID, EntryID: value.EntryID, Payload: value.Payload, Graph: value.Graph,
		Identity: value.Identity, ExpectedRevision: pending.expectedRevision,
	})
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, sqlite.ErrRevisionConflict) {
		return problem[ImportedSourceChange]("STALE_CONFIRMATION", "工作区已更新，请重新预览。")
	}
	if err != nil {
		return problem[ImportedSourceChange]("SOURCE_SAVE_FAILED", "无法移除入口。")
	}
	revision := strconv.FormatInt(seq, 10)
	emitSourceDefinition(value.SourceID, revision)
	return success(ImportedSourceChange{SourceID: value.SourceID, EntryID: value.EntryID, ChangeSeq: revision})
}

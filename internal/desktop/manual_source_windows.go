package desktop

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"relayloom/internal/domain/resources"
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
		return manualParseProblem[DefinitionSummary](code)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	collection, err := s.ensureManualCollection(ctx)
	if err != nil {
		return problemKey[DefinitionSummary]("SOURCE_SAVE_FAILED", "err.manualsource.sourceSaveFailed", nil)
	}
	w := s.workspace.workspace
	settings, err := w.Settings(ctx)
	if err != nil {
		return problemKey[DefinitionSummary]("WORKSPACE_UNAVAILABLE", "err.manualsource.workspaceUnavailable", nil)
	}
	key, err := w.SourceRequestKey(ctx)
	if err != nil {
		return problemKey[DefinitionSummary]("WORKSPACE_UNAVAILABLE", "err.manualsource.workspaceKeyReadFailed", nil)
	}
	defer clear(key)
	candidate := manualCandidate{name: record.Name, record: record}
	next, accepted, issues := buildManualInput(collection.input, collection.graph, []manualCandidate{candidate}, "append", key)
	if len(accepted) == 0 {
		code := "INVALID_INPUT"
		if len(issues) > 0 {
			code = issues[0].Code
		}
		return manualParseProblem[DefinitionSummary](code)
	}
	seq, reconciled, err := s.commitManualInput(ctx, collection, next, settings.Revision)
	if err != nil {
		return problemKey[DefinitionSummary]("SOURCE_SAVE_FAILED", "err.manualsource.manualNodeSaveFailed", nil)
	}
	revision := s.notifyEditedSource(ctx, collection.id, seq, collection.graph.State, reconciled.State)
	index := len(collection.input.Input.Records) + 1
	for _, link := range reconciled.Links {
		if link.EntryID == collection.entryID && link.Index == index {
			return success(definitionSummary(link, collection.id, next, revision))
		}
	}
	return problemKey[DefinitionSummary]("SOURCE_SAVE_FAILED", "err.manualsource.nodeAssociationFailed", nil)
}

// manualDefinitionUpdate is a validated definition edit. A nil parsed record
// keeps the stored connection, which is how a pure rename is expressed.
type manualDefinitionUpdate struct {
	name   string
	parsed *source.Record
}

func validateManualUpdate(draft ManualDefinitionDraft) (manualDefinitionUpdate, *Problem) {
	name := strings.TrimSpace(draft.Name)
	if !validManualName(name) || !validUUID(draft.DefinitionID) {
		return manualDefinitionUpdate{}, manualParseProblem[DefinitionSummary]("INVALID_INPUT").Error
	}
	// An empty URI renames the node only and keeps its connection parameters.
	if strings.TrimSpace(draft.URI) == "" {
		return manualDefinitionUpdate{name: name}, nil
	}
	parsed, code := parseManual(ManualDefinitionDraft{Name: name, URI: draft.URI})
	if code != "" {
		return manualDefinitionUpdate{}, manualParseProblem[DefinitionSummary](code).Error
	}
	return manualDefinitionUpdate{name: name, parsed: &parsed}, nil
}

// manualUpdateLink locates the definition being edited in the editable graph.
func manualUpdateLink(collection editableSource, definitionID string) (int, *Problem) {
	for i, link := range collection.graph.Links {
		if link.DefinitionID != definitionID {
			continue
		}
		if link.Index <= 0 || link.Index > len(collection.input.Input.Records) {
			break
		}
		return i, nil
	}
	return 0, problemKey[DefinitionSummary]("NOT_FOUND", "err.manualsource.notFound", nil).Error
}

// manualUpdateFingerprint resolves the connection fingerprint the edited node
// keeps and refuses a connection another definition already owns.
func manualUpdateFingerprint(key []byte, collection editableSource, definitionID string, oldRow source.Record, update manualDefinitionUpdate) (string, *Problem) {
	fingerprint, err := source.ConnectionFingerprint(key, *oldRow.Connection)
	if err != nil {
		return "", problemKey[DefinitionSummary]("INTERNAL_ERROR", "err.manualsource.internalError", nil).Error
	}
	if update.parsed == nil {
		return fingerprint, nil
	}
	fingerprint, err = source.ConnectionFingerprint(key, *update.parsed.Connection)
	if err != nil {
		return "", problemKey[DefinitionSummary]("INTERNAL_ERROR", "err.manualsource.internalError", nil).Error
	}
	for _, definition := range collection.graph.State.Definitions {
		if definition.Present && definition.ID != definitionID && definition.Fingerprint == fingerprint {
			return "", manualParseProblem[DefinitionSummary]("DUPLICATE_DEFINITION").Error
		}
	}
	return fingerprint, nil
}

// cloneIdentityState copies the anchors so an edit can mutate the live state
// while the diff still sees the values it replaced.
func cloneIdentityState(state source.IdentityState) source.IdentityState {
	prior := state
	prior.Nodes = slices.Clone(state.Nodes)
	prior.Definitions = slices.Clone(state.Definitions)
	for i := range prior.Nodes {
		prior.Nodes[i].Names = slices.Clone(prior.Nodes[i].Names)
	}
	return prior
}

// retargetManualLink points the edited definition, its node name list and its
// stored record at the new name and connection. It returns the prior state for
// the change diff and the record list to commit.
func retargetManualLink(collection *editableSource, linkIndex int, oldRow source.Record, update manualDefinitionUpdate, fingerprint string) (source.IdentityState, []source.Record) {
	prior := cloneIdentityState(collection.graph.State)
	link := collection.graph.Links[linkIndex]
	for i, definition := range collection.graph.State.Definitions {
		if definition.ID == link.DefinitionID {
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
		if !slices.Contains(names, update.name) {
			names = append(names, update.name)
		}
		collection.graph.State.Nodes[i].Names = names
	}
	collection.graph.Links[linkIndex].Name = update.name
	collection.graph.Links[linkIndex].Fingerprint = fingerprint
	row := oldRow
	if update.parsed != nil {
		row = *update.parsed
	}
	records := slices.Clone(collection.input.Input.Records)
	records[link.Index-1] = manualRecord(update.name, row)
	return prior, records
}

func (s *SourceService) UpdateManualDefinition(ctx context.Context, draft ManualDefinitionDraft) Result[DefinitionSummary] {
	update, problem := validateManualUpdate(draft)
	if problem != nil {
		return Result[DefinitionSummary]{Error: problem}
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
		return problemKey[DefinitionSummary]("REVISION_CONFLICT", "err.manualsource.revisionConflict", nil)
	}
	linkIndex, problem := manualUpdateLink(collection, draft.DefinitionID)
	if problem != nil {
		return Result[DefinitionSummary]{Error: problem}
	}
	link := collection.graph.Links[linkIndex]
	key, err := w.SourceRequestKey(ctx)
	if err != nil {
		return problemKey[DefinitionSummary]("WORKSPACE_UNAVAILABLE", "err.manualsource.workspaceKeyReadFailed", nil)
	}
	defer clear(key)
	oldRow := collection.input.Input.Records[link.Index-1]
	if oldRow.Connection == nil {
		return problemKey[DefinitionSummary]("NOT_FOUND", "err.manualsource.notFound", nil)
	}
	fingerprint, problem := manualUpdateFingerprint(key, collection, draft.DefinitionID, oldRow, update)
	if problem != nil {
		return Result[DefinitionSummary]{Error: problem}
	}
	prior, records := retargetManualLink(&collection, linkIndex, oldRow, update, fingerprint)
	next := normalizeManualInput(records, collection.input.Manual)
	payload, err := json.Marshal(next)
	if err != nil {
		return problemKey[DefinitionSummary]("INTERNAL_ERROR", "err.manualsource.connectionEncodeFailed", nil)
	}
	defer clear(payload)
	graphBytes, err := json.Marshal(collection.graph)
	if err != nil {
		return problemKey[DefinitionSummary]("INTERNAL_ERROR", "err.manualsource.connectionEncodeFailed", nil)
	}
	defer clear(graphBytes)
	seq, err := w.CommitSourceRefresh(ctx, sqlite.SourceEntryImport{
		SourceID: collection.id, EntryID: collection.entryID, Payload: payload, Graph: graphBytes, Identity: collection.graph.State,
		ExpectedRevision: settings.Revision,
	})
	if staleError(err) {
		return problemKey[DefinitionSummary]("REVISION_CONFLICT", "err.manualsource.revisionConflict", nil)
	}
	if err != nil {
		return problemKey[DefinitionSummary]("SOURCE_SAVE_FAILED", "err.manualsource.connectionSaveFailed", nil)
	}
	revision := s.notifyEditedSource(ctx, collection.id, seq, prior, collection.graph.State)
	return success(definitionSummary(collection.graph.Links[linkIndex], collection.id, next, revision))
}

func (s *SourceService) PreviewDeleteManualDefinition(ctx context.Context, request SourceImpactRequest) Result[EntryRemovalPreview] {
	if !validUUID(request.ID) {
		return problemKey[EntryRemovalPreview]("INVALID_INPUT", "err.manualsource.invalidInput", nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	collection, code := s.readEditableSource(ctx, request.SourceID)
	if code != "" {
		return editableSourceProblem[EntryRemovalPreview](code)
	}
	settings, err := w.Settings(ctx)
	if err != nil {
		return problemKey[EntryRemovalPreview]("WORKSPACE_UNAVAILABLE", "err.manualsource.workspaceUnavailable", nil)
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
		return problemKey[EntryRemovalPreview]("NOT_FOUND", "err.manualsource.connectionNotFound", nil)
	}
	records := make([]source.Record, 0, len(collection.input.Input.Records)-1)
	records = append(records, collection.input.Input.Records[:removeIndex-1]...)
	records = append(records, collection.input.Input.Records[removeIndex:]...)
	next := normalizeManualInput(records, collection.input.Manual)
	payload, err := json.Marshal(next)
	if err != nil {
		return problemKey[EntryRemovalPreview]("INTERNAL_ERROR", "err.manualsource.removalImpactFailed", nil)
	}
	graphBytes, result, err := s.sourceGraph(ctx, collection.id, collection.entryID, payload)
	if err != nil {
		return problemKey[EntryRemovalPreview]("INTERNAL_ERROR", "err.manualsource.removalImpactFailed", nil)
	}
	roots := removedIdentities(collection.graph.State, result.State)
	configIDs, err := s.workspace.workspace.ReferencingConfigurations(ctx, roots...)
	if err != nil {
		return problemKey[EntryRemovalPreview]("SOURCE_READ_FAILED", "err.manualsource.sourceReadFailed", nil)
	}
	dependents := make([]resources.Ref, 0, len(configIDs))
	for _, id := range configIDs {
		dependents = append(dependents, resources.Ref{Kind: "configuration", ID: id})
	}
	token, err := uuid.NewRandom()
	if err != nil {
		return problemKey[EntryRemovalPreview]("INTERNAL_ERROR", "err.manualsource.removalConfirmationFailed", nil)
	}
	s.manualRemoval = &pendingManualRemoval{
		token: token.String(), expires: time.Now().Add(5 * time.Minute), expectedRevision: settings.Revision,
		value: sqlite.SourceEntryImport{SourceID: collection.id, EntryID: collection.entryID, Payload: payload, Graph: graphBytes, Identity: result.State},
	}
	return success(EntryRemovalPreview{Token: s.manualRemoval.token, MissingNodes: result.Removed, Dependents: dependents})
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
	s.mu.Lock()
	defer s.mu.Unlock()
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.manualRemoval
	if pending == nil || pending.token != confirmation.Token {
		return problemKey[ImportedSourceChange]("CONFIRMATION_REQUIRED", "err.manualsource.confirmationRequired", nil)
	}
	s.manualRemoval = nil
	if !time.Now().Before(pending.expires) {
		return problemKey[ImportedSourceChange]("STALE_CONFIRMATION", "err.manualsource.staleConfirmation", nil)
	}
	value := pending.value
	seq, err := s.workspace.workspace.CommitSourceRefresh(ctx, sqlite.SourceEntryImport{
		SourceID: value.SourceID, EntryID: value.EntryID, Payload: value.Payload, Graph: value.Graph,
		Identity: value.Identity, ExpectedRevision: pending.expectedRevision,
	})
	if staleError(err) {
		return problemKey[ImportedSourceChange]("STALE_CONFIRMATION", "err.manualsource.staleWorkspacePreview", nil)
	}
	if err != nil {
		return problemKey[ImportedSourceChange]("SOURCE_SAVE_FAILED", "err.manualsource.entryRemoveFailed", nil)
	}
	revision := strconv.FormatInt(seq, 10)
	emitSourceDefinition(value.SourceID, revision)
	return success(ImportedSourceChange{SourceID: value.SourceID, EntryID: value.EntryID, ChangeSeq: revision})
}

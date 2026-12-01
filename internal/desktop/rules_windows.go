package desktop

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
	"relayloom/internal/domain/resources"
	"relayloom/locales"
)

type RuleSetDraft struct {
	ID               string                    `json:"id,omitempty"`
	Name             string                    `json:"name"`
	SourceKind       string                    `json:"sourceKind"`
	Atoms            []resources.RuleAtom      `json:"atoms,omitempty"`
	Remote           *resources.RemoteRule     `json:"remote,omitempty"`
	RemoteVariants   *resources.RemoteVariants `json:"remoteVariants,omitempty"`
	Geo              *resources.GeoRule        `json:"geo,omitempty"`
	InputHandle      string                    `json:"inputHandle,omitempty"`
	ExpectedRevision string                    `json:"expectedRevision,omitempty"`
}

type RuleCopyRequest struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	ExpectedRevision string `json:"expectedRevision"`
}

type RuleImpactRequest struct {
	ID               string `json:"id"`
	ExpectedRevision string `json:"expectedRevision"`
}

type ruleConfirmation struct {
	id, token string
	seq       int64
	expires   time.Time
}

func (s *ResourcesService) ListRules(ctx context.Context) Result[[]resources.RuleSet] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problemKey[[]resources.RuleSet]("RESOURCE_READ_FAILED", "err.rules.resourceReadFailed", nil)
	}
	sets := make([]resources.RuleSet, 0, len(graph.Sets))
	for _, set := range graph.Sets {
		sets = append(sets, set)
	}
	slices.SortFunc(sets, func(a, b resources.RuleSet) int { return cmp.Compare(a.ID, b.ID) })
	return success(sets)
}

func (s *ResourcesService) PickRuleFile() Result[PickedImportFile] {
	path, err := application.Get().Dialog.OpenFile().CanChooseFiles(true).CanChooseDirectories(false).
		AddFilter(locales.T("dialog.importRules", nil), "*.txt;*.list").PromptForSingleSelection()
	if err != nil {
		return problemKey[PickedImportFile]("FILE_DIALOG_FAILED", "err.rules.fileDialogFailed", nil)
	}
	if path == "" {
		return success(PickedImportFile{Cancelled: true})
	}
	handle, err := s.ruleFiles.AddSelection(path, "rule-import")
	if err != nil {
		return problemKey[PickedImportFile]("FILE_INPUT_INVALID", "err.rules.fileInputInvalid", nil)
	}
	return success(PickedImportFile{Handle: handle})
}

func (s *ResourcesService) SaveRuleSet(ctx context.Context, draft RuleSetDraft) Result[resources.RuleSet] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problemKey[resources.RuleSet]("RESOURCE_READ_FAILED", "err.rules.resourceReadFailed", nil)
	}
	set := resources.RuleSet{
		ID: draft.ID, Name: strings.TrimSpace(draft.Name), SourceKind: draft.SourceKind,
		Atoms: draft.Atoms, Remote: draft.Remote, RemoteVariants: draft.RemoteVariants, Geo: draft.Geo,
	}
	if draft.ID != "" {
		current, found := graph.Sets[draft.ID]
		if !found || current.Revision != draft.ExpectedRevision {
			return problemKey[resources.RuleSet]("REVISION_CONFLICT", "err.rules.revisionConflict", nil)
		}
	} else if draft.ExpectedRevision != "" {
		return problemKey[resources.RuleSet]("INVALID_INPUT", "err.rules.invalidInput", nil)
	}
	if draft.InputHandle != "" {
		if set.SourceKind != "file" || len(draft.Atoms) != 0 {
			return problemKey[resources.RuleSet]("INVALID_INPUT", "err.rules.invalidInput", nil)
		}
		contents, err := s.ruleFiles.Consume(draft.InputHandle, "rule-import")
		if err != nil {
			return problemKey[resources.RuleSet]("FILE_HANDLE_INVALID", "err.rules.fileHandleInvalid", nil)
		}
		defer clear(contents)
		set.Atoms, err = resources.ParseRuleFile(string(contents))
		if err != nil {
			var fileErr *resources.RuleFileError
			if errors.As(err, &fileErr) {
				key := "err.rule.invalidLine"
				if fileErr.Family {
					key = "err.rule.invalidFamily"
				}
				return problemKey[resources.RuleSet]("INVALID_RULE_ATOM", key, map[string]string{"line": strconv.Itoa(fileErr.Line)})
			}
			return problemKey[resources.RuleSet]("INVALID_RULE_ATOM", "err.rule.invalidLine", nil)
		}
	}
	return s.persistRuleSet(ctx, set)
}

func (s *ResourcesService) CopyRuleSet(ctx context.Context, request RuleCopyRequest) Result[resources.RuleSet] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problemKey[resources.RuleSet]("RESOURCE_READ_FAILED", "err.rules.resourceReadFailed", nil)
	}
	set, found := graph.Sets[request.ID]
	if !found || set.Revision != request.ExpectedRevision {
		return problemKey[resources.RuleSet]("REVISION_CONFLICT", "err.rules.revisionConflict", nil)
	}
	set.ID, set.Name = "", strings.TrimSpace(request.Name)
	return s.persistRuleSet(ctx, set)
}

func (s *ResourcesService) persistRuleSet(ctx context.Context, set resources.RuleSet) Result[resources.RuleSet] {
	if code := resources.ValidateRuleSet(set); code != "" {
		return problemKey[resources.RuleSet](code, "err.rules.code", nil)
	}
	create := set.ID == ""
	if create {
		id, err := uuid.NewRandom()
		if err != nil {
			return problemKey[resources.RuleSet]("INTERNAL_ERROR", "err.rules.internalError", nil)
		}
		set.ID = id.String()
	}
	saved, err := s.workspace.workspace.SaveRuleSet(ctx, set, create)
	if err != nil {
		return problemKey[resources.RuleSet]("RESOURCE_SAVE_FAILED", "err.rules.resourceSaveFailed", nil)
	}
	emitResourceDefinition("rule_set", saved.ID, saved.Revision)
	return success(saved)
}

func (s *ResourcesService) PreviewDeleteRule(ctx context.Context, request RuleImpactRequest) Result[GroupImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problemKey[GroupImpact]("RESOURCE_READ_FAILED", "err.rules.resourceReadFailed", nil)
	}
	set, found := graph.Sets[request.ID]
	if !found {
		return problemKey[GroupImpact]("NOT_FOUND", "err.rules.notFound", nil)
	}
	if set.Revision != request.ExpectedRevision {
		return problemKey[GroupImpact]("REVISION_CONFLICT", "err.rules.revisionConflict", nil)
	}
	impact, err := s.workspace.deletionImpact(ctx, request.ID)
	if err != nil {
		return problemKey[GroupImpact]("RESOURCE_READ_FAILED", "err.rules.readReferences", nil)
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[GroupImpact]("WORKSPACE_UNAVAILABLE", "err.rules.workspaceUnavailable", nil)
	}
	token, err := uuid.NewRandom()
	if err != nil {
		return problemKey[GroupImpact]("INTERNAL_ERROR", "err.rules.confirmationFailed", nil)
	}
	s.pendingRule = &ruleConfirmation{id: request.ID, token: token.String(), seq: settings.Revision, expires: time.Now().Add(5 * time.Minute)}
	return success(GroupImpact{Token: token.String(), Dependents: dependencyIDs(impact.Dependents)})
}

// BatchRuleImpact is the confirmation payload for a multi-selection delete.
type BatchRuleImpact struct {
	Token      string   `json:"token"`
	Dependents []string `json:"dependents"`
}

type batchRuleConfirmation struct {
	ids     []string
	token   string
	seq     int64
	expires time.Time
}

func (s *ResourcesService) PreviewBatchDeleteRules(ctx context.Context, requests []RuleImpactRequest) Result[BatchRuleImpact] {
	if len(requests) == 0 || len(requests) > 1000 {
		return problemKey[BatchRuleImpact]("INVALID_INPUT", "err.rules.emptySelection", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problemKey[BatchRuleImpact]("RESOURCE_READ_FAILED", "err.rules.resourceReadFailed", nil)
	}
	ids := make([]string, 0, len(requests))
	selected := make(map[string]bool)
	for _, request := range requests {
		if selected[request.ID] {
			continue
		}
		selected[request.ID] = true
		set, found := graph.Sets[request.ID]
		if !found {
			return problemKey[BatchRuleImpact]("NOT_FOUND", "err.rules.notFound", nil)
		}
		if set.Revision != request.ExpectedRevision {
			return problemKey[BatchRuleImpact]("REVISION_CONFLICT", "err.rules.revisionConflict", nil)
		}
		ids = append(ids, request.ID)
	}
	impact, err := s.workspace.deletionImpact(ctx, ids...)
	if err != nil {
		return problemKey[BatchRuleImpact]("RESOURCE_READ_FAILED", "err.rules.readReferences", nil)
	}
	dependents := make([]string, 0, len(impact.Dependents))
	seen := make(map[string]bool)
	for _, ref := range impact.Dependents {
		if selected[ref.ID] || seen[ref.ID] {
			continue
		}
		seen[ref.ID] = true
		dependents = append(dependents, ref.ID)
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[BatchRuleImpact]("WORKSPACE_UNAVAILABLE", "err.rules.workspaceUnavailable", nil)
	}
	token, err := uuid.NewRandom()
	if err != nil {
		return problemKey[BatchRuleImpact]("INTERNAL_ERROR", "err.rules.confirmationFailed", nil)
	}
	s.pendingBatch = &batchRuleConfirmation{
		ids: ids, token: token.String(), seq: settings.Revision, expires: time.Now().Add(5 * time.Minute),
	}
	return success(BatchRuleImpact{Token: token.String(), Dependents: dependents})
}

func (s *ResourcesService) BatchDeleteRules(ctx context.Context, confirmation GroupConfirmation) Result[string] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.pendingBatch
	if pending == nil || pending.token != confirmation.Token {
		return problemKey[string]("STALE_CONFIRMATION", "err.rules.staleConfirmation", nil)
	}
	s.pendingBatch = nil
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil || settings.Revision != pending.seq || !time.Now().Before(pending.expires) {
		return problemKey[string]("STALE_CONFIRMATION", "err.rules.staleConfirmation", nil)
	}
	seq, err := s.workspace.workspace.BatchDeleteRules(ctx, pending.ids, pending.seq)
	if err != nil {
		return problemKey[string]("RESOURCE_SAVE_FAILED", "err.rules.deleteFailed", nil)
	}
	for _, id := range pending.ids {
		emitResourceDefinition("rule_set", id, seq)
	}
	return success(seq)
}

func (s *ResourcesService) DeleteRule(ctx context.Context, confirmation GroupConfirmation) Result[string] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.confirmRule(ctx, confirmation.Token)
	if pending == nil {
		return problemKey[string]("STALE_CONFIRMATION", "err.rules.staleConfirmation", nil)
	}
	seq, err := s.workspace.workspace.DeleteRule(ctx, pending.id, pending.seq)
	if err != nil {
		return problemKey[string]("RESOURCE_SAVE_FAILED", "err.rules.deleteFailed", nil)
	}
	emitResourceDefinition("rule_set", pending.id, seq)
	return success(seq)
}

func (s *ResourcesService) confirmRule(ctx context.Context, token string) *ruleConfirmation {
	pending := s.pendingRule
	if pending == nil || pending.token != token {
		return nil
	}
	s.pendingRule = nil
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil || settings.Revision != pending.seq || !time.Now().Before(pending.expires) {
		return nil
	}
	return pending
}

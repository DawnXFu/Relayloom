package desktop

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
)

type SourceUpdate struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	ExpectedRevision string `json:"expectedRevision"`
}

type SourceImpactRequest struct {
	ID               string `json:"id"`
	ExpectedRevision string `json:"expectedRevision"`
	// SourceID is only read by node-level deletions; empty means the dedicated
	// manual collection. Source deletion keeps using ID.
	SourceID string `json:"sourceId,omitempty"`
}

type SourceDeleteImpact struct {
	Token            string   `json:"token"`
	EntryCount       int      `json:"entryCount"`
	NodeCount        int      `json:"nodeCount"`
	GroupIDs         []string `json:"groupIds"`
	ConfigurationIDs []string `json:"configurationIds"`
}

type pendingSourceDeletion struct {
	id, token string
	seq       int64
	expires   time.Time
}

func validSourceName(name string) bool {
	return name != "" && len(name) <= 160 && !strings.Contains(name, "://") && !strings.ContainsFunc(name, unicode.IsControl)
}

func (s *SourceService) Update(ctx context.Context, request SourceUpdate) Result[SourceSummary] {
	name := strings.TrimSpace(request.Name)
	if !validUUID(request.ID) || !validSourceName(name) {
		return problem[SourceSummary]("INVALID_INPUT", "请填写有效的来源名称。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	row, err := w.ImportedSource(ctx, request.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return problem[SourceSummary]("NOT_FOUND", "找不到来源。")
	}
	if err != nil {
		return problem[SourceSummary]("SOURCE_READ_FAILED", "无法读取来源。")
	}
	settings, err := w.Settings(ctx)
	if err != nil {
		return problem[SourceSummary]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	revision := strconv.FormatInt(settings.Revision, 10)
	if request.ExpectedRevision != revision {
		return sourceRevisionConflict[SourceSummary](revision)
	}
	if name != row.Name {
		seq, err := w.RenameSource(ctx, row.ID, name, settings.Revision)
		if err != nil {
			return problem[SourceSummary]("SOURCE_SAVE_FAILED", "无法重命名来源。")
		}
		revision = strconv.FormatInt(seq, 10)
		emitSourceDefinition(row.ID, revision)
	}
	summary := s.sourceSummary(ctx, row, revision)
	summary.Name = name
	return success(summary)
}

func sourceRevisionConflict[T any](revision string) Result[T] {
	result := problem[T]("REVISION_CONFLICT", "工作区已更新，请重新读取来源。")
	result.Error.CurrentRevision = revision
	return result
}

func (s *SourceService) PreviewDelete(ctx context.Context, request SourceImpactRequest) Result[SourceDeleteImpact] {
	if !validUUID(request.ID) {
		return problem[SourceDeleteImpact]("INVALID_INPUT", "来源标识无效。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	settings, err := w.Settings(ctx)
	if err != nil {
		return problem[SourceDeleteImpact]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	if revision := strconv.FormatInt(settings.Revision, 10); request.ExpectedRevision != revision {
		return sourceRevisionConflict[SourceDeleteImpact](revision)
	}
	graph, err := w.DependencyGraph(ctx)
	if err != nil {
		return problem[SourceDeleteImpact]("SOURCE_READ_FAILED", "无法读取来源引用。")
	}
	if identity := graph.Identities[request.ID]; identity.Kind != "source" || identity.Missing {
		return problem[SourceDeleteImpact]("NOT_FOUND", "找不到来源。")
	}
	impact := graph.DeletionImpact(request.ID)
	result := SourceDeleteImpact{GroupIDs: []string{}, ConfigurationIDs: []string{}}
	for _, item := range impact.Owned {
		switch item.Kind {
		case "source_entry":
			result.EntryCount++
		case "proxy_node":
			result.NodeCount++
		}
	}
	for _, item := range impact.Dependents {
		switch item.Kind {
		case "proxy_group":
			result.GroupIDs = append(result.GroupIDs, item.ID)
		case "configuration":
			result.ConfigurationIDs = append(result.ConfigurationIDs, item.ID)
		}
	}
	token, err := uuid.NewRandom()
	if err != nil {
		return problem[SourceDeleteImpact]("INTERNAL_ERROR", "无法生成删除确认。")
	}
	result.Token = token.String()
	s.sourceDeletion = &pendingSourceDeletion{id: request.ID, token: result.Token, seq: settings.Revision, expires: time.Now().Add(5 * time.Minute)}
	return success(result)
}

func (s *SourceService) Delete(ctx context.Context, confirmation GroupConfirmation) Result[string] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.sourceDeletion
	if pending == nil || pending.token != confirmation.Token {
		return problem[string]("CONFIRMATION_REQUIRED", "请先预览删除影响。")
	}
	s.sourceDeletion = nil
	if !time.Now().Before(pending.expires) {
		return problem[string]("STALE_CONFIRMATION", "删除确认已过期，请重新预览。")
	}
	seq, err := s.workspace.workspace.DeleteOwnedObjects(ctx, pending.id, pending.seq, "source")
	if errors.Is(err, sql.ErrNoRows) {
		return problem[string]("STALE_CONFIRMATION", "工作区已更改，请重新预览删除影响。")
	}
	if err != nil {
		return problem[string]("SOURCE_SAVE_FAILED", "无法删除来源。")
	}
	emitSourceDefinition(pending.id, seq)
	return success(seq)
}

package desktop

import (
	"context"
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
		return problemKey[SourceSummary]("INVALID_INPUT", "err.sourcelifecycle.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	row, err := w.ImportedSource(ctx, request.ID)
	if notFoundError(err) {
		return problemKey[SourceSummary]("NOT_FOUND", "err.sourcelifecycle.notFound", nil)
	}
	if err != nil {
		return problemKey[SourceSummary]("SOURCE_READ_FAILED", "err.sourcelifecycle.sourceReadFailed", nil)
	}
	settings, err := w.Settings(ctx)
	if err != nil {
		return problemKey[SourceSummary]("WORKSPACE_UNAVAILABLE", "err.sourcelifecycle.workspaceUnavailable", nil)
	}
	revision := strconv.FormatInt(settings.Revision, 10)
	if request.ExpectedRevision != revision {
		return sourceRevisionConflict[SourceSummary](revision)
	}
	if name != row.Name {
		seq, err := w.RenameSource(ctx, row.ID, name, settings.Revision)
		if err != nil {
			return problemKey[SourceSummary]("SOURCE_SAVE_FAILED", "err.sourcelifecycle.sourceSaveFailed", nil)
		}
		revision = strconv.FormatInt(seq, 10)
		emitSourceDefinition(row.ID, revision)
	}
	summary := s.sourceSummary(ctx, row, revision)
	summary.Name = name
	return success(summary)
}

func sourceRevisionConflict[T any](revision string) Result[T] {
	result := problemKey[T]("REVISION_CONFLICT", "err.sourcelifecycle.revisionConflict", nil)
	result.Error.CurrentRevision = revision
	return result
}

func (s *SourceService) PreviewDelete(ctx context.Context, request SourceImpactRequest) Result[SourceDeleteImpact] {
	if !validUUID(request.ID) {
		return problemKey[SourceDeleteImpact]("INVALID_INPUT", "err.sourcelifecycle.sourceIDInvalid", nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	settings, err := w.Settings(ctx)
	if err != nil {
		return problemKey[SourceDeleteImpact]("WORKSPACE_UNAVAILABLE", "err.sourcelifecycle.workspaceUnavailable", nil)
	}
	if revision := strconv.FormatInt(settings.Revision, 10); request.ExpectedRevision != revision {
		return sourceRevisionConflict[SourceDeleteImpact](revision)
	}
	impact, err := w.SourceImpact(ctx, request.ID)
	if notFoundError(err) {
		return problemKey[SourceDeleteImpact]("NOT_FOUND", "err.sourcelifecycle.notFound", nil)
	}
	if err != nil {
		return problemKey[SourceDeleteImpact]("SOURCE_READ_FAILED", "err.sourcelifecycle.sourceReferenceReadFailed", nil)
	}
	result := SourceDeleteImpact{
		EntryCount:       impact.EntryCount,
		NodeCount:        impact.NodeCount,
		GroupIDs:         []string{},
		ConfigurationIDs: impact.ConfigurationIDs,
	}
	token, err := uuid.NewRandom()
	if err != nil {
		return problemKey[SourceDeleteImpact]("INTERNAL_ERROR", "err.sourcelifecycle.internalError", nil)
	}
	result.Token = token.String()
	s.sourceDeletion = &pendingSourceDeletion{id: request.ID, token: result.Token, seq: settings.Revision, expires: time.Now().Add(5 * time.Minute)}
	return success(result)
}

func (s *SourceService) Delete(ctx context.Context, confirmation GroupConfirmation) Result[string] {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.sourceDeletion
	if pending == nil || pending.token != confirmation.Token {
		return problemKey[string]("CONFIRMATION_REQUIRED", "err.sourcelifecycle.confirmationRequired", nil)
	}
	s.sourceDeletion = nil
	if !time.Now().Before(pending.expires) {
		return problemKey[string]("STALE_CONFIRMATION", "err.sourcelifecycle.staleConfirmation", nil)
	}
	seq, err := s.workspace.workspace.DeleteOwnedObjects(ctx, pending.id, pending.seq, "source")
	if notFoundError(err) {
		return problemKey[string]("STALE_CONFIRMATION", "err.sourcelifecycle.deleteStalePreview", nil)
	}
	if err != nil {
		return problemKey[string]("SOURCE_SAVE_FAILED", "err.sourcelifecycle.sourceDeleteFailed", nil)
	}
	emitSourceDefinition(pending.id, seq)
	return success(seq)
}

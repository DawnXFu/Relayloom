package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/application/sources"
	"relayloom/internal/domain/source"
)

// RefreshState is the RPC shape of a persisted sources.RefreshState. Bindings
// and the frontend depend on these names, so the transport keeps its own DTO.
type RefreshState struct {
	State           string `json:"state"`
	Code            string `json:"code,omitempty"`
	LastAttempt     string `json:"lastAttempt,omitempty"`
	LastSuccess     string `json:"lastSuccess,omitempty"`
	Failures        int    `json:"failures,omitempty"`
	Added           int    `json:"added"`
	Removed         int    `json:"removed"`
	Changed         int    `json:"changed"`
	Conflicts       int    `json:"conflicts"`
	MetadataChanged bool   `json:"metadataChanged"`
}

type EntryRequest struct {
	EntryID string `json:"entryId"`
}

type SourceRequest struct {
	SourceID string `json:"sourceId"`
}

type EntryRefresh struct {
	EntryID   string       `json:"entryId"`
	ChangeSeq string       `json:"changeSeq,omitempty"`
	Result    RefreshState `json:"result"`
}

type SourceRefresh struct {
	Entries []EntryRefresh `json:"entries"`
}

func refreshStateFrom(value sources.RefreshState) RefreshState {
	return RefreshState{
		State: value.State, Code: value.Code, LastAttempt: value.LastAttempt,
		LastSuccess: value.LastSuccess, Failures: value.Failures, Added: value.Added,
		Removed: value.Removed, Changed: value.Changed, Conflicts: value.Conflicts,
		MetadataChanged: value.MetadataChanged,
	}
}

func refreshStateTo(value RefreshState) sources.RefreshState {
	return sources.RefreshState{
		State: value.State, Code: value.Code, LastAttempt: value.LastAttempt,
		LastSuccess: value.LastSuccess, Failures: value.Failures, Added: value.Added,
		Removed: value.Removed, Changed: value.Changed, Conflicts: value.Conflicts,
		MetadataChanged: value.MetadataChanged,
	}
}

func (s *SourceService) readGraph(ctx context.Context, sourceID string) (source.Reconciliation, error) {
	var graph source.Reconciliation
	encoded, err := s.workspace.workspace.ReadSourceGraph(ctx, sourceID)
	if err != nil || len(encoded) == 0 {
		return graph, err
	}
	defer clear(encoded)
	err = json.Unmarshal(encoded, &graph)
	return graph, err
}

func (s *SourceService) sourceGraph(ctx context.Context, sourceID, replacing string, payload []byte) ([]byte, source.Reconciliation, error) {
	return s.useCase.Graph(ctx, sourceID, replacing, payload)
}

func (s *SourceService) RefreshEntry(ctx context.Context, request EntryRequest) Result[EntryRefresh] {
	if !validUUID(request.EntryID) {
		return problemKey[EntryRefresh]("INVALID_INPUT", "err.sourcerefresh.invalidInput", nil)
	}
	result, err := s.useCase.RefreshEntry(ctx, request.EntryID)
	if err != nil {
		s.logRefreshFailure(ctx, request.EntryID, sources.Code(err))
		return refreshProblem[EntryRefresh](err)
	}
	return success(entryRefreshFrom(result))
}

func entryRefreshFrom(result sources.RefreshResult) EntryRefresh {
	entry := EntryRefresh{EntryID: result.EntryID, Result: refreshStateFrom(result.Refresh)}
	if result.Sequence != 0 {
		entry.ChangeSeq = strconv.FormatInt(result.Sequence, 10)
	}
	return entry
}

// refreshProblem maps one use-case failure onto the existing RPC code and the
// dictionary key the transport has always rendered for that failure.
func refreshProblem[T any](err error) Result[T] {
	switch {
	case errors.Is(err, sources.ErrSourceBusy):
		return problemKey[T]("SOURCE_BUSY", "err.sourcerefresh.sourceBusy", nil)
	case errors.Is(err, sources.ErrRequestCancelled):
		return problemKey[T]("SOURCE_REQUEST_CANCELLED", "err.sourcerefresh.sourceRequestCancelled", nil)
	case errors.Is(err, sources.ErrNotFound):
		return problemKey[T]("NOT_FOUND", "err.sourcerefresh.notFound", nil)
	case errors.Is(err, sources.ErrStaticInputUnsupported):
		return problemKey[T]("INVALID_INPUT", "err.sourcerefresh.staticInputUnsupported", nil)
	case errors.Is(err, sources.ErrRevisionConflict):
		return problemKey[T]("REVISION_CONFLICT", "err.sourcerefresh.revisionConflict", nil)
	case errors.Is(err, sources.ErrEntryReadFailed):
		return problemKey[T]("SOURCE_READ_FAILED", "err.sourcerefresh.entryReadFailed", nil)
	case errors.Is(err, sources.ErrAssociationReadFailed):
		return problemKey[T]("SOURCE_READ_FAILED", "err.sourcerefresh.associationReadFailed", nil)
	case errors.Is(err, sources.ErrAssociationUpdateFailed):
		return problemKey[T]("INTERNAL_ERROR", "err.sourcerefresh.associationUpdateFailed", nil)
	case errors.Is(err, sources.ErrSourceSaveFailed):
		return problemKey[T]("SOURCE_SAVE_FAILED", "err.sourcerefresh.sourceSaveFailed", nil)
	case errors.Is(err, sources.ErrSourceReadFailed):
		return problemKey[T]("SOURCE_READ_FAILED", "err.sourcerefresh.sourceReadFailed", nil)
	default:
		return problemKey[T]("INTERNAL_ERROR", "err.sourcerefresh.internalError", nil)
	}
}

// logRefreshFailure records a failed refresh. The entry it reports is read under
// the workspace lock and the subject name is resolved there too: a restore can
// replace the database between the read and the name lookup, which would
// otherwise report a source from a workspace that no longer exists.
func (s *SourceService) logRefreshFailure(ctx context.Context, entryID, code string) {
	s.workspace.mu.Lock()
	entry, err := s.workspace.workspace.SourceEntry(context.WithoutCancel(ctx), entryID)
	sourceID, subject := "", ""
	if err == nil {
		sourceID = entry.SourceID
		subject = s.sourceDisplayName(ctx, sourceID)
	}
	s.workspace.mu.Unlock()
	failed := activityEntry("warning", "source", "activity.source.refreshFailed", "", nil)
	failed.Detail, failed.Code = activityDetail(code), code
	failed.SubjectID, failed.Subject = sourceID, subject
	s.workspace.upsertActivity(failed)
}

func (s *SourceService) RefreshSource(ctx context.Context, request SourceRequest) Result[SourceRefresh] {
	if !validUUID(request.SourceID) {
		return problemKey[SourceRefresh]("INVALID_INPUT", "err.sourcerefresh.sourceIDInvalid", nil)
	}
	results, err := s.useCase.RefreshSource(ctx, request.SourceID)
	if err != nil {
		return refreshProblem[SourceRefresh](err)
	}
	entries := make([]EntryRefresh, 0, len(results))
	for _, result := range results {
		entries = append(entries, entryRefreshFrom(result))
	}
	return success(SourceRefresh{Entries: entries})
}

func (s *SourceService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	ctx, s.stop = context.WithCancel(ctx)
	s.stopped = make(chan struct{})
	go func() {
		defer close(s.stopped)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for ctx.Err() == nil {
			s.refreshDueEntries(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return nil
}

func (s *SourceService) ServiceShutdown() error {
	s.prepareShutdown()
	waitShutdown(s.stopped, 2*time.Second)
	return nil
}

// prepareShutdown stops the refresh loop and drops the pending import without
// waiting for it, so quitting never holds the workspace lock against a refresh
// that is still reading a source.
func (s *SourceService) prepareShutdown() {
	if s.stop != nil {
		s.stop()
	}
	s.useCase.ClearPending()
}

func (s *SourceService) refreshDueEntries(ctx context.Context) {
	due, err := s.useCase.DueEntries(ctx, sources.RefreshConcurrency, time.Now())
	if err != nil || len(due) == 0 {
		return
	}
	var pending sync.WaitGroup
	for _, entryID := range due {
		entryID := entryID
		pending.Go(func() { s.useCase.RefreshEntry(ctx, entryID) })
	}
	pending.Wait()
}

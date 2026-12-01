package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/text/unicode/norm"

	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/domain/source"
	"relayloom/internal/infrastructure/sqlite"
)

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
	prior, err := s.readGraph(ctx, sourceID)
	if err != nil {
		return nil, source.Reconciliation{}, err
	}
	entries, err := s.workspace.workspace.SourceEntries(ctx, sourceID, false)
	if err != nil {
		return nil, source.Reconciliation{}, err
	}
	key, err := s.workspace.workspace.SourceRequestKey(ctx)
	if err != nil {
		return nil, source.Reconciliation{}, err
	}
	defer clear(key)
	var observations []source.Observation
	appendEntry := func(id string, encoded []byte) error {
		var saved storedSourceInput
		if err := json.Unmarshal(encoded, &saved); err != nil {
			return err
		}
		for _, row := range saved.Input.Records {
			if row.Connection == nil || row.State != source.Complete {
				continue
			}
			fingerprint, err := source.ConnectionFingerprint(key, *row.Connection)
			if err != nil {
				return err
			}
			observations = append(observations, source.Observation{
				EntryID: id, Index: row.Index, Name: norm.NFC.String(row.Name), Fingerprint: fingerprint,
			})
		}
		return nil
	}
	for _, entry := range entries {
		if entry.ID == replacing {
			continue
		}
		value, err := s.workspace.workspace.ReadSourceInput(ctx, entry.ID)
		if err != nil {
			return nil, source.Reconciliation{}, err
		}
		err = appendEntry(entry.ID, value)
		clear(value)
		if err != nil {
			return nil, source.Reconciliation{}, err
		}
	}
	if len(payload) != 0 {
		if err := appendEntry(replacing, payload); err != nil {
			return nil, source.Reconciliation{}, err
		}
	}
	graph, err := source.Reconcile(prior.State, observations, func() (string, error) {
		id, err := uuid.NewRandom()
		return id.String(), err
	})
	if err != nil {
		return nil, source.Reconciliation{}, err
	}
	encoded, err := json.Marshal(graph)
	return encoded, graph, err
}

func (s *SourceService) RefreshEntry(ctx context.Context, request EntryRequest) Result[EntryRefresh] {
	if !validUUID(request.EntryID) {
		return problemKey[EntryRefresh]("INVALID_INPUT", "err.sourcerefresh.invalidInput", nil)
	}
	result := s.refreshEntry(ctx, request.EntryID)
	if result.Error != nil {
		s.logRefreshFailure(ctx, request.EntryID, result.Error.Code)
	}
	return result
}

func (s *SourceService) logRefreshFailure(ctx context.Context, entryID, code string) {
	s.workspace.mu.Lock()
	entry, err := s.workspace.workspace.SourceEntry(context.WithoutCancel(ctx), entryID)
	s.workspace.mu.Unlock()
	sourceID, subject := "", ""
	if err == nil {
		sourceID = entry.SourceID
		subject = s.sourceDisplayName(ctx, sourceID)
	}
	failed := activityEntry("warning", "source", "activity.source.refreshFailed", "", nil)
	failed.Detail, failed.Code = activityDetail(code), code
	failed.SubjectID, failed.Subject = sourceID, subject
	s.workspace.upsertActivity(failed)
}

func (s *SourceService) RefreshSource(ctx context.Context, request SourceRequest) Result[SourceRefresh] {
	if !validUUID(request.SourceID) {
		return problemKey[SourceRefresh]("INVALID_INPUT", "err.sourcerefresh.invalidInput2", nil)
	}
	s.workspace.mu.Lock()
	list, err := s.workspace.workspace.SourceEntries(ctx, request.SourceID, true)
	s.workspace.mu.Unlock()
	if err != nil {
		return problemKey[SourceRefresh]("SOURCE_READ_FAILED", "err.sourcerefresh.sourceReadFailed", nil)
	}
	result := SourceRefresh{Entries: make([]EntryRefresh, 0, len(list))}
	for _, entry := range list {
		if ctx.Err() != nil {
			break
		}
		refreshed := s.refreshEntry(ctx, entry.ID)
		if refreshed.OK {
			result.Entries = append(result.Entries, *refreshed.Data)
		} else {
			s.logRefreshFailure(ctx, entry.ID, refreshed.Error.Code)
			result.Entries = append(result.Entries, EntryRefresh{
				EntryID: entry.ID, Result: RefreshState{State: "failed", Code: refreshed.Error.Code},
			})
		}
	}
	return success(result)
}

type refreshSnapshot struct {
	entry      sqlite.SourceEntryRef
	input      storedSourceInput
	digest     [sha256.Size]byte
	key        []byte
	generation uint64
}

func (s *SourceService) loadRefresh(ctx context.Context, entryID string) (refreshSnapshot, error) {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	var snapshot refreshSnapshot
	entry, err := s.workspace.workspace.SourceEntry(ctx, entryID)
	if err != nil {
		return snapshot, err
	}
	snapshot.entry = entry
	snapshot.generation = s.workspace.generation
	bytes, err := s.workspace.workspace.ReadSourceInput(ctx, entryID)
	if err != nil {
		return snapshot, err
	}
	defer clear(bytes)
	snapshot.digest = sha256.Sum256(bytes)
	if err := json.Unmarshal(bytes, &snapshot.input); err != nil {
		return snapshot, err
	}
	if snapshot.input.Profile != nil {
		snapshot.key, err = s.workspace.workspace.SourceRequestKey(ctx)
	}
	return snapshot, err
}

func (s *SourceService) refreshEntry(ctx context.Context, entryID string) Result[EntryRefresh] {
	s.refreshMu.Lock()
	busy := s.refreshing[entryID]
	if !busy {
		s.refreshing[entryID] = true
	}
	s.refreshMu.Unlock()
	if busy {
		return problemKey[EntryRefresh]("SOURCE_BUSY", "err.sourcerefresh.sourceBusy", nil)
	}
	defer func() {
		s.refreshMu.Lock()
		delete(s.refreshing, entryID)
		s.refreshMu.Unlock()
	}()
	select {
	case s.refreshSlots <- struct{}{}:
		defer func() { <-s.refreshSlots }()
	case <-ctx.Done():
		return problemKey[EntryRefresh]("SOURCE_REQUEST_CANCELLED", "err.sourcerefresh.sourceRequestCancelled", nil)
	}
	snapshot, err := s.loadRefresh(ctx, entryID)
	if errors.Is(err, sql.ErrNoRows) {
		return problemKey[EntryRefresh]("NOT_FOUND", "err.sourcerefresh.notFound", nil)
	}
	if err != nil {
		return problemKey[EntryRefresh]("SOURCE_READ_FAILED", "err.sourcerefresh.sourceReadFailed2", nil)
	}
	if snapshot.input.Profile == nil || snapshot.entry.Kind != "url" {
		return problemKey[EntryRefresh]("INVALID_INPUT", "err.sourcerefresh.invalidInput3", nil)
	}
	defer clear(snapshot.key)
	active := snapshot.input
	fetched := s.fetcher.Fetch(ctx, snapshot.key, *active.Profile, active.Validators)
	if ctx.Err() != nil {
		return problemKey[EntryRefresh]("SOURCE_REQUEST_CANCELLED", "err.sourcerefresh.sourceRequestCancelled2", nil)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	active.Refresh = RefreshState{State: "unchanged", LastAttempt: now, LastSuccess: now}
	if fetched.Code != "" {
		active.Refresh.State, active.Refresh.Code = "failed", fetched.Code
		active.Refresh.LastSuccess = snapshot.input.Refresh.LastSuccess
		active.Refresh.Failures = min(snapshot.input.Refresh.Failures+1, 10)
	}
	if fetched.Unchanged {
		if !reflect.ValueOf(fetched.Metadata).IsZero() {
			active.Metadata = mergeMetadata(active.Metadata, fetched.Metadata)
		}
	} else if fetched.Input.Usable {
		active.Input, active.Validators, active.Metadata = fetched.Input, fetched.Validators, fetched.Metadata
		if !bytes.Equal(active.Input.Raw, snapshot.input.Input.Raw) {
			active.Refresh.State = "updated"
		}
	}
	active.Refresh.MetadataChanged = !reflect.DeepEqual(active.Metadata, snapshot.input.Metadata)
	if active.Refresh.MetadataChanged {
		active.Refresh.State = "updated"
	}
	return s.saveRefresh(ctx, snapshot, active)
}

func (s *SourceService) saveRefresh(ctx context.Context, initial refreshSnapshot, active storedSourceInput) Result[EntryRefresh] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	entry := initial.entry
	current, err := s.workspace.workspace.ReadSourceInput(ctx, entry.ID)
	defer clear(current)
	if err != nil || initial.generation != s.workspace.generation || sha256.Sum256(current) != initial.digest {
		return problemKey[EntryRefresh]("REVISION_CONFLICT", "err.sourcerefresh.revisionConflict", nil)
	}
	var graph []byte
	var state source.IdentityState
	var prior source.Reconciliation
	if active.Refresh.State != "failed" && !bytes.Equal(active.Input.Raw, initial.input.Input.Raw) {
		prior, err = s.readGraph(ctx, entry.SourceID)
		if err != nil {
			return problemKey[EntryRefresh]("SOURCE_READ_FAILED", "err.sourcerefresh.sourceReadFailed3", nil)
		}
		payload, err := json.Marshal(active)
		if err != nil {
			return problemKey[EntryRefresh]("INTERNAL_ERROR", "err.sourcerefresh.internalError", nil)
		}
		reconciled, result, err := s.sourceGraph(ctx, entry.SourceID, entry.ID, payload)
		clear(payload)
		if err != nil {
			return problemKey[EntryRefresh]("INTERNAL_ERROR", "err.sourcerefresh.internalError2", nil)
		}
		graph, state = reconciled, result.State
		active.Refresh.Added, active.Refresh.Removed = result.Added, result.Removed
		active.Refresh.Changed, active.Refresh.Conflicts = result.Changed, result.Conflicts
	}
	payload, err := json.Marshal(active)
	if err != nil {
		return problemKey[EntryRefresh]("INTERNAL_ERROR", "err.sourcerefresh.internalError3", nil)
	}
	defer clear(payload)
	seq, err := s.workspace.workspace.CommitSourceRefresh(ctx, sqlite.SourceEntryImport{
		SourceID: entry.SourceID, EntryID: entry.ID, Payload: payload, Graph: graph, Identity: state,
	})
	if err != nil {
		return problemKey[EntryRefresh]("SOURCE_SAVE_FAILED", "err.sourcerefresh.sourceSaveFailed", nil)
	}
	if graph != nil && s.workspace.autoDetection != nil {
		s.workspace.autoDetection(ctx, entry.SourceID, sourceIdentityDelta{prior.State, state})
	}
	result := EntryRefresh{EntryID: entry.ID, ChangeSeq: strconv.FormatInt(seq, 10), Result: active.Refresh}
	subject := s.sourceDisplayName(ctx, entry.SourceID)
	switch active.Refresh.State {
	case "failed":
		failed := activityEntry("warning", "source", "activity.source.refreshFailed", "", nil)
		failed.Detail, failed.Code = activityDetail(active.Refresh.Code), active.Refresh.Code
		failed.SubjectID, failed.Subject = entry.SourceID, subject
		s.workspace.upsertActivity(failed)
	case "updated":
		updated := activityEntry("info", "source", "activity.source.updated", "activity.source.updatedDetail", map[string]string{
			"added": strconv.Itoa(active.Refresh.Added), "removed": strconv.Itoa(active.Refresh.Removed),
			"changed": strconv.Itoa(active.Refresh.Changed),
		})
		updated.SubjectID, updated.Subject = entry.SourceID, subject
		s.workspace.upsertActivity(updated)
	default:
		unchanged := activityEntry("info", "source", "activity.source.unchanged", "activity.source.unchangedDetail", nil)
		unchanged.SubjectID, unchanged.Subject = entry.SourceID, subject
		s.workspace.upsertActivity(unchanged)
	}
	if app := application.Get(); app != nil {
		app.Event.Emit("source.refresh.changed", ChangeEvent{
			Type: "source.refresh.changed", Seq: result.ChangeSeq, SubjectKind: "source", SubjectID: entry.SourceID,
		})
	}
	return success(result)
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
	if s.stop != nil {
		s.stop()
		<-s.stopped
	}
	s.mu.Lock()
	s.clearImport()
	s.mu.Unlock()
	return nil
}

func (s *SourceService) refreshDueEntries(ctx context.Context) {
	s.workspace.mu.Lock()
	settings, err := s.workspace.workspace.Settings(ctx)
	runtime, runtimeErr := loadRuntimeSettings(ctx, s.workspace.workspace)
	list, listErr := s.workspace.workspace.SourceEntries(ctx, "", true)
	s.workspace.mu.Unlock()
	if err != nil || listErr != nil || runtimeErr != nil || runtime.AutoRefreshDisabled {
		return
	}
	var pending sync.WaitGroup
	scheduled := 0
	for _, entry := range list {
		if ctx.Err() != nil {
			break
		}
		snapshot, err := s.loadRefresh(ctx, entry.ID)
		clear(snapshot.key)
		if err != nil || !dueForRefresh(entry.ID, snapshot.input.Refresh, settings.RefreshMinutes, time.Now()) {
			continue
		}
		pending.Go(func() { s.refreshEntry(ctx, entry.ID) })
		// Limit scheduled work in each pass. Entries that remain due are
		// picked up by the next tick.
		scheduled++
		if scheduled == cap(s.refreshSlots) {
			break
		}
	}
	pending.Wait()
}

func mergeMetadata(current, update sourceinput.ServiceMetadata) sourceinput.ServiceMetadata {
	if update.Upload != nil {
		current.Upload = update.Upload
	}
	if update.Download != nil {
		current.Download = update.Download
	}
	if update.Total != nil {
		current.Total = update.Total
	}
	if update.Expires != nil {
		current.Expires = update.Expires
	}
	return current
}

func dueForRefresh(entryID string, status RefreshState, minutes int, now time.Time) bool {
	last, err := time.Parse(time.RFC3339Nano, status.LastAttempt)
	if err != nil {
		return true
	}
	minutes = min(minutes, 52560000)
	delay := time.Duration(minutes) * time.Minute
	if status.Failures > 0 {
		delay = min(delay, time.Minute*time.Duration(1<<min(status.Failures, 10)))
	}
	digest := sha256.Sum256([]byte(entryID))
	return !now.Before(last.Add(delay + time.Duration(digest[0]%61)*time.Second))
}

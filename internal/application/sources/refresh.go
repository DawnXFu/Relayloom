package sources

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"relayloom/internal/domain/source"
)

// RefreshConcurrency bounds concurrent entry refreshes in one workspace. The
// scheduled pass also uses it as its per-tick limit.
const RefreshConcurrency = 4

type refreshSnapshot struct {
	entry  Entry
	state  EntryState
	digest [sha256.Size]byte
	key    []byte
	epoch  uint64
}

func (s *Service) beginRefresh(entryID string) bool {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	if s.refreshing[entryID] {
		return false
	}
	s.refreshing[entryID] = true
	return true
}

func (s *Service) endRefresh(entryID string) {
	s.refreshMu.Lock()
	delete(s.refreshing, entryID)
	s.refreshMu.Unlock()
}

func (s *Service) loadRefresh(ctx context.Context, entryID string) (refreshSnapshot, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	var snapshot refreshSnapshot
	entry, err := s.ports.SourceEntry(ctx, entryID)
	if err != nil {
		return snapshot, err
	}
	snapshot.entry = entry
	snapshot.epoch = s.ports.Epoch()
	encoded, err := s.ports.ReadSourceInput(ctx, entryID)
	if err != nil {
		return snapshot, err
	}
	defer clear(encoded)
	snapshot.digest = sha256.Sum256(encoded)
	if err := json.Unmarshal(encoded, &snapshot.state); err != nil {
		return snapshot, err
	}
	if snapshot.state.Profile != nil {
		snapshot.key, err = s.ports.SourceRequestKey(ctx)
	}
	return snapshot, err
}

// RefreshEntry refetches one remote entry and commits it under the same
// read-check-write lock the rest of the workspace uses. A failed fetch still
// persists the failed status and keeps the last valid snapshot.
func (s *Service) RefreshEntry(ctx context.Context, entryID string) (RefreshResult, error) {
	if !s.beginRefresh(entryID) {
		return RefreshResult{}, ErrSourceBusy
	}
	defer s.endRefresh(entryID)
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return RefreshResult{}, ErrRequestCancelled
	}
	snapshot, err := s.loadRefresh(ctx, entryID)
	if errors.Is(err, ErrNotFound) {
		return RefreshResult{}, ErrNotFound
	}
	if err != nil {
		return RefreshResult{}, ErrEntryReadFailed
	}
	if snapshot.state.Profile == nil || snapshot.entry.Kind != "url" {
		return RefreshResult{}, ErrStaticInputUnsupported
	}
	defer clear(snapshot.key)
	if s.fetcher == nil {
		return RefreshResult{}, ErrInternal
	}
	active := snapshot.state
	fetched := s.fetcher.Fetch(ctx, snapshot.key, *active.Profile, active.Validators)
	if ctx.Err() != nil {
		return RefreshResult{}, ErrRequestCancelled
	}
	attempt := s.now().UTC().Format(time.RFC3339Nano)
	active.Refresh = RefreshState{State: "unchanged", LastAttempt: attempt, LastSuccess: attempt}
	if fetched.Code != "" {
		active.Refresh.State, active.Refresh.Code = "failed", fetched.Code
		active.Refresh.LastSuccess = snapshot.state.Refresh.LastSuccess
		active.Refresh.Failures = min(snapshot.state.Refresh.Failures+1, 10)
	}
	if fetched.Unchanged {
		if !reflect.ValueOf(fetched.Metadata).IsZero() {
			active.Metadata = mergeMetadata(active.Metadata, fetched.Metadata)
		}
	} else if fetched.Input.Usable {
		active.Input, active.Validators, active.Metadata = fetched.Input, fetched.Validators, fetched.Metadata
		if !bytes.Equal(active.Input.Raw, snapshot.state.Input.Raw) {
			active.Refresh.State = "updated"
		}
	}
	active.Refresh.MetadataChanged = !reflect.DeepEqual(active.Metadata, snapshot.state.Metadata)
	if active.Refresh.MetadataChanged {
		active.Refresh.State = "updated"
	}
	return s.saveRefresh(ctx, snapshot, active)
}

func (s *Service) saveRefresh(ctx context.Context, initial refreshSnapshot, active EntryState) (RefreshResult, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	entry := initial.entry
	current, err := s.ports.ReadSourceInput(ctx, entry.ID)
	defer clear(current)
	if err != nil || initial.epoch != s.ports.Epoch() || sha256.Sum256(current) != initial.digest {
		return RefreshResult{}, ErrRevisionConflict
	}
	var graph []byte
	var state source.IdentityState
	var prior source.Reconciliation
	if active.Refresh.State != "failed" && !bytes.Equal(active.Input.Raw, initial.state.Input.Raw) {
		prior, err = s.readGraph(ctx, entry.SourceID)
		if err != nil {
			return RefreshResult{}, ErrAssociationReadFailed
		}
		payload, err := json.Marshal(active)
		if err != nil {
			return RefreshResult{}, ErrInternal
		}
		reconciled, result, err := s.Graph(ctx, entry.SourceID, entry.ID, payload)
		clear(payload)
		if err != nil {
			return RefreshResult{}, ErrAssociationUpdateFailed
		}
		graph, state = reconciled, result.State
		active.Refresh.Added, active.Refresh.Removed = result.Added, result.Removed
		active.Refresh.Changed, active.Refresh.Conflicts = result.Changed, result.Conflicts
	}
	payload, err := json.Marshal(active)
	if err != nil {
		return RefreshResult{}, ErrInternal
	}
	defer clear(payload)
	sequence, err := s.ports.CommitRefresh(ctx, RefreshCommit{
		SourceID: entry.SourceID, EntryID: entry.ID, Payload: payload, Graph: graph, Identity: state,
	})
	if err != nil {
		return RefreshResult{}, ErrSourceSaveFailed
	}
	if graph != nil {
		s.notifyDetection(ctx, entry.SourceID, prior.State, state)
	}
	result := RefreshResult{EntryID: entry.ID, Sequence: sequence, Refresh: active.Refresh}
	name, _ := s.ports.SourceName(ctx, entry.SourceID)
	if s.effects != nil {
		s.effects.Refreshed(ctx, entry.SourceID, name, active.Refresh)
		s.effects.RefreshChanged(ctx, entry.SourceID, sequence)
	}
	return result, nil
}

// RefreshSource refreshes every URL entry of one source in order. A per-entry
// failure becomes a failed result and one activity record; the batch itself
// still succeeds, matching the existing RPC contract.
func (s *Service) RefreshSource(ctx context.Context, sourceID string) ([]RefreshResult, error) {
	s.lock.Lock()
	entries, err := s.ports.SourceEntries(ctx, sourceID, true)
	s.lock.Unlock()
	if err != nil {
		return nil, ErrSourceReadFailed
	}
	results := make([]RefreshResult, 0, len(entries))
	for _, entry := range entries {
		if ctx.Err() != nil {
			break
		}
		refreshed, err := s.RefreshEntry(ctx, entry.ID)
		if err != nil {
			code := Code(err)
			results = append(results, RefreshResult{EntryID: entry.ID, Refresh: RefreshState{State: "failed", Code: code}})
			if s.effects != nil {
				s.effects.RefreshFailure(ctx, entry.ID, code)
			}
			continue
		}
		results = append(results, refreshed)
	}
	return results, nil
}

// DueEntries lists at most limit entries whose stored status is due, under one
// workspace lock section with the policy read. A disabled policy or any read
// failure yields no work, as the scheduled pass always has.
func (s *Service) DueEntries(ctx context.Context, limit int, now time.Time) ([]string, error) {
	if limit <= 0 {
		limit = RefreshConcurrency
	}
	s.lock.Lock()
	defer s.lock.Unlock()
	policy, err := s.ports.RefreshPolicy(ctx)
	if err != nil || policy.Disabled {
		return nil, nil
	}
	entries, err := s.ports.SourceEntries(ctx, "", true)
	if err != nil {
		return nil, nil
	}
	due := make([]string, 0, limit)
	for _, entry := range entries {
		if ctx.Err() != nil {
			break
		}
		encoded, err := s.ports.ReadSourceInput(ctx, entry.ID)
		if err != nil {
			continue
		}
		var state EntryState
		decodeErr := json.Unmarshal(encoded, &state)
		clear(encoded)
		if decodeErr != nil {
			continue
		}
		if !dueForRefresh(entry.ID, state.Refresh, policy.IntervalMinutes, now) {
			continue
		}
		due = append(due, entry.ID)
		if len(due) == limit {
			break
		}
	}
	return due, nil
}

func mergeMetadata(current, update ServiceMetadata) ServiceMetadata {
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

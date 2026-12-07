package sources

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"relayloom/internal/domain/source"
)

// importTokenLifetime is how long a preview may be confirmed.
const importTokenLifetime = 5 * time.Minute

type pendingImport struct {
	token   string
	expires time.Time
	value   ImportCommit
}

// ResetPending drops an unconfirmed import and waits for any in-flight
// confirmation. A new preview does this before it starts so a previous token can
// never be confirmed against the new intake.
func (s *Service) ResetPending() {
	s.importMu.Lock()
	s.clearPendingLocked()
	s.importMu.Unlock()
}

// ClearPending drops an unconfirmed import without waiting for an in-flight
// confirmation, so shutdown never blocks behind one.
func (s *Service) ClearPending() {
	if s.importMu.TryLock() {
		s.clearPendingLocked()
		s.importMu.Unlock()
	}
}

func (s *Service) clearPendingLocked() {
	if s.pending != nil {
		clear(s.pending.value.Payload)
		s.pending = nil
	}
}

// PreviewImport validates nothing about transport input; it summarizes the
// parsed input, gives a URL intake its initial refresh state, and stores the
// confirmable source/entry identity with its revision snapshot.
func (s *Service) PreviewImport(ctx context.Context, request PreviewRequest) (Preview, error) {
	s.ResetPending()

	preview := summarizeImport(request.State.Input)
	if !request.State.Input.Usable {
		return preview, nil
	}
	state := request.State
	if state.Profile != nil {
		attempt := s.now().UTC().Format(time.RFC3339Nano)
		state.Refresh = RefreshState{State: "updated", LastAttempt: attempt, LastSuccess: attempt}
	}
	token, err := s.allocateID()
	if err != nil {
		return Preview{}, ErrPreviewAllocateFailed
	}
	sourceID, err := s.allocateID()
	if err != nil {
		return Preview{}, ErrPreviewAllocateFailed
	}
	entryID, err := s.allocateID()
	if err != nil {
		return Preview{}, ErrPreviewAllocateFailed
	}
	payload, err := json.Marshal(state)
	if err != nil {
		return Preview{}, ErrPreviewSaveFailed
	}
	preview.Token = token
	s.importMu.Lock()
	defer s.importMu.Unlock()
	s.pending = &pendingImport{
		token:   token,
		expires: s.now().Add(importTokenLifetime),
		value: ImportCommit{
			SourceID: sourceID, EntryID: entryID, Name: request.Name, Kind: request.Kind,
			Payload: payload, Revision: request.Revision,
		},
	}
	return preview, nil
}

func (s *Service) allocateID() (string, error) {
	if s.newID == nil {
		return "", errors.New("sources: no identity allocator")
	}
	return s.newID()
}

func summarizeImport(input source.Input) Preview {
	result := Preview{Format: input.Format, Code: input.Code}
	for _, record := range input.Records {
		switch record.State {
		case source.Complete:
			result.CompleteCount++
		case source.NonNode:
			result.OtherCount++
		default:
			result.IssueCount++
		}
	}
	return result
}

// CommitImport writes the pending import exactly once. A repeated confirmation
// whose entry still exists returns the original receipt; an expired or unknown
// token is stale. Detection runs once, inside the workspace lock, and the
// activity and events run after it.
func (s *Service) CommitImport(ctx context.Context, token string) (Receipt, error) {
	s.importMu.Lock()
	defer s.importMu.Unlock()

	if token != "" && token == s.lastToken {
		s.lock.Lock()
		exists, err := s.ports.HasSourceEntry(ctx, s.last.EntryID)
		s.lock.Unlock()
		if err != nil {
			return Receipt{}, ErrLastImportVerifyFailed
		}
		if exists {
			return s.last, nil
		}
	}
	if s.pending == nil || s.pending.token != token || !s.now().Before(s.pending.expires) {
		return Receipt{}, ErrStaleConfirmation
	}

	value := s.pending.value
	s.lock.Lock()
	graph, related, err := s.Graph(ctx, value.SourceID, value.EntryID, value.Payload)
	var sequence int64
	if err == nil {
		value.Graph, value.Identity = graph, related.State
		sequence, err = s.ports.CommitImport(ctx, value)
		if err == nil {
			s.notifyDetection(ctx, value.SourceID, source.IdentityState{}, related.State)
		}
	}
	s.lock.Unlock()

	if errors.Is(err, ErrRevisionConflict) {
		s.clearPendingLocked()
		return Receipt{}, ErrStaleWorkspacePreview
	}
	if err != nil {
		if s.effects != nil {
			s.effects.ImportFailed(ctx, value.SourceID, value.Name, "IMPORT_FAILED")
		}
		return Receipt{}, ErrImportFailed
	}

	receipt := Receipt{SourceID: value.SourceID, EntryID: value.EntryID, Sequence: sequence}
	s.lastToken = token
	s.last = receipt
	nodes := 0
	for _, definition := range related.State.Definitions {
		if definition.Present {
			nodes++
		}
	}
	if s.effects != nil {
		s.effects.Imported(ctx, receipt.SourceID, value.Name, nodes)
	}
	s.clearPendingLocked()
	if s.effects != nil {
		s.effects.DefinitionChanged(ctx, receipt.SourceID, receipt.Sequence)
	}
	return receipt, nil
}

package detection

import (
	"context"
	"errors"
	"slices"
	"strings"

	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/protocol"
	"relayloom/internal/domain/source"
)

// defaultEndpointID is the one effective endpoint every planned probe uses. The
// id stays readable in stored task inputs, so legacy clients that still send it
// keep working.
const defaultEndpointID = "default"

// probeCeiling bounds how many probes one task may plan, so a malformed request
// cannot enqueue an unbounded batch.
const probeCeiling = 32000

// Enqueue validates one detection request, plans its definitions and records a
// queued task. A repeated request id answers the task already stored instead of
// queueing a second batch.
func (s *Service) Enqueue(ctx context.Context, request Request) (Task, *Failure) {
	if s.gate.Busy() {
		return Task{}, failure(FailureBusy)
	}
	s.lock.Lock()
	defer s.lock.Unlock()
	return s.enqueue(ctx, request, nil)
}

// Retry queues a finished task again under a new request id.
func (s *Service) Retry(ctx context.Context, taskID, requestID string) (Task, *Failure) {
	if s.gate.Busy() {
		return Task{}, failure(FailureBusy)
	}
	s.lock.Lock()
	defer s.lock.Unlock()
	task, inputs, err := s.ports.ReadTask(ctx, taskID, false)
	if err != nil {
		return Task{}, failure(FailureTaskNotFound)
	}
	switch task.State {
	case StateFailed, StateCancelled, StateInterrupted:
	default:
		return Task{}, failure(FailureRetryState)
	}
	inputs.Request.RequestID = requestID
	return s.enqueue(ctx, inputs.Request, nil)
}

// Cancel marks a pending task cancelled, releases its kernel reservation and
// stops the probe it started, if any.
func (s *Service) Cancel(ctx context.Context, taskID string) (Task, *Failure) {
	s.lock.Lock()
	defer s.lock.Unlock()
	task, _, err := s.ports.ReadTask(ctx, taskID, false)
	if err != nil {
		return Task{}, failure(FailureTaskNotFound)
	}
	previous := task.State
	if previous != StateQueued && previous != StateRunning {
		return Task{}, failure(FailureCancelState)
	}
	task.State, task.Reason, task.FinishedAt = StateCancelled, CodeCancelled, s.stamp()
	if err := s.ports.UpdateTask(ctx, task, previous); err != nil {
		return Task{}, failure(FailureTaskUpdate)
	}
	if release := s.takePendingFor(task.ID); release != nil {
		release()
	}
	if id, cancel := s.activeTask(); id == task.ID && cancel != nil {
		cancel()
	}
	s.changed(ctx, StageCancelled, task, nil)
	return task, nil
}

// List reports the stored tasks of one state, newest first unless the state is
// queued. An empty state lists every task.
func (s *Service) List(ctx context.Context, state string, limit int) ([]Task, *Failure) {
	s.lock.Lock()
	defer s.lock.Unlock()
	tasks, err := s.ports.ListTasks(ctx, state, limit)
	if err != nil {
		return nil, failure(FailureTaskList)
	}
	return tasks, nil
}

// EnqueueAutomatic queues a source detection after an import or refresh changed
// one or more definitions. The caller holds the workspace lock, so the request
// joins the same critical section as the commit that produced it.
//
// The kernel reservation is held by whatever task the refresh queued. A busy
// workspace records the refusal as a failed task instead of dropping it, so the
// activity log explains why the new definitions were not probed.
func (s *Service) EnqueueAutomatic(ctx context.Context, sourceID string, prior, next source.IdentityState) {
	changed := changedDefinitions(prior, next)
	if len(changed) == 0 {
		return
	}
	id, err := s.newID()
	if err != nil {
		return
	}
	request := Request{Scope: "source", SubjectID: sourceID, RequestID: id}
	task, failed := s.enqueue(ctx, request, changed)
	if failed == nil || failed.Kind != FailureBusy {
		return
	}
	task = Task{ID: id, Kind: "detection", Scope: "source", SubjectID: sourceID, State: StateFailed,
		Reason: CodeBusy, Diagnostics: []string{CodeBusy}, FinishedAt: s.stamp()}
	if err := s.ports.PutTask(ctx, task, Inputs{Request: request}); err != nil {
		return
	}
	s.changed(ctx, StageSkipped, task, nil)
}

// changedDefinitions lists the definitions an import or refresh added or moved,
// keyed by definition id.
func changedDefinitions(prior, next source.IdentityState) map[string]bool {
	before := make(map[string]string)
	for _, item := range prior.Definitions {
		if item.Present {
			before[item.ID] = item.Fingerprint
		}
	}
	changed := make(map[string]bool)
	for _, item := range next.Definitions {
		if item.Present && before[item.ID] != item.Fingerprint {
			changed[item.ID] = true
		}
	}
	return changed
}

// enqueue plans one request. The caller holds the workspace lock and owns the
// kernel reservation the returned release function frees.
func (s *Service) enqueue(ctx context.Context, request Request, limitDefinitions map[string]bool) (Task, *Failure) {
	release, ok := s.gate.TryLock()
	if !ok {
		return Task{}, failure(FailureBusy)
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	scope := Scope{Scope: request.Scope, SubjectID: request.SubjectID}
	if !validScope(scope) || len(request.RequestID) == 0 || len(request.RequestID) > 128 || len(request.EndpointIDs) > 16 ||
		strings.ContainsFunc(request.RequestID, func(c rune) bool { return c < 33 || c > 126 }) {
		return Task{}, failure(FailureInvalidRequest)
	}
	old, prior, err := s.ports.ReadTask(ctx, request.RequestID, true)
	if err == nil {
		if prior.Request.Scope != request.Scope || prior.Request.SubjectID != request.SubjectID || !slices.Equal(prior.Request.EndpointIDs, request.EndpointIDs) {
			return Task{}, failure(FailureRevisionConflict)
		}
		return old, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return Task{}, failure(FailureRequestRead)
	}
	endpoint, err := s.ports.Endpoint(ctx)
	if err != nil {
		return Task{}, failure(FailureWorkspace)
	}
	endpoints, ok := requestedEndpoints(endpoint, request.EndpointIDs)
	if !ok {
		return Task{}, failure(FailureEndpoint)
	}
	definitions, _, err := s.definitions(ctx, scope, false)
	if err != nil {
		return Task{}, failure(FailureSourceRead)
	}
	if limitDefinitions != nil {
		definitions = slices.DeleteFunc(definitions, func(item detection.Definition) bool { return !limitDefinitions[item.DefinitionID] })
	}
	if len(definitions) == 0 {
		return Task{}, failure(FailureNoDefinition)
	}
	total := len(definitions) * len(endpoints)
	if total > probeCeiling {
		return Task{}, failure(FailureLimit)
	}
	id, err := s.newID()
	if err != nil {
		return Task{}, failure(FailureInternal)
	}
	task := Task{ID: id, Kind: "detection", Scope: request.Scope, SubjectID: request.SubjectID, State: StateQueued, Total: total, Diagnostics: []string{}}
	if err := s.ports.PutTask(ctx, task, Inputs{Request: request, Definitions: definitions, Endpoints: endpoints}); err != nil {
		return Task{}, failure(FailureTaskSave)
	}
	s.reservePending(task.ID, release)
	release = nil // the worker or a queued cancellation now owns the reservation
	s.changed(ctx, StageQueued, task, nil)
	s.wake()
	return task, nil
}

// requestedEndpoints always returns the one effective endpoint. Legacy callers
// may still send "default" (or an empty list); any other ID is rejected.
func requestedEndpoints(endpoint detection.Endpoint, ids []string) ([]detection.Endpoint, bool) {
	for _, id := range ids {
		if id != "" && id != defaultEndpointID {
			return nil, false
		}
	}
	return []detection.Endpoint{endpoint}, true
}

// validScope reports whether a scope names a subject the workspace can resolve.
// The subject identity is the canonical UUID every stored object carries.
func validScope(scope Scope) bool {
	switch scope.Scope {
	case "all":
		return scope.SubjectID == ""
	case "definition", "node", "source":
		_, ok := protocol.ParseUUID(scope.SubjectID)
		return ok
	}
	return false
}

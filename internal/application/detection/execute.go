package detection

import (
	"context"
	"errors"
	"slices"
	"time"

	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/source"
)

// RunNext runs at most one queued task and reports whether it did. The worker
// loop calls it until it answers false and then waits for a wake-up.
//
// The workspace lock is held while the task is claimed and while its final
// state is stored, but never across the probe: a batch can take minutes and the
// settings page must stay usable meanwhile. A restore that advances the
// workspace generation makes the result ineligible, so a superseded batch is
// dropped instead of overwriting the restored workspace.
func (s *Service) RunNext(hostCtx context.Context) bool {
	s.lock.Lock()
	id, release := s.takePending()
	if release == nil {
		s.lock.Unlock()
		return false
	}
	task, inputs, err := s.ports.ReadTask(hostCtx, id, false)
	if err != nil || task.State != StateQueued {
		release()
		s.lock.Unlock()
		return false
	}
	task.State, task.StartedAt = StateRunning, s.stamp()
	if err := s.ports.UpdateTask(hostCtx, task, StateQueued); err != nil {
		release()
		s.lock.Unlock()
		return false
	}
	epoch := s.ports.Epoch()
	timeout := batchTimeout(s.taskTimeout, task.Total)
	ctx, cancel := context.WithTimeout(hostCtx, timeout)
	defer cancel()
	s.claimActive(task.ID, cancel)
	scope := Scope{Scope: inputs.Request.Scope, SubjectID: inputs.Request.SubjectID}
	current, params, readErr := s.definitions(ctx, scope, true)
	runner := ProbeRunner(nil)
	if s.runner != nil {
		built, err := s.runner(ctx, timeout)
		if err != nil {
			readErr = err
		} else {
			runner = built
		}
	}
	s.changed(hostCtx, StageStarted, task, nil)
	s.lock.Unlock()
	if readErr == nil {
		s.executeProbes(ctx, epoch, &task, inputs, current, params, runner)
	} else {
		task.Reason = CodeReadFailed
	}
	s.lock.Lock()
	defer s.lock.Unlock()
	defer release()
	s.releaseActive(task.ID)
	if s.ports.Epoch() != epoch {
		return true
	}
	task.FinishedAt = s.stamp()
	switch {
	case hostCtx.Err() != nil:
		task.State, task.Reason = StateInterrupted, CodeInterrupted
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		task.State, task.Reason = StateFailed, CodeTimeout
	case task.Reason != "":
		task.State = StateFailed
	default:
		task.State = StateSucceeded
	}
	// The final write must land even when the worker context is already
	// cancelled, so it gets its own bounded context.
	save, stop := context.WithTimeout(context.WithoutCancel(hostCtx), 2*time.Second)
	defer stop()
	if err := s.ports.UpdateTask(save, task, StateRunning); err == nil {
		s.changed(save, StageFinished, task, current)
	}
	return true
}

// batchTimeout keeps short explicit test deadlines but widens the default task
// window by 15s per probe, capped at ten minutes.
func batchTimeout(configured time.Duration, total int) time.Duration {
	if configured != DefaultTaskTimeout {
		return configured
	}
	timeout := max(DefaultTaskTimeout, time.Duration(total)*15*time.Second)
	return min(timeout, 10*time.Minute)
}

// plannedProbe is one definition/endpoint pair the task intends to probe.
type plannedProbe struct {
	definition detection.Definition
	endpoint   detection.Endpoint
}

// executeProbes probes every planned pair, stores each result as it arrives and
// folds the batch outcome into the task reason.
func (s *Service) executeProbes(ctx context.Context, epoch uint64, task *Task, inputs Inputs, current []detection.Definition, params map[string]source.Connection, runner ProbeRunner) {
	present := Fingerprints(current)
	var active, stale []plannedProbe
	var targets []ProbeTarget
	for _, definition := range inputs.Definitions {
		for _, endpoint := range inputs.Endpoints {
			item := plannedProbe{definition: definition, endpoint: endpoint}
			connection, exists := params[definition.DefinitionID]
			if !exists || present[definition.DefinitionID] != definition.Fingerprint {
				stale = append(stale, item)
				continue
			}
			active = append(active, item)
			targets = append(targets, ProbeTarget{Connection: connection, Endpoint: endpoint})
		}
	}

	usable := false
	save := func(item plannedProbe, result detection.Result) {
		result.DefinitionID = item.definition.DefinitionID
		result.Fingerprint = item.definition.Fingerprint
		result.EndpointID = item.endpoint.ID
		result.CheckedAt = s.stamp()
		s.lock.Lock()
		defer s.lock.Unlock()
		if s.ports.Epoch() != epoch || ctx.Err() != nil {
			return
		}
		if err := s.ports.SaveResult(ctx, result); err != nil {
			task.Reason = CodeSaveFailed
			return
		}
		task.Progress++
		if result.TCPState == detection.Pass || result.UDPState == detection.Pass || result.TCPState == detection.Fail || result.UDPState == detection.Fail {
			usable = true
		}
		if result.Reason != "" && !slices.Contains(task.Diagnostics, result.Reason) && len(task.Diagnostics) < 16 {
			task.Diagnostics = append(task.Diagnostics, result.Reason)
		}
		if err := s.ports.UpdateTask(ctx, *task, StateRunning); err == nil {
			s.changed(ctx, StageProgress, *task, nil)
		}
	}
	if len(targets) > 0 {
		issue := runner.ProbeBatch(ctx, targets, func(index int, result detection.Result) {
			save(active[index], result)
		})
		if issue != "" && task.Reason == "" {
			task.Reason = issue
		}
	}
	for _, item := range stale {
		if ctx.Err() != nil {
			break
		}
		save(item, detection.Result{TCPState: detection.Indeterminate, UDPState: detection.Indeterminate, Reason: CodeDefinitionChanged})
	}
	if !usable && task.Reason == "" {
		task.Reason = CodeIndeterminate
		if len(task.Diagnostics) > 0 {
			task.Reason = task.Diagnostics[0]
		}
	}
}

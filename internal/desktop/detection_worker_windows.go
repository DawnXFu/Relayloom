package desktop

import (
	"context"
	"errors"
	"slices"
	"time"

	"relayloom/internal/adapters/probe"
	detectionapp "relayloom/internal/application/detection"
	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/source"
)

// takePending transfers the reservation and names the task it belonged to. It
// takes only the leaf lifecycle mutex, so callers may hold workspace.mu but are
// not required to: the restore path interrupts detection without the workspace
// lock held.
func (s *TasksService) takePending() (string, func()) {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	id, release := s.pendingID, s.releasePending
	s.pendingID, s.releasePending = "", nil
	return id, release
}

// takePendingFor transfers the reservation only when it belongs to id, so a
// cancel cannot release another task's kernel gate slot.
func (s *TasksService) takePendingFor(id string) func() {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	if s.pendingID != id {
		return nil
	}
	release := s.releasePending
	s.pendingID, s.releasePending = "", nil
	return release
}

// reservePending records a new reservation. The caller holds workspace.mu.
func (s *TasksService) reservePending(id string, release func()) {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	s.pendingID, s.releasePending = id, release
}

// claimActive records the running task and its cancel handle. The caller holds
// workspace.mu, which is always taken before the leaf lifecycle mutex.
func (s *TasksService) claimActive(id string, cancel context.CancelFunc) {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	s.activeID, s.cancelActive = id, cancel
}

// releaseActive clears the running task if it is still the one named by id.
func (s *TasksService) releaseActive(id string) {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	if s.activeID == id {
		s.activeID, s.cancelActive = "", nil
	}
}

// activeTask reports the running task id and its cancel handle.
func (s *TasksService) activeTask() (string, context.CancelFunc) {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	return s.activeID, s.cancelActive
}

func (s *TasksService) runNext(hostCtx context.Context) bool {
	s.workspace.mu.Lock()
	id, release := s.takePending()
	if release == nil {
		s.workspace.mu.Unlock()
		return false
	}
	w := s.workspace.workspace
	task, inputs, err := w.ReadDetectionTask(hostCtx, id, false)
	if err != nil || task.State != "queued" {
		release()
		s.workspace.mu.Unlock()
		return false
	}
	task.State, task.StartedAt = "running", timestamp()
	if err := w.UpdateDetectionTask(hostCtx, task, "queued"); err != nil {
		release()
		s.workspace.mu.Unlock()
		return false
	}
	epoch := s.workspace.generation
	timeout := s.batchTimeout(task.Total)
	ctx, cancel := context.WithTimeout(hostCtx, timeout)
	defer cancel()
	s.claimActive(task.ID, cancel)
	scope := DetectionScope{Scope: inputs.Request.Scope, SubjectID: inputs.Request.SubjectID}
	current, params, readErr := readDetectionDefinitions(ctx, s.workspace, scope, true)
	runner := s.runner
	if runner == nil {
		runtime, err := loadRuntimeSettings(ctx, w)
		if err != nil {
			readErr = err
		}
		adapterID, validator := runtime.validator(s.workspace.dataDir)
		runner = probe.Runner{
			Stager:  newKernelStager(validator),
			Adapter: probe.AdapterForID(adapterID),
			Timeout: timeout,
		}
	}
	s.emitTask(hostCtx, task)
	s.workspace.mu.Unlock()
	if readErr == nil {
		s.executeProbes(ctx, epoch, &task, inputs, current, params, runner)
	} else {
		task.Reason = "DETECTION_READ_FAILED"
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	defer release()
	s.releaseActive(task.ID)
	if s.workspace.generation != epoch {
		return true
	}
	task.FinishedAt = timestamp()
	switch {
	case hostCtx.Err() != nil:
		task.State, task.Reason = "interrupted", "TASK_INTERRUPTED"
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		task.State, task.Reason = "failed", "DETECTION_TIMEOUT"
	case task.Reason != "":
		task.State = "failed"
	default:
		task.State = "succeeded"
	}
	save, stop := context.WithTimeout(context.WithoutCancel(hostCtx), 2*time.Second)
	defer stop()
	if err := w.UpdateDetectionTask(save, task, "running"); err == nil {
		s.workspace.upsertActivity(detectionOutcome(ctx, w, task, current))
		s.emitTask(save, task)
	}
	return true
}

// batchTimeout keeps short explicit test deadlines but widens the default
// task window by 15s per probe, capped at ten minutes.
func (s *TasksService) batchTimeout(total int) time.Duration {
	if s.taskTimeout != 30*time.Second {
		return s.taskTimeout
	}
	timeout := max(30*time.Second, time.Duration(total)*15*time.Second)
	return min(timeout, 10*time.Minute)
}

type plannedProbe struct {
	definition detection.Definition
	endpoint   detection.Endpoint
}

func (s *TasksService) executeProbes(ctx context.Context, epoch uint64, task *detectionapp.Task, inputs detectionapp.Inputs, current []detection.Definition, params map[string]source.Connection, runner detectionapp.ProbeRunner) {
	present := detectionFingerprints(current)
	var active, stale []plannedProbe
	var targets []detectionapp.ProbeTarget
	for _, definition := range inputs.Definitions {
		for _, endpoint := range inputs.Endpoints {
			item := plannedProbe{definition: definition, endpoint: endpoint}
			connection, exists := params[definition.DefinitionID]
			if !exists || present[definition.DefinitionID] != definition.Fingerprint {
				stale = append(stale, item)
				continue
			}
			active = append(active, item)
			targets = append(targets, detectionapp.ProbeTarget{Connection: connection, Endpoint: endpoint})
		}
	}

	usable := false
	save := func(item plannedProbe, result detection.Result) {
		result.DefinitionID = item.definition.DefinitionID
		result.Fingerprint = item.definition.Fingerprint
		result.EndpointID = item.endpoint.ID
		result.CheckedAt = timestamp()
		s.workspace.mu.Lock()
		defer s.workspace.mu.Unlock()
		if s.workspace.generation != epoch || ctx.Err() != nil {
			return
		}
		if err := s.workspace.workspace.SaveDetectionResult(ctx, result); err != nil {
			task.Reason = "DETECTION_SAVE_FAILED"
			return
		}
		task.Progress++
		if result.TCPState == detection.Pass || result.UDPState == detection.Pass || result.TCPState == detection.Fail || result.UDPState == detection.Fail {
			usable = true
		}
		if result.Reason != "" && !slices.Contains(task.Diagnostics, result.Reason) && len(task.Diagnostics) < 16 {
			task.Diagnostics = append(task.Diagnostics, result.Reason)
		}
		if s.workspace.workspace.UpdateDetectionTask(ctx, *task, "running") == nil {
			s.emitTask(ctx, *task)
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
		save(item, detection.Result{TCPState: detection.Indeterminate, UDPState: detection.Indeterminate, Reason: "DEFINITION_CHANGED"})
	}
	if !usable && task.Reason == "" {
		task.Reason = "DETECTION_INDETERMINATE"
		if len(task.Diagnostics) > 0 {
			task.Reason = task.Diagnostics[0]
		}
	}
}

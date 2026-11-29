package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
	"relayloom/internal/adapters/probe"
	detectionapp "relayloom/internal/application/detection"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/source"
	"relayloom/internal/infrastructure/kernel"
)

type DetectionScope struct {
	Scope     string `json:"scope"`
	SubjectID string `json:"subjectId,omitempty"`
}

type DetectionTaskList struct {
	State string `json:"state,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

type RetryDetectionRequest struct {
	ID        string `json:"id"`
	RequestID string `json:"requestId"`
}

type sourceIdentityDelta struct{ prior, next source.IdentityState }

type TasksService struct {
	workspace      *WorkspaceService
	runner         detectionapp.ProbeRunner
	wakeup         chan struct{}
	stop           context.CancelFunc
	stopped        chan struct{}
	pendingID      string
	releasePending func()
	activeID       string
	cancelActive   context.CancelFunc
	taskTimeout    time.Duration
}

func NewTasksService(workspace *WorkspaceService) *TasksService {
	s := &TasksService{workspace: workspace, wakeup: make(chan struct{}, 1), taskTimeout: 30 * time.Second}
	workspace.autoDetection = s.enqueueAutomatic
	workspace.interruptDetection = func(ctx context.Context) {
		if release := s.takePending(); release != nil {
			release()
		}
		if s.cancelActive != nil {
			s.cancelActive()
		}
		_ = s.recoverInterrupted(ctx)
		s.wake()
	}
	return s
}

func (s *TasksService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.workspace.mu.Lock()
	err := s.recoverInterrupted(ctx)
	s.workspace.mu.Unlock()
	if err != nil {
		return err
	}
	ctx, s.stop = context.WithCancel(ctx)
	s.stopped = make(chan struct{})
	go func() {
		defer close(s.stopped)
		for ctx.Err() == nil {
			if s.runNext(ctx) {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-s.wakeup:
			}
		}
	}()
	return nil
}

func (s *TasksService) ServiceShutdown() error {
	if s.stop != nil {
		s.stop()
		<-s.stopped
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	if release := s.takePending(); release != nil {
		release()
	}
	return nil
}

func (s *TasksService) recoverInterrupted(ctx context.Context) error {
	w := s.workspace.workspace
	if err := w.EnsureDetection(ctx); err != nil {
		return err
	}
	for _, state := range []string{"queued", "running"} {
		tasks, err := w.ListDetectionTasks(ctx, state, 256)
		if err != nil {
			return err
		}
		for _, task := range tasks {
			task.State, task.Reason, task.FinishedAt = "interrupted", "TASK_INTERRUPTED", timestamp()
			if err := w.UpdateDetectionTask(ctx, task, state); err != nil {
				return err
			}
			s.emitTask(ctx, task)
		}
	}
	return nil
}

func (s *TasksService) wake() {
	select {
	case s.wakeup <- struct{}{}:
	default:
	}
}

func (s *TasksService) List(ctx context.Context, query DetectionTaskList) Result[[]detectionapp.Task] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	if err := w.EnsureDetection(ctx); err != nil {
		return problem[[]detectionapp.Task]("TASK_READ_FAILED", "无法读取任务。")
	}
	tasks, err := w.ListDetectionTasks(ctx, query.State, query.Limit)
	if err != nil {
		return problem[[]detectionapp.Task]("TASK_READ_FAILED", "无法读取任务。")
	}
	return success(tasks)
}

func (s *TasksService) getTask(ctx context.Context, request GroupRequest) Result[detectionapp.Task] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	task, _, err := s.workspace.workspace.ReadDetectionTask(ctx, request.ID, false)
	if err != nil {
		return problem[detectionapp.Task]("NOT_FOUND", "找不到检测任务。")
	}
	return success(task)
}

func (s *TasksService) Cancel(ctx context.Context, request GroupRequest) Result[detectionapp.Task] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	task, _, err := w.ReadDetectionTask(ctx, request.ID, false)
	if err != nil {
		return problem[detectionapp.Task]("NOT_FOUND", "找不到检测任务。")
	}
	previous := task.State
	if previous != "queued" && previous != "running" {
		return problem[detectionapp.Task]("INVALID_INPUT", "此任务已结束。")
	}
	task.State, task.Reason, task.FinishedAt = "cancelled", "TASK_CANCELLED", timestamp()
	if err := w.UpdateDetectionTask(ctx, task, previous); err != nil {
		return problem[detectionapp.Task]("TASK_SAVE_FAILED", "无法取消检测任务。")
	}
	if s.pendingID == task.ID {
		release := s.takePending()
		release()
	}
	if s.activeID == task.ID && s.cancelActive != nil {
		s.cancelActive()
	}
	s.emitTask(ctx, task)
	return success(task)
}

func (s *TasksService) StartDetection(ctx context.Context, request detectionapp.Request) Result[detectionapp.Task] {
	if kernel.DetectionGate.Busy() {
		return problem[detectionapp.Task](kernel.BusyCode, kernel.BusyMessage)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.enqueue(ctx, request, nil)
}

func (s *TasksService) RetryEligibleTask(ctx context.Context, request RetryDetectionRequest) Result[detectionapp.Task] {
	if kernel.DetectionGate.Busy() {
		return problem[detectionapp.Task](kernel.BusyCode, kernel.BusyMessage)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	task, inputs, err := s.workspace.workspace.ReadDetectionTask(ctx, request.ID, false)
	if err != nil {
		return problem[detectionapp.Task]("NOT_FOUND", "找不到检测任务。")
	}
	if task.State != "failed" && task.State != "cancelled" && task.State != "interrupted" {
		return problem[detectionapp.Task]("INVALID_INPUT", "此任务当前不可重试。")
	}
	inputs.Request.RequestID = request.RequestID
	return s.enqueue(ctx, inputs.Request, nil)
}

func (s *TasksService) enqueueAutomatic(ctx context.Context, sourceID string, delta sourceIdentityDelta) {
	prior := make(map[string]string)
	for _, item := range delta.prior.Definitions {
		if item.Present {
			prior[item.ID] = item.Fingerprint
		}
	}
	changed := make(map[string]bool)
	for _, item := range delta.next.Definitions {
		if item.Present && prior[item.ID] != item.Fingerprint {
			changed[item.ID] = true
		}
	}
	if len(changed) == 0 {
		return
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return
	}
	request := detectionapp.Request{Scope: "source", SubjectID: sourceID, RequestID: id.String()}
	result := s.enqueue(ctx, request, changed)
	if result.Error == nil || result.Error.Code != kernel.BusyCode {
		return
	}
	w := s.workspace.workspace
	if w.EnsureDetection(ctx) != nil {
		return
	}
	task := detectionapp.Task{ID: id.String(), Kind: "detection", SubjectID: sourceID, State: "failed",
		Reason: kernel.BusyCode, Diagnostics: []string{kernel.BusyCode}, FinishedAt: timestamp()}
	if w.PutDetectionTask(ctx, task, detectionapp.Inputs{Request: request}) == nil {
		s.emitTask(ctx, task)
	}
}

func (s *TasksService) enqueue(ctx context.Context, request detectionapp.Request, limitDefinitions map[string]bool) Result[detectionapp.Task] {
	release, ok := kernel.DetectionGate.TryLock()
	if !ok {
		return problem[detectionapp.Task](kernel.BusyCode, kernel.BusyMessage)
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	scope := DetectionScope{Scope: request.Scope, SubjectID: request.SubjectID}
	if !validDetectionScope(scope) || len(request.RequestID) == 0 || len(request.RequestID) > 128 || len(request.EndpointIDs) > 16 ||
		strings.ContainsFunc(request.RequestID, func(c rune) bool { return c < 33 || c > 126 }) {
		return problem[detectionapp.Task]("INVALID_INPUT", "检测范围或请求标识无效。")
	}
	w := s.workspace.workspace
	if err := w.EnsureDetection(ctx); err != nil {
		return problem[detectionapp.Task]("TASK_SAVE_FAILED", "无法保存检测任务。")
	}
	old, prior, err := w.ReadDetectionTask(ctx, request.RequestID, true)
	if err == nil {
		if prior.Request.Scope != request.Scope || prior.Request.SubjectID != request.SubjectID || !slices.Equal(prior.Request.EndpointIDs, request.EndpointIDs) {
			return problem[detectionapp.Task]("REVISION_CONFLICT", "此检测请求标识已被使用。")
		}
		return success(old)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return problem[detectionapp.Task]("TASK_READ_FAILED", "无法读取已有请求。")
	}
	runtime, err := loadRuntimeSettings(ctx, w)
	if err != nil {
		return problem[detectionapp.Task]("WORKSPACE_UNAVAILABLE", "无法读取检测设置。")
	}
	endpoints, ok := requestedEndpoints(runtime, request.EndpointIDs)
	if !ok {
		return problem[detectionapp.Task]("INVALID_INPUT", "检测端点无效。")
	}
	definitions, _, err := readDetectionDefinitions(ctx, s.workspace, scope, false)
	if err != nil {
		return problem[detectionapp.Task]("SOURCE_READ_FAILED", "无法读取检测定义。")
	}
	if limitDefinitions != nil {
		definitions = slices.DeleteFunc(definitions, func(d detection.Definition) bool { return !limitDefinitions[d.DefinitionID] })
	}
	if len(definitions) == 0 {
		return problem[detectionapp.Task]("NOT_FOUND", "没有可检测的有效定义。")
	}
	total := len(definitions) * len(endpoints)
	if total > 32000 {
		return problem[detectionapp.Task]("LIMIT_EXCEEDED", "检测范围过大，请缩小范围。")
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return problem[detectionapp.Task]("INTERNAL_ERROR", "无法分配任务标识。")
	}
	task := detectionapp.Task{ID: id.String(), Kind: "detection", SubjectID: request.SubjectID, State: "queued", Total: total, Diagnostics: []string{}}
	if err := w.PutDetectionTask(ctx, task, detectionapp.Inputs{Request: request, Definitions: definitions, Endpoints: endpoints}); err != nil {
		return problem[detectionapp.Task]("TASK_SAVE_FAILED", "检测队列不可用。")
	}
	s.pendingID, s.releasePending = task.ID, release
	release = nil // the worker or queued cancellation now owns the reservation
	s.emitTask(ctx, task)
	s.wake()
	return success(task)
}

func requestedEndpoints(runtime runtimeSettings, ids []string) ([]detection.Endpoint, bool) {
	if len(ids) == 0 {
		ids = []string{runtime.defaultEndpoint()}
	}
	available := runtime.endpointList()
	result := make([]detection.Endpoint, 0, len(ids))
	seen := make(map[string]bool)
	for _, id := range ids {
		index := slices.IndexFunc(available, func(e detection.Endpoint) bool { return e.ID == id })
		if index < 0 || seen[id] {
			return nil, false
		}
		result = append(result, available[index])
		seen[id] = true
	}
	return result, true
}

func validDetectionScope(scope DetectionScope) bool {
	switch scope.Scope {
	case "all":
		return scope.SubjectID == ""
	case "definition", "node", "source":
		return validUUID(scope.SubjectID)
	}
	return false
}

func readDetectionDefinitions(ctx context.Context, host *WorkspaceService, scope DetectionScope, connections bool) ([]detection.Definition, map[string]source.Connection, error) {
	workspace := host.workspace
	graph, err := workspace.GroupGraph(ctx)
	if err != nil {
		return nil, nil, err
	}
	sourceID := scope.SubjectID
	switch scope.Scope {
	case "definition":
		sourceID = graph.Identities[graph.Identities[scope.SubjectID].Owner].Owner
	case "node":
		sourceID = graph.Identities[scope.SubjectID].Owner
	}
	var owners []string
	if scope.Scope == "all" {
		for id, kind := range graph.Identities {
			if kind.Kind == "source" && !kind.Missing {
				owners = append(owners, id)
			}
		}
		slices.Sort(owners)
	} else if sourceID != "" && graph.Identities[sourceID].Kind == "source" && !graph.Identities[sourceID].Missing {
		owners = []string{sourceID}
	}
	definitions := []detection.Definition{}
	params := make(map[string]source.Connection)
	for _, owner := range owners {
		raw, err := workspace.ReadSourceGraph(ctx, owner)
		if err != nil {
			return nil, nil, err
		}
		if len(raw) == 0 {
			continue
		}
		var identity source.Reconciliation
		err = json.Unmarshal(raw, &identity)
		clear(raw)
		if err != nil {
			return nil, nil, err
		}
		var wantNodes []string
		for _, d := range identity.State.Definitions {
			if !d.Present || scope.Scope == "node" && d.NodeID != scope.SubjectID || scope.Scope == "definition" && d.ID != scope.SubjectID {
				continue
			}
			definitions = append(definitions, detection.Definition{DefinitionID: d.ID, NodeID: d.NodeID, SourceID: owner, Fingerprint: d.Fingerprint})
			wantNodes = append(wantNodes, d.NodeID)
		}
		if connections && len(wantNodes) > 0 {
			nodes := make(map[string]generation.Node)
			targetReader := &ConfigService{workspace: host}
			if _, err := targetReader.readTargetNodes(ctx, owner, wantNodes, nodes); err != nil {
				return nil, nil, err
			}
			for _, node := range nodes {
				for _, def := range node.Definitions {
					params[def.ID] = def.Connection
				}
			}
		}
	}
	return definitions, params, nil
}

func (s *TasksService) ListDetectionResults(ctx context.Context, scope DetectionScope) Result[[]detection.Result] {
	if !validDetectionScope(scope) {
		return problem[[]detection.Result]("INVALID_INPUT", "检测范围无效。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	_, results, err := s.currentResults(ctx, scope)
	if err != nil {
		return problem[[]detection.Result]("DETECTION_READ_FAILED", "无法读取检测结果。")
	}
	return success(results)
}

func (s *TasksService) GetDetectionSummary(ctx context.Context, scope DetectionScope) Result[detection.Summary] {
	if !validDetectionScope(scope) {
		return problem[detection.Summary]("INVALID_INPUT", "检测范围无效。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	definitions, results, err := s.currentResults(ctx, scope)
	if err != nil {
		return problem[detection.Summary]("DETECTION_READ_FAILED", "无法读取检测结果。")
	}
	return success(detection.Summarize(definitions, results))
}

func (s *TasksService) currentResults(ctx context.Context, scope DetectionScope) ([]detection.Definition, []detection.Result, error) {
	items, _, err := readDetectionDefinitions(ctx, s.workspace, scope, false)
	if err != nil {
		return nil, nil, err
	}
	fingerprints := make(map[string]string, len(items))
	for _, d := range items {
		fingerprints[d.DefinitionID] = d.Fingerprint
	}
	w := s.workspace.workspace
	if err := w.EnsureDetection(ctx); err != nil {
		return nil, nil, err
	}
	results, err := w.DetectionResults(ctx, fingerprints)
	return items, results, err
}

func timestamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (s *TasksService) emitTask(ctx context.Context, task detectionapp.Task) {
	if app := application.Get(); app != nil {
		settings, _ := s.workspace.workspace.Settings(ctx)
		seq := strconv.FormatInt(settings.Revision, 10)
		app.Event.Emit("task.changed", ChangeEvent{Type: "task.changed", Seq: seq, SubjectKind: "task", SubjectID: task.ID, TaskID: task.ID})
		app.Event.Emit("diagnostics.changed", ChangeEvent{Type: "diagnostics.changed", Seq: seq, SubjectKind: "task", SubjectID: task.ID, TaskID: task.ID})
	}
}

// takePending transfers the reservation while workspace.mu is held.
func (s *TasksService) takePending() func() {
	release := s.releasePending
	s.pendingID, s.releasePending = "", nil
	return release
}

func (s *TasksService) runNext(hostCtx context.Context) bool {
	s.workspace.mu.Lock()
	id := s.pendingID
	release := s.takePending()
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
	ctx, cancel := context.WithTimeout(hostCtx, s.taskTimeout)
	defer cancel()
	s.activeID, s.cancelActive = task.ID, cancel
	scope := DetectionScope{Scope: inputs.Request.Scope, SubjectID: inputs.Request.SubjectID}
	current, params, readErr := readDetectionDefinitions(ctx, s.workspace, scope, true)
	runner := s.runner
	if runner == nil {
		runtime, err := loadRuntimeSettings(ctx, w)
		if err != nil {
			readErr = err
		}
		runner = probe.Runner{Validator: runtime.validator()}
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
	if s.activeID == task.ID {
		s.activeID, s.cancelActive = "", nil
	}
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
		s.emitTask(save, task)
	}
	return true
}

func (s *TasksService) executeProbes(ctx context.Context, epoch uint64, task *detectionapp.Task, inputs detectionapp.Inputs, current []detection.Definition, params map[string]source.Connection, runner detectionapp.ProbeRunner) {
	present := make(map[string]string, len(current))
	for _, item := range current {
		present[item.DefinitionID] = item.Fingerprint
	}
	usable := false
probes:
	for _, d := range inputs.Definitions {
		for _, endpoint := range inputs.Endpoints {
			if ctx.Err() != nil {
				break probes
			}
			result := detection.Result{TCPState: detection.Indeterminate, UDPState: detection.Indeterminate, Reason: "DEFINITION_CHANGED"}
			if connection, exists := params[d.DefinitionID]; exists && present[d.DefinitionID] == d.Fingerprint {
				result = runner.Probe(ctx, connection, endpoint)
			}
			result.DefinitionID, result.Fingerprint, result.EndpointID, result.CheckedAt = d.DefinitionID, d.Fingerprint, endpoint.ID, timestamp()
			s.workspace.mu.Lock()
			if s.workspace.generation == epoch && ctx.Err() == nil {
				if err := s.workspace.workspace.SaveDetectionResult(ctx, result); err != nil {
					task.Reason = "DETECTION_SAVE_FAILED"
				} else {
					task.Progress++
					if result.TCPState == detection.Pass || result.UDPState == detection.Pass || result.TCPState == detection.Fail || result.UDPState == detection.Fail {
						usable = true
					}
					if result.Reason != "" && !slices.Contains(task.Diagnostics, result.Reason) && len(task.Diagnostics) < 16 {
						task.Diagnostics = append(task.Diagnostics, result.Reason)
					}
					if task.Progress == task.Total || task.Progress%8 == 0 || task.Total <= 8 {
						if s.workspace.workspace.UpdateDetectionTask(ctx, *task, "running") == nil {
							s.emitTask(ctx, *task)
						}
					}
				}
			}
			s.workspace.mu.Unlock()
		}
	}
	if !usable && task.Reason == "" {
		task.Reason = "DETECTION_INDETERMINATE"
		if len(task.Diagnostics) > 0 {
			task.Reason = task.Diagnostics[0]
		}
	}
}

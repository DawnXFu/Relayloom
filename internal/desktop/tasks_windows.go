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
	"relayloom/internal/infrastructure/sqlite"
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
			scope := DetectionScope{Scope: task.Scope, SubjectID: task.SubjectID}
			s.workspace.upsertActivity(ActivityLogEntry{
				GroupKey: "detection:" + task.ID, Time: timestamp(), Level: "warning", Category: "detection",
				Title: detectionActivityTitle(scope), Detail: "已中断：" + activityDetail("TASK_INTERRUPTED"), Code: "TASK_INTERRUPTED",
				SubjectID: task.SubjectID, Subject: detectionSubjectName(ctx, w, scope),
			})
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
	scope := DetectionScope{Scope: task.Scope, SubjectID: task.SubjectID}
	s.workspace.upsertActivity(ActivityLogEntry{
		GroupKey: "detection:" + task.ID, Time: timestamp(), Level: "warning", Category: "detection",
		Title: detectionActivityTitle(scope), Detail: "已取消，本次检测没有完整结果", Code: "TASK_CANCELLED",
		SubjectID: task.SubjectID, Subject: detectionSubjectName(ctx, w, scope),
	})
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
	task := detectionapp.Task{ID: id.String(), Kind: "detection", Scope: "source", SubjectID: sourceID, State: "failed",
		Reason: kernel.BusyCode, Diagnostics: []string{kernel.BusyCode}, FinishedAt: timestamp()}
	if w.PutDetectionTask(ctx, task, detectionapp.Inputs{Request: request}) == nil {
		s.workspace.upsertActivity(ActivityLogEntry{
			GroupKey: "detection:" + task.ID, Time: timestamp(), Level: "warning", Category: "detection",
			Title:  detectionActivityTitle(DetectionScope{Scope: "source", SubjectID: sourceID}),
			Detail: "自动检测已跳过：" + activityDetail(kernel.BusyCode), Code: kernel.BusyCode,
			SubjectID: sourceID, Subject: detectionSubjectName(ctx, w, DetectionScope{Scope: "source", SubjectID: sourceID}),
		})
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
	task := detectionapp.Task{ID: id.String(), Kind: "detection", Scope: request.Scope, SubjectID: request.SubjectID, State: "queued", Total: total, Diagnostics: []string{}}
	if err := w.PutDetectionTask(ctx, task, detectionapp.Inputs{Request: request, Definitions: definitions, Endpoints: endpoints}); err != nil {
		return problem[detectionapp.Task]("TASK_SAVE_FAILED", "检测队列不可用。")
	}
	s.pendingID, s.releasePending = task.ID, release
	release = nil // the worker or queued cancellation now owns the reservation
	s.workspace.upsertActivity(ActivityLogEntry{
		GroupKey: "detection:" + task.ID, Time: timestamp(), StartedAt: timestamp(),
		Level: "info", Category: "detection", Title: detectionActivityTitle(scope),
		Detail:    "正在检测 0/" + strconv.Itoa(total) + " 项…",
		SubjectID: request.SubjectID, Subject: detectionSubjectName(ctx, w, scope),
	})
	s.emitTask(ctx, task)
	s.wake()
	return success(task)
}

// requestedEndpoints always returns the one effective endpoint. Legacy callers
// may still send "default" (or an empty list); any other ID is rejected.
func requestedEndpoints(runtime runtimeSettings, ids []string) ([]detection.Endpoint, bool) {
	for _, id := range ids {
		if id != "" && id != defaultEndpointID {
			return nil, false
		}
	}
	return []detection.Endpoint{runtime.detectionEndpoint()}, true
}

func detectionScopeLabel(scope DetectionScope) string {
	switch scope.Scope {
	case "all":
		return "全部节点"
	case "source":
		return "单个来源"
	case "node":
		return "单个节点"
	case "definition":
		return "单个连接"
	}
	return scope.Scope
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
	timeout := s.batchTimeout(task.Total)
	ctx, cancel := context.WithTimeout(hostCtx, timeout)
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
		runner = probe.Runner{Validator: runtime.validator(), Timeout: timeout}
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
		s.workspace.upsertActivity(detectionOutcome(ctx, w, task, current))
		s.emitTask(save, task)
	}
	return true
}

func detectionActivityTitle(scope DetectionScope) string {
	return "检测" + detectionScopeLabel(scope)
}

// detectionSubjectName resolves a human-readable target for the task row.
func detectionSubjectName(ctx context.Context, w *sqlite.Workspace, scope DetectionScope) string {
	switch scope.Scope {
	case "all":
		return "全部节点"
	case "source":
		if item, err := w.ImportedSource(ctx, scope.SubjectID); err == nil && item.Name != "" {
			return item.Name
		}
		return "单个来源"
	case "node", "definition":
		graph, err := w.GroupGraph(ctx)
		if err != nil {
			break
		}
		owner := scope.SubjectID
		if scope.Scope == "definition" {
			owner = graph.Identities[scope.SubjectID].Owner
		}
		sourceID := graph.Identities[owner].Owner
		if sourceID == "" {
			break
		}
		state := readSourceIdentity(ctx, w, sourceID)
		for _, node := range state.Nodes {
			if node.ID == owner && len(node.Names) > 0 {
				return node.Names[0]
			}
		}
	}
	return detectionScopeLabel(scope)
}

func readSourceIdentity(ctx context.Context, w *sqlite.Workspace, sourceID string) source.IdentityState {
	raw, err := w.ReadSourceGraph(ctx, sourceID)
	if err != nil || len(raw) == 0 {
		return source.IdentityState{}
	}
	defer clear(raw)
	var graph source.Reconciliation
	if json.Unmarshal(raw, &graph) != nil {
		return source.IdentityState{}
	}
	return graph.State
}

// detectionDefinitionNames maps definition IDs to their node's display name.
func detectionDefinitionNames(ctx context.Context, w *sqlite.Workspace, definitions []detection.Definition) map[string]string {
	names := make(map[string]string, len(definitions))
	states := make(map[string]source.IdentityState)
	for _, definition := range definitions {
		state, ok := states[definition.SourceID]
		if !ok {
			state = readSourceIdentity(ctx, w, definition.SourceID)
			states[definition.SourceID] = state
		}
		name := ""
		for _, node := range state.Nodes {
			if node.ID == definition.NodeID && len(node.Names) > 0 {
				name = node.Names[0]
				break
			}
		}
		if name == "" {
			name = definition.NodeID
		}
		names[definition.DefinitionID] = name
	}
	return names
}

func probeActivityValue(result detection.Result) (string, string) {
	if result.TCPState == detection.Pass {
		if result.LatencyMs > 0 {
			return strconv.Itoa(result.LatencyMs) + " ms", "ok"
		}
		return "通过", "ok"
	}
	reason := result.Reason
	switch {
	case strings.Contains(reason, "TIMEOUT") || strings.Contains(reason, "DEADLINE"):
		return "超时", "error"
	case strings.Contains(reason, "UNSUPPORTED") || reason == "PROBE_CONNECTION_INCOMPATIBLE" || reason == "TARGET_INCOMPATIBLE":
		return "不支持", "warn"
	case reason == "PROBE_START_FAILED" || reason == "TCP_PROBE_REJECTED" || result.TCPState == detection.Fail:
		return "失败", "error"
	case result.TCPState == detection.Indeterminate:
		return "不可达", "warn"
	}
	return "无法确认", "warn"
}

// detectionOutcome folds the final task state and every probe result into the
// single grouped log row created when the task was queued.
func detectionOutcome(ctx context.Context, w *sqlite.Workspace, task detectionapp.Task, definitions []detection.Definition) ActivityLogEntry {
	fingerprints := make(map[string]string, len(definitions))
	for _, definition := range definitions {
		fingerprints[definition.DefinitionID] = definition.Fingerprint
	}
	results, _ := w.DetectionResults(ctx, fingerprints)
	names := detectionDefinitionNames(ctx, w, definitions)
	items := make([]ActivityLogDetail, 0, len(results))
	pass, fail, unknown := 0, 0, 0
	for _, result := range results {
		label := names[result.DefinitionID]
		if label == "" {
			label = result.DefinitionID
		}
		value, status := probeActivityValue(result)
		switch status {
		case "ok":
			pass++
		case "error":
			fail++
		default:
			unknown++
		}
		items = append(items, ActivityLogDetail{Label: label, Value: value, Status: status})
	}
	scope := DetectionScope{Scope: task.Scope, SubjectID: task.SubjectID}
	entry := ActivityLogEntry{
		GroupKey: "detection:" + task.ID, Time: task.FinishedAt, Level: "info", Category: "detection",
		Title: detectionActivityTitle(scope), SubjectID: task.SubjectID, Subject: detectionSubjectName(ctx, w, scope),
		Items: items,
	}
	if entry.Time == "" {
		entry.Time = timestamp()
	}
	switch task.State {
	case "succeeded":
		if len(definitions) == 1 && len(items) == 1 {
			entry.Detail = items[0].Value
			if items[0].Status == "ok" {
				entry.Detail += "（通过）"
			}
		} else {
			entry.Detail = "通过 " + strconv.Itoa(pass) + " · 失败 " + strconv.Itoa(fail) + " · 无法确认 " + strconv.Itoa(unknown)
		}
		if fail+unknown > 0 {
			entry.Level = "warning"
		}
	case "interrupted":
		entry.Level, entry.Code, entry.Detail = "warning", task.Reason, "已中断："+activityDetail(task.Reason)
	default:
		entry.Level, entry.Code = "warning", task.Reason
		if task.Reason != "" {
			entry.Detail = "检测失败：" + activityDetail(task.Reason)
		} else {
			entry.Detail = "检测失败"
		}
	}
	return entry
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

type probeSlot struct {
	definition detection.Definition
	endpoint   detection.Endpoint
	batch      int // index into batch targets, or -1 for a stale definition
}

func (s *TasksService) executeProbes(ctx context.Context, epoch uint64, task *detectionapp.Task, inputs detectionapp.Inputs, current []detection.Definition, params map[string]source.Connection, runner detectionapp.ProbeRunner) {
	present := make(map[string]string, len(current))
	for _, item := range current {
		present[item.DefinitionID] = item.Fingerprint
	}
	// Build the whole work list first so a batch-capable runner can validate
	// and stage the kernel once for the entire task.
	slots := make([]probeSlot, 0, len(inputs.Definitions)*len(inputs.Endpoints))
	targetSlot := make([]int, 0, len(slots))
	var targets []detectionapp.ProbeTarget
	for _, d := range inputs.Definitions {
		for _, endpoint := range inputs.Endpoints {
			slot := probeSlot{definition: d, endpoint: endpoint, batch: -1}
			if connection, exists := params[d.DefinitionID]; exists && present[d.DefinitionID] == d.Fingerprint {
				slot.batch = len(targets)
				targets = append(targets, detectionapp.ProbeTarget{Connection: connection, Endpoint: endpoint})
				targetSlot = append(targetSlot, len(slots))
			}
			slots = append(slots, slot)
		}
	}
	probed := make([]detection.Result, len(targets))
	saved := make([]bool, len(slots))
	usable := false
	save := func(index int, result detection.Result) {
		slot := slots[index]
		result.DefinitionID, result.Fingerprint, result.EndpointID, result.CheckedAt = slot.definition.DefinitionID, slot.definition.Fingerprint, slot.endpoint.ID, timestamp()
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
		saved[index] = true
		if result.TCPState == detection.Pass || result.UDPState == detection.Pass || result.TCPState == detection.Fail || result.UDPState == detection.Fail {
			usable = true
		}
		if result.Reason != "" && !slices.Contains(task.Diagnostics, result.Reason) && len(task.Diagnostics) < 16 {
			task.Diagnostics = append(task.Diagnostics, result.Reason)
		}
		// Push every finished probe so card progress stays live.
		if s.workspace.workspace.UpdateDetectionTask(ctx, *task, "running") == nil {
			s.emitTask(ctx, *task)
		}
	}
	if len(targets) > 0 {
		if batcher, ok := runner.(detectionapp.BatchProbeRunner); ok {
			probed = batcher.ProbeBatch(ctx, targets, func(index int, result detection.Result) {
				save(targetSlot[index], result)
			})
		} else {
			for i, target := range targets {
				if ctx.Err() != nil {
					break
				}
				probed[i] = runner.Probe(ctx, target.Connection, target.Endpoint)
				save(targetSlot[i], probed[i])
			}
		}
	}
	// Definitions whose connection changed while the task ran never reach the
	// kernel; record the stale outcome so every planned item has a result.
	for index, slot := range slots {
		if saved[index] || ctx.Err() != nil || slot.batch >= 0 {
			continue
		}
		save(index, detection.Result{TCPState: detection.Indeterminate, UDPState: detection.Indeterminate, Reason: "DEFINITION_CHANGED"})
	}
	if !usable && task.Reason == "" {
		task.Reason = "DETECTION_INDETERMINATE"
		if len(task.Diagnostics) > 0 {
			task.Reason = task.Diagnostics[0]
		}
	}
}

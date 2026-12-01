package desktop

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
	detectionapp "relayloom/internal/application/detection"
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

func timestamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (s *TasksService) emitTask(ctx context.Context, task detectionapp.Task) {
	if app := application.Get(); app != nil {
		settings, _ := s.workspace.workspace.Settings(ctx)
		seq := strconv.FormatInt(settings.Revision, 10)
		app.Event.Emit("task.changed", ChangeEvent{Type: "task.changed", Seq: seq, SubjectKind: "task", SubjectID: task.ID, TaskID: task.ID})
		app.Event.Emit("diagnostics.changed", ChangeEvent{Type: "diagnostics.changed", Seq: seq, SubjectKind: "task", SubjectID: task.ID, TaskID: task.ID})
	}
}

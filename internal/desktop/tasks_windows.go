package desktop

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
	detectionapp "relayloom/internal/application/detection"
	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/source"
	"relayloom/internal/infrastructure/kernel"
	"relayloom/locales"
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
	gate           *kernel.Gate
	runner         detectionapp.ProbeRunner
	wakeup         chan struct{}
	stopped        chan struct{}
	pendingID      string
	releasePending func()
	// lifecycle guards the cancel handles and the running task id. It is a leaf
	// mutex: nothing may take workspace.mu while holding it, so shutdown can
	// stop the active probe even when a caller is holding workspace.mu.
	lifecycle    sync.Mutex
	stop         context.CancelFunc
	activeID     string
	cancelActive context.CancelFunc
	taskTimeout  time.Duration
}

func NewTasksService(workspace *WorkspaceService) *TasksService {
	s := &TasksService{workspace: workspace, gate: &workspace.gate, wakeup: make(chan struct{}, 1), taskTimeout: 30 * time.Second}
	workspace.background.detection = s.enqueueAutomatic
	workspace.background.interrupt = func(ctx context.Context) {
		if _, release := s.takePending(); release != nil {
			release()
		}
		if cancel := s.activeCancel(); cancel != nil {
			cancel()
		}
		_ = s.recoverInterrupted(ctx)
		s.wake()
	}
	return s
}

// activeCancel returns the running probe's cancel handle without needing the
// workspace mutex.
func (s *TasksService) activeCancel() context.CancelFunc {
	_, cancel := s.activeTask()
	return cancel
}

func (s *TasksService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.workspace.mu.Lock()
	err := s.recoverInterrupted(ctx)
	s.workspace.mu.Unlock()
	if err != nil {
		return err
	}
	workerCtx, stop := context.WithCancel(ctx)
	s.stopped = make(chan struct{})
	s.lifecycle.Lock()
	s.stop = stop
	s.lifecycle.Unlock()
	go func() {
		defer close(s.stopped)
		for workerCtx.Err() == nil {
			if s.runNext(workerCtx) {
				continue
			}
			select {
			case <-workerCtx.Done():
				return
			case <-s.wakeup:
			}
		}
	}()
	return nil
}

func (s *TasksService) ServiceShutdown() error {
	s.prepareShutdown()
	waitShutdown(s.stopped, 2*time.Second)
	return nil
}

// prepareShutdown interrupts the queued and running detection without waiting
// for the worker to notice. A probe started here can hold the kernel gate for
// the whole task timeout, so quitting cancels it before Wails drains services
// instead of leaving a kernel child process behind for the relaunch to find.
//
// Cancelling must not depend on the workspace mutex: quitting can happen while
// another goroutine holds it, and a skipped cancel leaves the kernel child
// running until its timeout. The cancel handles live behind the leaf lifecycle
// mutex, so they are reachable whatever workspace.mu is doing; only the queued
// reservation, which lives in workspace state, needs the workspace lock.
func (s *TasksService) prepareShutdown() {
	s.lifecycle.Lock()
	if s.stop != nil {
		s.stop()
	}
	cancel := s.cancelActive
	s.lifecycle.Unlock()
	if cancel != nil {
		cancel()
	}
	if s.workspace.mu.TryLock() {
		if _, release := s.takePending(); release != nil {
			release()
		}
		s.workspace.mu.Unlock()
	}
}

func (s *TasksService) recoverInterrupted(ctx context.Context) error {
	w := s.workspace.workspace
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
			params := map[string]string{"reason": activityDetail("TASK_INTERRUPTED")}
			s.workspace.upsertActivity(ActivityLogEntry{
				GroupKey: "detection:" + task.ID, Time: timestamp(), Level: "warning", Category: "detection",
				Title: detectionActivityTitle(scope), TitleKey: detectionActivityTitleKey(scope),
				DetailKey: "activity.detection.interrupted", Params: params,
				Detail: locales.T("activity.detection.interrupted", params), Code: "TASK_INTERRUPTED",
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
	tasks, err := w.ListDetectionTasks(ctx, query.State, query.Limit)
	if err != nil {
		return problemKey[[]detectionapp.Task]("TASK_READ_FAILED", "err.tasks.taskReadFailed", nil)
	}
	return success(tasks)
}

func (s *TasksService) getTask(ctx context.Context, request GroupRequest) Result[detectionapp.Task] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	task, _, err := s.workspace.workspace.ReadDetectionTask(ctx, request.ID, false)
	if err != nil {
		return problemKey[detectionapp.Task]("NOT_FOUND", "err.tasks.notFound", nil)
	}
	return success(task)
}

func (s *TasksService) Cancel(ctx context.Context, request GroupRequest) Result[detectionapp.Task] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	task, _, err := w.ReadDetectionTask(ctx, request.ID, false)
	if err != nil {
		return problemKey[detectionapp.Task]("NOT_FOUND", "err.tasks.notFound", nil)
	}
	previous := task.State
	if previous != "queued" && previous != "running" {
		return problemKey[detectionapp.Task]("INVALID_INPUT", "err.tasks.invalidInput", nil)
	}
	task.State, task.Reason, task.FinishedAt = "cancelled", "TASK_CANCELLED", timestamp()
	if err := w.UpdateDetectionTask(ctx, task, previous); err != nil {
		return problemKey[detectionapp.Task]("TASK_SAVE_FAILED", "err.tasks.taskSaveFailed", nil)
	}
	if release := s.takePendingFor(task.ID); release != nil {
		release()
	}
	if id, cancel := s.activeTask(); id == task.ID && cancel != nil {
		cancel()
	}
	scope := DetectionScope{Scope: task.Scope, SubjectID: task.SubjectID}
	s.workspace.upsertActivity(ActivityLogEntry{
		GroupKey: "detection:" + task.ID, Time: timestamp(), Level: "warning", Category: "detection",
		Title: detectionActivityTitle(scope), TitleKey: detectionActivityTitleKey(scope),
		DetailKey: "activity.detection.cancelledDetail", Detail: locales.T("activity.detection.cancelledDetail", nil),
		Code:      "TASK_CANCELLED",
		SubjectID: task.SubjectID, Subject: detectionSubjectName(ctx, w, scope),
	})
	s.emitTask(ctx, task)
	return success(task)
}

func (s *TasksService) StartDetection(ctx context.Context, request detectionapp.Request) Result[detectionapp.Task] {
	if s.gate.Busy() {
		return problemKey[detectionapp.Task](kernel.BusyCode, "err.kernel.busy", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	return s.enqueue(ctx, request, nil)
}

func (s *TasksService) RetryEligibleTask(ctx context.Context, request RetryDetectionRequest) Result[detectionapp.Task] {
	if s.gate.Busy() {
		return problemKey[detectionapp.Task](kernel.BusyCode, "err.kernel.busy", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	task, inputs, err := s.workspace.workspace.ReadDetectionTask(ctx, request.ID, false)
	if err != nil {
		return problemKey[detectionapp.Task]("NOT_FOUND", "err.tasks.notFound", nil)
	}
	if task.State != "failed" && task.State != "cancelled" && task.State != "interrupted" {
		return problemKey[detectionapp.Task]("INVALID_INPUT", "err.tasks.retryUnavailable", nil)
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
	task := detectionapp.Task{ID: id.String(), Kind: "detection", Scope: "source", SubjectID: sourceID, State: "failed",
		Reason: kernel.BusyCode, Diagnostics: []string{kernel.BusyCode}, FinishedAt: timestamp()}
	if w.PutDetectionTask(ctx, task, detectionapp.Inputs{Request: request}) == nil {
		scope := DetectionScope{Scope: "source", SubjectID: sourceID}
		params := map[string]string{"reason": activityDetail(kernel.BusyCode)}
		s.workspace.upsertActivity(ActivityLogEntry{
			GroupKey: "detection:" + task.ID, Time: timestamp(), Level: "warning", Category: "detection",
			Title: detectionActivityTitle(scope), TitleKey: detectionActivityTitleKey(scope),
			DetailKey: "activity.detection.skipped", Params: params,
			Detail: locales.T("activity.detection.skipped", params), Code: kernel.BusyCode,
			SubjectID: sourceID, Subject: detectionSubjectName(ctx, w, scope),
		})
		s.emitTask(ctx, task)
	}
}

func (s *TasksService) enqueue(ctx context.Context, request detectionapp.Request, limitDefinitions map[string]bool) Result[detectionapp.Task] {
	release, ok := s.gate.TryLock()
	if !ok {
		return problemKey[detectionapp.Task](kernel.BusyCode, "err.kernel.busy", nil)
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	scope := DetectionScope{Scope: request.Scope, SubjectID: request.SubjectID}
	if !validDetectionScope(scope) || len(request.RequestID) == 0 || len(request.RequestID) > 128 || len(request.EndpointIDs) > 16 ||
		strings.ContainsFunc(request.RequestID, func(c rune) bool { return c < 33 || c > 126 }) {
		return problemKey[detectionapp.Task]("INVALID_INPUT", "err.tasks.scopeOrRequestInvalid", nil)
	}
	w := s.workspace.workspace
	old, prior, err := w.ReadDetectionTask(ctx, request.RequestID, true)
	if err == nil {
		if prior.Request.Scope != request.Scope || prior.Request.SubjectID != request.SubjectID || !slices.Equal(prior.Request.EndpointIDs, request.EndpointIDs) {
			return problemKey[detectionapp.Task]("REVISION_CONFLICT", "err.tasks.revisionConflict", nil)
		}
		return success(old)
	}
	if !notFoundError(err) {
		return problemKey[detectionapp.Task]("TASK_READ_FAILED", "err.tasks.existingRequestReadFailed", nil)
	}
	runtime, err := loadRuntimeSettings(ctx, w)
	if err != nil {
		return problemKey[detectionapp.Task]("WORKSPACE_UNAVAILABLE", "err.tasks.workspaceUnavailable", nil)
	}
	endpoints, ok := requestedEndpoints(runtime, request.EndpointIDs)
	if !ok {
		return problemKey[detectionapp.Task]("INVALID_INPUT", "err.tasks.endpointInvalid", nil)
	}
	definitions, _, err := readDetectionDefinitions(ctx, s.workspace, scope, false)
	if err != nil {
		return problemKey[detectionapp.Task]("SOURCE_READ_FAILED", "err.tasks.sourceReadFailed", nil)
	}
	if limitDefinitions != nil {
		definitions = slices.DeleteFunc(definitions, func(d detection.Definition) bool { return !limitDefinitions[d.DefinitionID] })
	}
	if len(definitions) == 0 {
		return problemKey[detectionapp.Task]("NOT_FOUND", "err.tasks.noDetectableDefinition", nil)
	}
	total := len(definitions) * len(endpoints)
	if total > 32000 {
		return problemKey[detectionapp.Task]("LIMIT_EXCEEDED", "err.tasks.limitExceeded", nil)
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return problemKey[detectionapp.Task]("INTERNAL_ERROR", "err.tasks.internalError", nil)
	}
	task := detectionapp.Task{ID: id.String(), Kind: "detection", Scope: request.Scope, SubjectID: request.SubjectID, State: "queued", Total: total, Diagnostics: []string{}}
	if err := w.PutDetectionTask(ctx, task, detectionapp.Inputs{Request: request, Definitions: definitions, Endpoints: endpoints}); err != nil {
		return problemKey[detectionapp.Task]("TASK_SAVE_FAILED", "err.tasks.queueUnavailable", nil)
	}
	s.reservePending(task.ID, release)
	release = nil // the worker or queued cancellation now owns the reservation
	params := map[string]string{"total": strconv.Itoa(total)}
	s.workspace.upsertActivity(ActivityLogEntry{
		GroupKey: "detection:" + task.ID, Time: timestamp(), StartedAt: timestamp(),
		Level: "info", Category: "detection", Title: detectionActivityTitle(scope), TitleKey: detectionActivityTitleKey(scope),
		DetailKey: "activity.detection.queued", Params: params, Detail: locales.T("activity.detection.queued", params),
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

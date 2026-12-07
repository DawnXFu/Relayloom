package desktop

import (
	"context"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/adapters/probe"
	detectionapp "relayloom/internal/application/detection"
	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/source"
	"relayloom/locales"
)

// The three request shapes below are the public RPC contract, so they carry no
// doc comment: the Wails generator copies one into the committed TypeScript
// bindings, and the bindings must stay byte-identical across this refactor.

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

// sourceIdentityDelta is the identity state a source commit replaced, handed to
// the detection queue so it can probe exactly the definitions that moved.
type sourceIdentityDelta struct{ prior, next source.IdentityState }

type TasksService struct {
	workspace *WorkspaceService
	tasks     *detectionapp.Service
	// runner overrides the kernel-backed probe the worker builds. Tests set it;
	// production leaves it nil so the worker resolves the bundled kernel.
	runner detectionapp.ProbeRunner
}

// NewTasksService wires the queue over one workspace and starts answering the
// source and restore hooks the workspace calls.
func NewTasksService(workspace *WorkspaceService) *TasksService {
	return newTasksService(workspace, detectionapp.DefaultTaskTimeout)
}

// newTasksService wires the queue with an explicit batch timeout. The queue
// itself — planning, task states, execution, cancellation and result reads —
// lives in application/detection; this service keeps the RPC shapes, the
// kernel-backed probe the host alone can build, and the activity rows. A
// production build uses the default timeout; a test that must observe a
// deadline builds a short one.
func newTasksService(workspace *WorkspaceService, timeout time.Duration) *TasksService {
	s := &TasksService{workspace: workspace}
	s.tasks = detectionapp.New(detectionapp.Dependencies{
		Ports:       detectionPort{workspace: workspace},
		Gate:        &workspace.gate,
		Effects:     detectionEffects{service: s},
		Runner:      s.probeRunner,
		Lock:        &workspace.mu,
		NewID:       func() (string, error) { id, err := uuid.NewRandom(); return id.String(), err },
		Now:         time.Now,
		TaskTimeout: timeout,
	})
	workspace.background.detection = func(ctx context.Context, sourceID string, delta sourceIdentityDelta) {
		s.tasks.EnqueueAutomatic(ctx, sourceID, delta.prior, delta.next)
	}
	workspace.background.interrupt = s.tasks.Interrupt
	return s
}

// probeRunner builds the kernel-backed probe for one task. The stager reads the
// data directory and the trusted binary digest, so it stays on the host; the
// use case only sees the runner port.
func (s *TasksService) probeRunner(ctx context.Context, timeout time.Duration) (detectionapp.ProbeRunner, error) {
	if s.runner != nil {
		return s.runner, nil
	}
	runtime, err := loadRuntimeSettings(ctx, s.workspace.workspace)
	if err != nil {
		return nil, err
	}
	adapterID, validator := runtime.validator(s.workspace.dataDir)
	return probe.Runner{
		Stager:  newKernelStager(validator),
		Adapter: probe.AdapterForID(adapterID),
		Timeout: timeout,
	}, nil
}

// ServiceStartup recovers the tasks a previous process left pending and starts
// the worker loop.
func (s *TasksService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	return s.tasks.Start(ctx)
}

func (s *TasksService) ServiceShutdown() error {
	s.tasks.Shutdown()
	s.tasks.Wait(2 * time.Second)
	return nil
}

// prepareShutdown stops the queue and the running probe without waiting for the
// worker loop. Quitting calls it before the Wails drain so a relaunch cannot
// find the previous process still holding the kernel reservation.
func (s *TasksService) prepareShutdown() { s.tasks.Shutdown() }

// runNext runs at most one queued task. The worker loop and the detection tests
// use it to drive the queue without a service lifetime.
func (s *TasksService) runNext(ctx context.Context) bool { return s.tasks.RunNext(ctx) }

func (s *TasksService) List(ctx context.Context, query DetectionTaskList) Result[[]detectionapp.Task] {
	tasks, failed := s.tasks.List(ctx, query.State, query.Limit)
	if failed != nil {
		return detectionFailure[[]detectionapp.Task](failed)
	}
	return success(tasks)
}

func (s *TasksService) Cancel(ctx context.Context, request GroupRequest) Result[detectionapp.Task] {
	task, failed := s.tasks.Cancel(ctx, request.ID)
	if failed != nil {
		return detectionFailure[detectionapp.Task](failed)
	}
	return success(task)
}

func (s *TasksService) StartDetection(ctx context.Context, request detectionapp.Request) Result[detectionapp.Task] {
	task, failed := s.tasks.Enqueue(ctx, request)
	if failed != nil {
		return detectionFailure[detectionapp.Task](failed)
	}
	return success(task)
}

func (s *TasksService) RetryEligibleTask(ctx context.Context, request RetryDetectionRequest) Result[detectionapp.Task] {
	task, failed := s.tasks.Retry(ctx, request.ID, request.RequestID)
	if failed != nil {
		return detectionFailure[detectionapp.Task](failed)
	}
	return success(task)
}

func (s *TasksService) ListDetectionResults(ctx context.Context, scope DetectionScope) Result[[]detection.Result] {
	results, failed := s.tasks.Results(ctx, detectionScope(scope))
	if failed != nil {
		return detectionFailure[[]detection.Result](failed)
	}
	return success(results)
}

func (s *TasksService) GetDetectionSummary(ctx context.Context, scope DetectionScope) Result[detection.Summary] {
	summary, failed := s.tasks.Summary(ctx, detectionScope(scope))
	if failed != nil {
		return detectionFailure[detection.Summary](failed)
	}
	return success(summary)
}

// detectionScope maps the RPC scope onto the use-case scope.
func detectionScope(scope DetectionScope) detectionapp.Scope {
	return detectionapp.Scope{Scope: scope.Scope, SubjectID: scope.SubjectID}
}

// detectionFailure maps one detection refusal onto the RPC code, dictionary key
// and conflict shape the transport has always returned. The use case names the
// theme; this file owns the user-facing text.
func detectionFailure[T any](failed *detectionapp.Failure) Result[T] {
	switch failed.Kind {
	case detectionapp.FailureBusy:
		return problemKey[T]("KERNEL_BUSY", "err.kernel.busy", nil)
	case detectionapp.FailureInvalidRequest:
		return problemKey[T]("INVALID_INPUT", "err.tasks.scopeOrRequestInvalid", nil)
	case detectionapp.FailureRevisionConflict:
		return problemKey[T]("REVISION_CONFLICT", "err.tasks.revisionConflict", nil)
	case detectionapp.FailureRequestRead:
		return problemKey[T]("TASK_READ_FAILED", "err.tasks.existingRequestReadFailed", nil)
	case detectionapp.FailureTaskList:
		return problemKey[T]("TASK_READ_FAILED", "err.tasks.taskReadFailed", nil)
	case detectionapp.FailureTaskSave:
		return problemKey[T]("TASK_SAVE_FAILED", "err.tasks.queueUnavailable", nil)
	case detectionapp.FailureTaskUpdate:
		return problemKey[T]("TASK_SAVE_FAILED", "err.tasks.taskSaveFailed", nil)
	case detectionapp.FailureTaskNotFound:
		return problemKey[T]("NOT_FOUND", "err.tasks.notFound", nil)
	case detectionapp.FailureCancelState:
		return problemKey[T]("INVALID_INPUT", "err.tasks.invalidInput", nil)
	case detectionapp.FailureRetryState:
		return problemKey[T]("INVALID_INPUT", "err.tasks.retryUnavailable", nil)
	case detectionapp.FailureWorkspace:
		return problemKey[T]("WORKSPACE_UNAVAILABLE", "err.tasks.workspaceUnavailable", nil)
	case detectionapp.FailureEndpoint:
		return problemKey[T]("INVALID_INPUT", "err.tasks.endpointInvalid", nil)
	case detectionapp.FailureSourceRead:
		return problemKey[T]("SOURCE_READ_FAILED", "err.tasks.sourceReadFailed", nil)
	case detectionapp.FailureNoDefinition:
		return problemKey[T]("NOT_FOUND", "err.tasks.noDetectableDefinition", nil)
	case detectionapp.FailureLimit:
		return problemKey[T]("LIMIT_EXCEEDED", "err.tasks.limitExceeded", nil)
	case detectionapp.FailureInvalidScope:
		return problemKey[T]("INVALID_INPUT", "err.detectionresults.invalidInput", nil)
	case detectionapp.FailureResultRead:
		return problemKey[T]("DETECTION_READ_FAILED", "err.detectionresults.detectionReadFailed", nil)
	default:
		return problemKey[T]("INTERNAL_ERROR", "err.tasks.internalError", nil)
	}
}

// detectionEffects renders the host side of one task change: the grouped
// activity row the activity page shows and the two change events the frontend
// refreshes on. The use case decides when each runs; this type only performs it
// and never takes the workspace lock the use case may already hold.
type detectionEffects struct{ service *TasksService }

func (e detectionEffects) TaskChanged(ctx context.Context, change detectionapp.Change) {
	scope := DetectionScope{Scope: change.Task.Scope, SubjectID: change.Task.SubjectID}
	workspace := e.service.workspace
	subject := func() string { return detectionSubjectName(ctx, workspace.workspace, scope) }
	switch change.Stage {
	case detectionapp.StageQueued:
		params := map[string]string{"total": strconv.Itoa(change.Task.Total)}
		workspace.upsertActivity(ActivityLogEntry{
			GroupKey: "detection:" + change.Task.ID, Time: timestamp(), StartedAt: timestamp(),
			Level: "info", Category: "detection", Title: detectionActivityTitle(scope), TitleKey: detectionActivityTitleKey(scope),
			DetailKey: "activity.detection.queued", Params: params, Detail: locales.T("activity.detection.queued", params),
			SubjectID: change.Task.SubjectID, Subject: subject(),
		})
	case detectionapp.StageSkipped:
		params := map[string]string{"reason": activityDetail(change.Task.Reason)}
		workspace.upsertActivity(ActivityLogEntry{
			GroupKey: "detection:" + change.Task.ID, Time: timestamp(), Level: "warning", Category: "detection",
			Title: detectionActivityTitle(scope), TitleKey: detectionActivityTitleKey(scope),
			DetailKey: "activity.detection.skipped", Params: params,
			Detail: locales.T("activity.detection.skipped", params), Code: change.Task.Reason,
			SubjectID: change.Task.SubjectID, Subject: subject(),
		})
	case detectionapp.StageCancelled:
		workspace.upsertActivity(ActivityLogEntry{
			GroupKey: "detection:" + change.Task.ID, Time: timestamp(), Level: "warning", Category: "detection",
			Title: detectionActivityTitle(scope), TitleKey: detectionActivityTitleKey(scope),
			DetailKey: "activity.detection.cancelledDetail", Detail: locales.T("activity.detection.cancelledDetail", nil),
			Code:      change.Task.Reason,
			SubjectID: change.Task.SubjectID, Subject: subject(),
		})
	case detectionapp.StageInterrupted:
		params := map[string]string{"reason": activityDetail(change.Task.Reason)}
		workspace.upsertActivity(ActivityLogEntry{
			GroupKey: "detection:" + change.Task.ID, Time: timestamp(), Level: "warning", Category: "detection",
			Title: detectionActivityTitle(scope), TitleKey: detectionActivityTitleKey(scope),
			DetailKey: "activity.detection.interrupted", Params: params,
			Detail: locales.T("activity.detection.interrupted", params), Code: change.Task.Reason,
			SubjectID: change.Task.SubjectID, Subject: subject(),
		})
	case detectionapp.StageFinished:
		workspace.upsertActivity(detectionOutcome(ctx, workspace.workspace, change.Task, change.Definitions))
	case detectionapp.StageStarted, detectionapp.StageProgress:
	}
	e.service.emitTask(ctx, change.Task)
}

// emitTask publishes the two change events a task transition wakes the UI with.
func (s *TasksService) emitTask(ctx context.Context, task detectionapp.Task) {
	if app := application.Get(); app != nil {
		settings, _ := s.workspace.workspace.Settings(ctx)
		seq := strconv.FormatInt(settings.Revision, 10)
		app.Event.Emit("task.changed", ChangeEvent{Type: "task.changed", Seq: seq, SubjectKind: "task", SubjectID: task.ID, TaskID: task.ID})
		app.Event.Emit("diagnostics.changed", ChangeEvent{Type: "diagnostics.changed", Seq: seq, SubjectKind: "task", SubjectID: task.ID, TaskID: task.ID})
	}
}

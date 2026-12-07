// Package detection owns the detection queue use cases: which definitions a
// request plans, which task states the store accepts, how a batch executes and
// cancels, and which results the current view reports.
//
// It is transport free on purpose. The host supplies the kernel reservation,
// the probe runner, the workspace lock, the activity rows and the change events
// the queue triggers; the use cases decide when each happens. A future Linux,
// macOS or Android host assembles the same queue over its own kernel and store.
//
// The caller owns the workspace lock. The queue takes it around the read/write
// sections it shares with other services and never across a probe, so a
// thirty-second batch does not stall a settings save the way the transport's
// one big lock used to.
package detection

import (
	"context"
	"errors"
	"sync"
	"time"

	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

// ErrNotFound reports a task read that found nothing. Stores translate their
// own sentinel so the use cases never import a repository package.
var ErrNotFound = errors.New("detection: not found")

// Task states and persisted reason codes. They are stored inside the sealed
// task payload, so they are part of the workspace format: keep the spelling.
const (
	StateQueued      = "queued"
	StateRunning     = "running"
	StateSucceeded   = "succeeded"
	StateFailed      = "failed"
	StateCancelled   = "cancelled"
	StateInterrupted = "interrupted"

	// CodeBusy is the reason recorded when an automatic detection could not be
	// queued because the kernel reservation was held. It matches the kernel
	// gate's own code so a persisted task and the RPC failure read the same.
	CodeBusy              = "KERNEL_BUSY"
	CodeInterrupted       = "TASK_INTERRUPTED"
	CodeCancelled         = "TASK_CANCELLED"
	CodeTimeout           = "DETECTION_TIMEOUT"
	CodeReadFailed        = "DETECTION_READ_FAILED"
	CodeSaveFailed        = "DETECTION_SAVE_FAILED"
	CodeDefinitionChanged = "DEFINITION_CHANGED"
	CodeIndeterminate     = "DETECTION_INDETERMINATE"
)

// DefaultTaskTimeout is the deadline one batch gets when nothing else is
// configured. It doubles as the marker the widened batch window keys on: a
// caller that sets its own timeout keeps it verbatim.
const DefaultTaskTimeout = 30 * time.Second

// FailureKind names the theme of one refused detection operation. The
// transport maps the theme onto its RPC code and message key: this layer
// carries neither dictionary text nor a transport code.
type FailureKind string

const (
	// FailureBusy refuses a task while the kernel reservation is held.
	FailureBusy FailureKind = "busy"
	// FailureInvalidRequest refuses a malformed scope, request id or endpoint
	// list.
	FailureInvalidRequest FailureKind = "invalid-request"
	// FailureRevisionConflict refuses a repeated request id whose scope moved.
	FailureRevisionConflict FailureKind = "revision-conflict"
	// FailureRequestRead reports a read of the existing request that failed.
	FailureRequestRead FailureKind = "request-read"
	// FailureTaskList reports a task list read that failed.
	FailureTaskList FailureKind = "task-list"
	// FailureTaskSave reports a queued task the store refused.
	FailureTaskSave FailureKind = "task-save"
	// FailureTaskUpdate reports a task transition the store refused.
	FailureTaskUpdate FailureKind = "task-update"
	// FailureTaskNotFound refuses a task id the workspace does not hold.
	FailureTaskNotFound FailureKind = "task-not-found"
	// FailureCancelState refuses to cancel a task that already finished.
	FailureCancelState FailureKind = "cancel-state"
	// FailureRetryState refuses to retry a task that is still pending.
	FailureRetryState FailureKind = "retry-state"
	// FailureWorkspace reports the runtime settings a request depends on.
	FailureWorkspace FailureKind = "workspace"
	// FailureEndpoint refuses an endpoint id the workspace cannot serve.
	FailureEndpoint FailureKind = "endpoint"
	// FailureSourceRead reports a source graph or connection read that failed.
	FailureSourceRead FailureKind = "source-read"
	// FailureNoDefinition refuses a request whose scope resolves to nothing.
	FailureNoDefinition FailureKind = "no-definition"
	// FailureLimit refuses a plan past the probe ceiling.
	FailureLimit FailureKind = "limit"
	// FailureInvalidScope refuses a malformed read scope.
	FailureInvalidScope FailureKind = "invalid-scope"
	// FailureResultRead reports a result read that failed.
	FailureResultRead FailureKind = "result-read"
	// FailureInternal reports a task identity that could not be generated.
	FailureInternal FailureKind = "internal"
)

// Failure is one refused detection operation.
type Failure struct{ Kind FailureKind }

func (f *Failure) Error() string { return "detection: " + string(f.Kind) }

func failure(kind FailureKind) *Failure { return &Failure{Kind: kind} }

// Scope names the definitions one read or request covers: the whole workspace,
// one source, one node or one connection definition.
type Scope struct {
	Scope     string
	SubjectID string
}

// NodeConnection is one stored node's probe connection, resolved from the
// workspace a request belongs to.
type NodeConnection struct {
	DefinitionID string
	Connection   source.Connection
}

// Ports is the workspace access the detection use cases consume. Every method
// is a plain read or write: the queue holds the workspace lock around the
// calls that share state with other services, exactly where the transport did.
type Ports interface {
	// Task store.
	ReadTask(ctx context.Context, key string, byRequest bool) (Task, Inputs, error)
	ListTasks(ctx context.Context, state string, limit int) ([]Task, error)
	PutTask(ctx context.Context, task Task, inputs Inputs) error
	UpdateTask(ctx context.Context, task Task, expectedState string) error
	// Results.
	SaveResult(ctx context.Context, result detection.Result) error
	Results(ctx context.Context, fingerprints map[string]string) ([]detection.Result, error)
	// Workspace view.
	Configurations(ctx context.Context) ([]resources.Configuration, error)
	WorkspaceCatalog(ctx context.Context) (resources.WorkspaceCatalog, error)
	ReadSourceGraph(ctx context.Context, sourceID string) ([]byte, error)
	Connections(ctx context.Context, sourceID string, nodeIDs []string) ([]NodeConnection, error)
	// Endpoint resolves the one effective probe target from the runtime
	// settings a request inherits.
	Endpoint(ctx context.Context) (detection.Endpoint, error)
	// Epoch is the workspace generation a restore invalidates. The caller holds
	// the workspace lock.
	Epoch() uint64
}

// Gate is the workspace-wide kernel reservation a queued task holds until it
// finishes. It is host state: the desktop keeps one per workspace so two
// workspaces never share the slot, and a host without a kernel passes a gate
// that always succeeds.
type Gate interface {
	Busy() bool
	TryLock() (release func(), ok bool)
}

// RunnerFactory builds the probe runner for one task. The host owns the kernel
// stager and the adapter choice, so the use case only sees the port; the
// deadline lets the host stop a runner at the same instant the task expires.
type RunnerFactory func(ctx context.Context, timeout time.Duration) (ProbeRunner, error)

// Stage names why a task changed. The host renders the matching activity row
// and emits the change events; the use case owns when each happens.
type Stage string

const (
	// StageQueued records a task that is now waiting for the worker.
	StageQueued Stage = "queued"
	// StageSkipped records an automatic request the busy kernel refused; the
	// task row already exists and is failed.
	StageSkipped Stage = "skipped"
	// StageStarted reports a task that began probing. It carries no activity of
	// its own — the queued row is already open.
	StageStarted Stage = "started"
	// StageProgress reports one stored probe result.
	StageProgress Stage = "progress"
	// StageCancelled records a user cancellation.
	StageCancelled Stage = "cancelled"
	// StageInterrupted records a task a restart or a restore cut short.
	StageInterrupted Stage = "interrupted"
	// StageFinished records the folded outcome of a finished task.
	StageFinished Stage = "finished"
)

// Change is one task state change the host has to surface. Definitions carries
// the definitions the finished task planned, so the outcome row can name every
// result; it is nil for the other stages.
type Change struct {
	Stage       Stage
	Task        Task
	Definitions []detection.Definition
}

// Effects renders a task change: the localized activity row, the outage log and
// the two change events the frontend subscribes to. The use case decides when;
// the host decides how. The calls run where the transport used to emit, which
// means some of them hold the workspace lock: effects must not take it again.
type Effects interface {
	TaskChanged(ctx context.Context, change Change)
}

// Dependencies wire one queue instance. The host supplies the workspace lock,
// the kernel reservation and the probe runner; tests supply fakes.
type Dependencies struct {
	Ports   Ports
	Gate    Gate
	Effects Effects
	Runner  RunnerFactory
	// Lock is the workspace mutex. It is the concrete type, not sync.Locker,
	// because shutdown must release a queued reservation without waiting for a
	// holder: the transport can quit while a settings save owns the lock.
	Lock        *sync.Mutex
	NewID       func() (string, error)
	Now         func() time.Time
	TaskTimeout time.Duration
}

// Service owns the detection queue of one workspace.
type Service struct {
	ports       Ports
	gate        Gate
	effects     Effects
	runner      RunnerFactory
	lock        *sync.Mutex
	newID       func() (string, error)
	now         func() time.Time
	taskTimeout time.Duration

	wakeup chan struct{}

	// lifecycle guards the cancel handles and the running task id. It is a leaf
	// mutex: nothing may take the workspace lock while holding it, so shutdown
	// can stop the active probe even when a caller is holding the workspace
	// lock.
	lifecycle      sync.Mutex
	pendingID      string
	releasePending func()
	stop           context.CancelFunc
	stopped        chan struct{}
	activeID       string
	cancelActive   context.CancelFunc
}

// New wires the queue. NewID and Now fall back to a zero identity and the wall
// clock so a caller does not have to supply trivia; a real host always does.
func New(deps Dependencies) *Service {
	newID := deps.NewID
	if newID == nil {
		newID = func() (string, error) { return "", nil }
	}
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	timeout := deps.TaskTimeout
	if timeout <= 0 {
		timeout = DefaultTaskTimeout
	}
	return &Service{
		ports:       deps.Ports,
		gate:        deps.Gate,
		effects:     deps.Effects,
		runner:      deps.Runner,
		lock:        deps.Lock,
		newID:       newID,
		now:         now,
		taskTimeout: timeout,
		wakeup:      make(chan struct{}, 1),
	}
}

// Start marks every task a previous process left pending as interrupted and
// then drives the queue until Shutdown. The recovery takes the workspace lock
// because it writes task rows another caller may be reading.
func (s *Service) Start(ctx context.Context) error {
	s.lock.Lock()
	err := s.recoverInterrupted(ctx)
	s.lock.Unlock()
	if err != nil {
		return err
	}
	workerCtx, stop := context.WithCancel(ctx)
	stopped := make(chan struct{})
	s.lifecycle.Lock()
	s.stopped, s.stop = stopped, stop
	s.lifecycle.Unlock()
	go func() {
		defer close(stopped)
		for workerCtx.Err() == nil {
			if s.RunNext(workerCtx) {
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

// Shutdown interrupts the queued and running detection without waiting for the
// worker to notice. A probe started here can hold the kernel reservation for the
// whole task timeout, so quitting cancels it before the host drains its
// services instead of leaving a kernel child process behind for the relaunch.
//
// Cancelling must not depend on the workspace lock: quitting can happen while
// another goroutine holds it, and a skipped cancel leaves the kernel child
// running until its timeout. Only the queued reservation, which lives in
// workspace state, needs the lock, and it is skipped when the lock is held.
func (s *Service) Shutdown() {
	s.lifecycle.Lock()
	stop, cancel := s.stop, s.cancelActive
	s.lifecycle.Unlock()
	if stop != nil {
		stop()
	}
	if cancel != nil {
		cancel()
	}
	if s.lock.TryLock() {
		if _, release := s.takePending(); release != nil {
			release()
		}
		s.lock.Unlock()
	}
}

// Wait bounds how long the host waits for the worker loop to exit, so slow
// network I/O or a probe never leaves a headless zombie process behind.
func (s *Service) Wait(limit time.Duration) {
	s.lifecycle.Lock()
	stopped := s.stopped
	s.lifecycle.Unlock()
	if stopped == nil {
		return
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-stopped:
	case <-timer.C:
	}
}

// Interrupt stops the queued and running detection of the current workspace and
// marks both states interrupted. A workspace restore calls it before replacing
// the database, so nothing writes to the file that is about to change.
func (s *Service) Interrupt(ctx context.Context) {
	if _, release := s.takePending(); release != nil {
		release()
	}
	if cancel := s.activeCancel(); cancel != nil {
		cancel()
	}
	_ = s.recoverInterrupted(ctx)
	s.wake()
}

func (s *Service) recoverInterrupted(ctx context.Context) error {
	for _, state := range []string{StateQueued, StateRunning} {
		tasks, err := s.ports.ListTasks(ctx, state, 256)
		if err != nil {
			return err
		}
		for _, task := range tasks {
			task.State, task.Reason, task.FinishedAt = StateInterrupted, CodeInterrupted, s.stamp()
			if err := s.ports.UpdateTask(ctx, task, state); err != nil {
				return err
			}
			s.changed(ctx, StageInterrupted, task, nil)
		}
	}
	return nil
}

// changed reports one task transition to the host.
func (s *Service) changed(ctx context.Context, stage Stage, task Task, definitions []detection.Definition) {
	if s.effects == nil {
		return
	}
	s.effects.TaskChanged(ctx, Change{Stage: stage, Task: task, Definitions: definitions})
}

func (s *Service) wake() {
	select {
	case s.wakeup <- struct{}{}:
	default:
	}
}

// stamp formats a persisted task timestamp. Task payloads are part of the
// workspace format, so the layout is fixed.
func (s *Service) stamp() string { return s.now().UTC().Format(time.RFC3339Nano) }

// takePending transfers the reservation and names the task it belonged to. It
// takes only the leaf lifecycle mutex, so callers may hold the workspace lock
// but are not required to: a restore interrupts detection without it.
func (s *Service) takePending() (string, func()) {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	id, release := s.pendingID, s.releasePending
	s.pendingID, s.releasePending = "", nil
	return id, release
}

// takePendingFor transfers the reservation only when it belongs to id, so a
// cancel cannot release another task's kernel reservation.
func (s *Service) takePendingFor(id string) func() {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	if s.pendingID != id {
		return nil
	}
	release := s.releasePending
	s.pendingID, s.releasePending = "", nil
	return release
}

// reservePending records a new reservation. The caller holds the workspace lock.
func (s *Service) reservePending(id string, release func()) {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	s.pendingID, s.releasePending = id, release
}

// claimActive records the running task and its cancel handle. The caller holds
// the workspace lock, which is always taken before the leaf lifecycle mutex.
func (s *Service) claimActive(id string, cancel context.CancelFunc) {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	s.activeID, s.cancelActive = id, cancel
}

// releaseActive clears the running task if it is still the one named by id.
func (s *Service) releaseActive(id string) {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	if s.activeID == id {
		s.activeID, s.cancelActive = "", nil
	}
}

// activeTask reports the running task id and its cancel handle.
func (s *Service) activeTask() (string, context.CancelFunc) {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	return s.activeID, s.cancelActive
}

// activeCancel returns the running probe's cancel handle without needing the
// workspace mutex.
func (s *Service) activeCancel() context.CancelFunc {
	_, cancel := s.activeTask()
	return cancel
}

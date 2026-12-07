package detection

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

// These tests assemble the queue over fakes only: no Wails, no SQLite and no
// desktop package. They pin the decisions that moved out of the transport —
// batch window, scope shape, request idempotency, the busy refusal and the
// stale-definition drop — without standing up a workspace.

const testSourceID = "11111111-1111-1111-1111-111111111111"

// fakeStore implements the ports with function fields, so each test states only
// the store behaviour it depends on. An unset method answers the empty value.
type fakeStore struct {
	readTask       func(ctx context.Context, key string, byRequest bool) (Task, Inputs, error)
	listTasks      func(ctx context.Context, state string, limit int) ([]Task, error)
	putTask        func(ctx context.Context, task Task, inputs Inputs) error
	updateTask     func(ctx context.Context, task Task, expected string) error
	saveResult     func(ctx context.Context, result detection.Result) error
	results        func(ctx context.Context, fingerprints map[string]string) ([]detection.Result, error)
	configurations func(ctx context.Context) ([]resources.Configuration, error)
	catalog        func(ctx context.Context) (resources.WorkspaceCatalog, error)
	readGraph      func(ctx context.Context, sourceID string) ([]byte, error)
	connections    func(ctx context.Context, sourceID string, ids []string) ([]NodeConnection, error)
	endpoint       func(ctx context.Context) (detection.Endpoint, error)
	epoch          func() uint64
}

func (f *fakeStore) ReadTask(ctx context.Context, key string, byRequest bool) (Task, Inputs, error) {
	if f.readTask == nil {
		return Task{}, Inputs{}, ErrNotFound
	}
	return f.readTask(ctx, key, byRequest)
}

func (f *fakeStore) ListTasks(ctx context.Context, state string, limit int) ([]Task, error) {
	if f.listTasks == nil {
		return nil, nil
	}
	return f.listTasks(ctx, state, limit)
}

func (f *fakeStore) PutTask(ctx context.Context, task Task, inputs Inputs) error {
	if f.putTask == nil {
		return nil
	}
	return f.putTask(ctx, task, inputs)
}

func (f *fakeStore) UpdateTask(ctx context.Context, task Task, expected string) error {
	if f.updateTask == nil {
		return nil
	}
	return f.updateTask(ctx, task, expected)
}

func (f *fakeStore) SaveResult(ctx context.Context, result detection.Result) error {
	if f.saveResult == nil {
		return nil
	}
	return f.saveResult(ctx, result)
}

func (f *fakeStore) Results(ctx context.Context, fingerprints map[string]string) ([]detection.Result, error) {
	if f.results == nil {
		return nil, nil
	}
	return f.results(ctx, fingerprints)
}

func (f *fakeStore) Configurations(ctx context.Context) ([]resources.Configuration, error) {
	if f.configurations == nil {
		return nil, nil
	}
	return f.configurations(ctx)
}

func (f *fakeStore) WorkspaceCatalog(ctx context.Context) (resources.WorkspaceCatalog, error) {
	if f.catalog == nil {
		return resources.WorkspaceCatalog{}, nil
	}
	return f.catalog(ctx)
}

func (f *fakeStore) ReadSourceGraph(ctx context.Context, sourceID string) ([]byte, error) {
	if f.readGraph == nil {
		return nil, nil
	}
	return f.readGraph(ctx, sourceID)
}

func (f *fakeStore) Connections(ctx context.Context, sourceID string, ids []string) ([]NodeConnection, error) {
	if f.connections == nil {
		return nil, nil
	}
	return f.connections(ctx, sourceID, ids)
}

func (f *fakeStore) Endpoint(ctx context.Context) (detection.Endpoint, error) {
	if f.endpoint == nil {
		return detection.Endpoint{ID: defaultEndpointID, TCPURL: "https://example.com/generate_204"}, nil
	}
	return f.endpoint(ctx)
}

func (f *fakeStore) Epoch() uint64 {
	if f.epoch == nil {
		return 0
	}
	return f.epoch()
}

// openGate accepts every reservation.
type openGate struct{}

func (openGate) Busy() bool              { return false }
func (openGate) TryLock() (func(), bool) { return func() {}, true }

// busyGate reports a held kernel reservation.
type busyGate struct{}

func (busyGate) Busy() bool              { return true }
func (busyGate) TryLock() (func(), bool) { return nil, false }

// recordedChange is one stage the host was asked to render.
type recordedChange struct {
	stage Stage
	task  Task
}

// recordingEffects remembers every task change.
type recordingEffects struct{ changes []recordedChange }

func (e *recordingEffects) TaskChanged(_ context.Context, change Change) {
	e.changes = append(e.changes, recordedChange{stage: change.Stage, task: change.Task})
}

func (e *recordingEffects) stages() []Stage {
	stages := make([]Stage, len(e.changes))
	for i, change := range e.changes {
		stages[i] = change.stage
	}
	return stages
}

// countingRunner counts batches instead of probing.
type countingRunner struct{ batches int }

func (r *countingRunner) ProbeBatch(context.Context, []ProbeTarget, func(int, detection.Result)) string {
	r.batches++
	return ""
}

func TestBatchTimeout(t *testing.T) {
	cases := []struct {
		configured, expected time.Duration
		total                int
	}{
		{DefaultTaskTimeout, DefaultTaskTimeout, 1},
		{DefaultTaskTimeout, 45 * time.Second, 3},
		{DefaultTaskTimeout, 10 * time.Minute, 100},
		{50 * time.Millisecond, 50 * time.Millisecond, 100},
		{time.Minute, time.Minute, 100},
	}
	for _, item := range cases {
		if got := batchTimeout(item.configured, item.total); got != item.expected {
			t.Fatalf("batchTimeout(%d) with %v = %v, want %v", item.total, item.configured, got, item.expected)
		}
	}
}

func TestValidScope(t *testing.T) {
	other := "22222222-2222-2222-2222-222222222222"
	cases := []struct {
		scope Scope
		want  bool
	}{
		{Scope{Scope: "all"}, true},
		{Scope{Scope: "all", SubjectID: testSourceID}, false},
		{Scope{Scope: "source", SubjectID: testSourceID}, true},
		{Scope{Scope: "node", SubjectID: other}, true},
		{Scope{Scope: "definition", SubjectID: testSourceID}, true},
		{Scope{Scope: "definition", SubjectID: "not-a-uuid"}, false},
		{Scope{Scope: "source"}, false},
		{Scope{Scope: "regular-expression", SubjectID: testSourceID}, false},
	}
	for _, item := range cases {
		if got := validScope(item.scope); got != item.want {
			t.Fatalf("validScope(%+v) = %v, want %v", item.scope, got, item.want)
		}
	}
}

// TestEnqueueAutomaticRecordsTheBusyRefusal keeps the promise the transport
// made: an automatic detection the held kernel refuses becomes a failed task,
// not a silent drop, so the activity log can explain it.
func TestEnqueueAutomaticRecordsTheBusyRefusal(t *testing.T) {
	var stored Task
	var storedInputs Inputs
	store := &fakeStore{putTask: func(_ context.Context, task Task, inputs Inputs) error {
		stored, storedInputs = task, inputs
		return nil
	}}
	effects := &recordingEffects{}
	service := New(Dependencies{
		Ports: store, Gate: busyGate{}, Effects: effects,
		Lock: &sync.Mutex{}, NewID: func() (string, error) { return "task-id", nil },
	})
	prior := source.IdentityState{}
	next := source.IdentityState{Definitions: []source.DefinitionAnchor{{ID: "definition", NodeID: "node", Fingerprint: "changed", Present: true}}}
	service.EnqueueAutomatic(context.Background(), testSourceID, prior, next)
	if stored.ID != "task-id" || stored.State != StateFailed || stored.Reason != CodeBusy {
		t.Fatalf("busy refusal stored %+v", stored)
	}
	if storedInputs.Request.Scope != "source" || storedInputs.Request.SubjectID != testSourceID {
		t.Fatalf("busy refusal lost its request: %+v", storedInputs.Request)
	}
	if stages := effects.stages(); len(stages) != 1 || stages[0] != StageSkipped {
		t.Fatalf("busy refusal reported %v", stages)
	}
}

// TestEnqueueAutomaticIgnoresAnUnchangedIdentity keeps the delta rule: a
// refresh that moved nothing queues no probe.
func TestEnqueueAutomaticIgnoresAnUnchangedIdentity(t *testing.T) {
	puts := 0
	store := &fakeStore{putTask: func(context.Context, Task, Inputs) error {
		puts++
		return nil
	}}
	service := New(Dependencies{
		Ports: store, Gate: openGate{}, Lock: &sync.Mutex{},
		NewID: func() (string, error) { return "task-id", nil },
	})
	state := source.IdentityState{Definitions: []source.DefinitionAnchor{{ID: "definition", Fingerprint: "same", Present: true}}}
	service.EnqueueAutomatic(context.Background(), testSourceID, state, state)
	if puts != 0 {
		t.Fatalf("unchanged identity queued %d tasks", puts)
	}
}

func TestEnqueueAnswersARepeatedRequest(t *testing.T) {
	existing := Task{ID: "stored", State: StateSucceeded}
	request := Request{Scope: "source", SubjectID: testSourceID, RequestID: "request"}
	store := &fakeStore{readTask: func(_ context.Context, key string, byRequest bool) (Task, Inputs, error) {
		if !byRequest || key != request.RequestID {
			return Task{}, Inputs{}, ErrNotFound
		}
		return existing, Inputs{Request: request}, nil
	}}
	service := New(Dependencies{Ports: store, Gate: openGate{}, Lock: &sync.Mutex{}})
	task, failed := service.Enqueue(context.Background(), request)
	if failed != nil {
		t.Fatalf("repeated request refused: %v", failed)
	}
	if task.ID != existing.ID {
		t.Fatalf("repeated request returned %+v", task)
	}
}

func TestEnqueueRefusesAReusedRequestForAnotherScope(t *testing.T) {
	request := Request{Scope: "source", SubjectID: testSourceID, RequestID: "request"}
	moved := request
	moved.Scope = "all"
	moved.SubjectID = ""
	store := &fakeStore{readTask: func(_ context.Context, key string, byRequest bool) (Task, Inputs, error) {
		if !byRequest {
			return Task{}, Inputs{}, ErrNotFound
		}
		return Task{ID: "stored"}, Inputs{Request: moved}, nil
	}}
	service := New(Dependencies{Ports: store, Gate: openGate{}, Lock: &sync.Mutex{}})
	_, failed := service.Enqueue(context.Background(), request)
	if failed == nil || failed.Kind != FailureRevisionConflict {
		t.Fatalf("reused request id answered %+v", failed)
	}
}

func TestCancelRefusesAFinishedTask(t *testing.T) {
	store := &fakeStore{readTask: func(context.Context, string, bool) (Task, Inputs, error) {
		return Task{ID: "task", State: StateSucceeded}, Inputs{}, nil
	}}
	service := New(Dependencies{Ports: store, Gate: openGate{}, Lock: &sync.Mutex{}})
	_, failed := service.Cancel(context.Background(), "task")
	if failed == nil || failed.Kind != FailureCancelState {
		t.Fatalf("finished task cancel answered %+v", failed)
	}
}

// TestRunNextDropsAStaleDefinition drives one whole queue cycle over fakes: the
// request plans a definition, the workspace moves before the worker runs, and
// the stale probe is recorded as indeterminate instead of being sent to the
// kernel.
func TestRunNextDropsAStaleDefinition(t *testing.T) {
	ctx := t.Context()
	fingerprint := "old"
	var (
		mu       sync.Mutex
		stored   Task
		inputs   Inputs
		results  []detection.Result
		finished []string
		epoch    uint64 = 7
	)
	store := &fakeStore{
		readTask: func(_ context.Context, key string, byRequest bool) (Task, Inputs, error) {
			mu.Lock()
			defer mu.Unlock()
			if byRequest {
				if stored.ID == "" {
					return Task{}, Inputs{}, ErrNotFound
				}
				return stored, inputs, nil
			}
			return stored, inputs, nil
		},
		putTask: func(_ context.Context, task Task, value Inputs) error {
			mu.Lock()
			defer mu.Unlock()
			stored, inputs = task, value
			return nil
		},
		updateTask: func(_ context.Context, task Task, expected string) error {
			mu.Lock()
			defer mu.Unlock()
			stored = task
			if task.State == StateSucceeded || task.State == StateFailed {
				finished = append(finished, task.ID)
			}
			return nil
		},
		saveResult: func(_ context.Context, result detection.Result) error {
			mu.Lock()
			defer mu.Unlock()
			results = append(results, result)
			return nil
		},
		configurations: func(context.Context) ([]resources.Configuration, error) {
			mu.Lock()
			defer mu.Unlock()
			return []resources.Configuration{{
				ID: "config", Scope: []resources.Ref{{Kind: "source", ID: testSourceID}},
				Snapshot: &resources.ConfigurationSnapshot{Sources: []resources.OwnedSource{{
					ID: resources.SourceID(testSourceID),
					Nodes: []resources.OwnedNode{{
						ID: "node", DefinitionID: "definition", Fingerprint: fingerprint,
						Connection: source.Connection{Server: "127.0.0.1", Port: 8021},
					}},
				}}},
			}}, nil
		},
		catalog: func(context.Context) (resources.WorkspaceCatalog, error) {
			return resources.WorkspaceCatalog{Identities: map[string]resources.Identity{
				testSourceID: {Kind: "source"},
			}}, nil
		},
		epoch: func() uint64 { return epoch },
	}
	effects := &recordingEffects{}
	runner := &countingRunner{}
	service := New(Dependencies{
		Ports: store, Gate: openGate{}, Effects: effects, Lock: &sync.Mutex{},
		Runner: func(context.Context, time.Duration) (ProbeRunner, error) { return runner, nil },
		NewID:  func() (string, error) { return "task", nil },
		Now:    func() time.Time { return time.Unix(0, 0) },
	})
	request := Request{Scope: "source", SubjectID: testSourceID, RequestID: "request"}
	task, failed := service.Enqueue(ctx, request)
	if failed != nil {
		t.Fatalf("enqueue refused: %v", failed)
	}
	if task.Total != 1 || task.State != StateQueued {
		t.Fatalf("planned %+v", task)
	}

	// The connection moves after the request was planned and before the worker
	// picks it up.
	mu.Lock()
	fingerprint = "new"
	mu.Unlock()

	if !service.RunNext(ctx) {
		t.Fatal("worker ran no task")
	}
	if runner.batches != 0 {
		t.Fatalf("stale definition reached the kernel: %d batches", runner.batches)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(results) != 1 || results[0].Reason != CodeDefinitionChanged || results[0].TCPState != detection.Indeterminate {
		t.Fatalf("stale definition stored %+v", results)
	}
	if stored.State != StateFailed || stored.Reason != CodeDefinitionChanged || stored.Progress != 1 {
		t.Fatalf("stale task finished %+v", stored)
	}
	if len(finished) != 1 || finished[0] != "task" {
		t.Fatalf("finished tasks %v", finished)
	}
	want := []Stage{StageQueued, StageStarted, StageProgress, StageFinished}
	if got := effects.stages(); !equalStages(got, want) {
		t.Fatalf("stages %v, want %v", got, want)
	}
}

func equalStages(got, want []Stage) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// TestScopeReadRefusesAMalformedScope keeps the read entry points from touching
// the store with a scope the workspace cannot resolve.
func TestScopeReadRefusesAMalformedScope(t *testing.T) {
	service := New(Dependencies{Ports: &fakeStore{}, Gate: openGate{}, Lock: &sync.Mutex{}})
	if _, failed := service.Results(context.Background(), Scope{Scope: "definition", SubjectID: "x"}); failed == nil || failed.Kind != FailureInvalidScope {
		t.Fatalf("results accepted a malformed scope: %+v", failed)
	}
	if _, failed := service.Summary(context.Background(), Scope{Scope: "nope"}); failed == nil || failed.Kind != FailureInvalidScope {
		t.Fatalf("summary accepted a malformed scope: %+v", failed)
	}
}

var errUnexpectedRead = errors.New("unexpected read")

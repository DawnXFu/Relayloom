package generationruntime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
)

// fakeStore implements Ports with the same compare-and-set rules the SQLite
// repository enforces, so a test that passes here would pass against the real
// workspace and vice versa.
type fakeStore struct {
	mu      sync.Mutex
	seq     int64
	scanSeq int64
	epoch   uint64
	configs []resources.Configuration
	plans   map[string]generation.Plan
	states  map[string]generation.State
	changes chan struct{}
	commits int
	refused int
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		seq: 1, scanSeq: 1, epoch: 1,
		plans:   make(map[string]generation.Plan),
		states:  make(map[string]generation.State),
		changes: make(chan struct{}, 1),
	}
}

// addTarget publishes one configuration with a single target and returns the
// target id.
func (s *fakeStore) addTarget(configID, name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	target := resources.Target{ID: "target-" + configID, Format: "mihomo"}
	s.configs = append(s.configs, resources.Configuration{ID: configID, Name: name, Targets: []resources.Target{target}})
	return target.ID
}

func (s *fakeStore) wake() {
	select {
	case s.changes <- struct{}{}:
	default:
	}
}

// write models any ordinary workspace write: the change sequence moves and the
// schedule of the targets it touched becomes dirty on the next reservation.
func (s *fakeStore) write() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	s.scanSeq = s.seq
}

// advanceGeneration models a workspace restore.
func (s *fakeStore) advanceGeneration() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.epoch++
	s.seq++
	s.scanSeq = s.seq
}

func (s *fakeStore) Scan(context.Context) (Scan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Scan{ChangeSeq: s.scanSeq, Epoch: s.epoch, Configurations: slices.Clone(s.configs)}, nil
}

func (s *fakeStore) Changes() <-chan struct{} { return s.changes }

func (s *fakeStore) ReadPlan(_ context.Context, targetID string) (generation.Plan, error) {
	return s.planOf(targetID), nil
}

func (s *fakeStore) ReadState(_ context.Context, targetID string) (generation.State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.states[targetID]
	state.Artifact = slices.Clone(state.Artifact)
	return state, nil
}

func (s *fakeStore) ReservePlan(_ context.Context, targetID string, sequence int64, hash string, now int64) (generation.Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sequence != s.seq {
		return generation.Plan{}, ErrConflict
	}
	plan, known := s.plans[targetID]
	if !known {
		plan = generation.Plan{DesiredEpoch: 1, ObservedSeq: sequence, DependencyHash: hash, FirstDirtyAt: now, LastDirtyAt: now}
		s.plans[targetID] = plan
		return plan, nil
	}
	if plan.DependencyHash != hash {
		if plan.DesiredEpoch == plan.AppliedEpoch {
			plan.FirstDirtyAt = now
		}
		plan.DesiredEpoch++
		plan.LastDirtyAt = now
	}
	plan.ObservedSeq = sequence
	plan.DependencyHash = hash
	s.plans[targetID] = plan
	return plan, nil
}

func (s *fakeStore) Commit(_ context.Context, epoch uint64, targetID string, plan generation.Plan, state generation.State) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if epoch != s.epoch {
		return ErrSuperseded
	}
	current := s.plans[targetID]
	if current.DesiredEpoch != plan.DesiredEpoch || current.DependencyHash != plan.DependencyHash ||
		current.ObservedSeq != s.seq || current.AppliedEpoch >= current.DesiredEpoch {
		s.refused++
		return ErrConflict
	}
	current.AppliedEpoch = current.DesiredEpoch
	s.plans[targetID] = current
	state.Artifact = slices.Clone(state.Artifact)
	s.states[targetID] = state
	s.commits++
	return nil
}

func (s *fakeStore) ReadRecord(_ context.Context, targetID string) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.states[targetID]
	state.Artifact = slices.Clone(state.Artifact)
	return Record{State: state, Plan: s.plans[targetID]}, nil
}

func (s *fakeStore) commitCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.commits
}

func (s *fakeStore) planOf(targetID string) generation.Plan {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.plans[targetID]
}

// fakeResolver renders a marker derived from the current version so a test can
// tell the published bytes apart. The render hook lets a test hold one
// execution open and inspect what the runtime does meanwhile.
type fakeResolver struct {
	mu       sync.Mutex
	version  string
	fail     error
	renderFn func()
	renders  atomic.Int64
	peak     atomic.Int64
	running  atomic.Int64
}

func (f *fakeResolver) Target(_ context.Context, config resources.Configuration, target resources.Target, previous map[string]string) (generation.FullSnapshot, []generation.Diagnostic, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	full := generation.FullSnapshot{Snapshot: generation.Snapshot{Target: target}}
	full.Nodes = []generation.Selection{{NodeID: "node-1", Definition: generation.Definition{ID: "def-" + f.version, Name: "Node"}}}
	return full, nil, nil
}

func (f *fakeResolver) DependencyHash(generation.FullSnapshot, resources.Configuration, []generation.Diagnostic) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return "hash-" + f.version, nil
}

func (f *fakeResolver) Render(generation.FullSnapshot) ([]byte, []generation.Diagnostic, error) {
	f.renders.Add(1)
	if current := f.running.Add(1); current > f.peak.Load() {
		f.peak.Store(current)
	}
	defer f.running.Add(-1)
	if hook := f.hook(); hook != nil {
		hook()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return nil, nil, f.fail
	}
	return []byte("artifact:" + f.version), nil, nil
}

func (f *fakeResolver) hook() func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.renderFn
}

func (f *fakeResolver) setVersion(version string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.version = version
}

func (f *fakeResolver) setFailure(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = err
}

func (f *fakeResolver) setRenderHook(hook func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renderFn = hook
}

type recorder struct {
	mu   sync.Mutex
	last Publication
	all  []Publication
}

func (r *recorder) Published(publication Publication) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last = publication
	r.all = append(r.all, publication)
}

func (r *recorder) latest() (Publication, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.all) == 0 {
		return Publication{}, false
	}
	return r.last, true
}

func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// stateOf reads the published state the way a status reader would.
func stateOf(store *fakeStore, targetID string) generation.State {
	state, err := store.ReadState(context.Background(), targetID)
	if err != nil {
		panic(err)
	}
	return state
}

func TestRunPublishesWhatTheSequenceSaysIsPending(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	store := newFakeStore()
	targetID := store.addTarget("config-1", "Config One")
	resolver := &fakeResolver{version: "v1"}
	runtime := New(store, resolver, Options{})
	var running sync.WaitGroup
	running.Go(func() { runtime.Run(ctx) })
	// Cancel before waiting: Run only returns once its executions are done.
	defer func() {
		cancel()
		running.Wait()
	}()

	waitFor(t, "the first publication", func() bool { return string(stateOf(store, targetID).Artifact) == "artifact:v1" })
	if plan := store.planOf(targetID); plan.DesiredEpoch != 1 || plan.AppliedEpoch != 1 {
		t.Fatalf("unexpected plan after the first publication: %+v", plan)
	}
	// The notification only has to wake the loop: the sequence decides what is
	// still pending, so a plain write followed by a signal republishes.
	resolver.setVersion("v2")
	store.write()
	store.wake()
	waitFor(t, "the second publication", func() bool { return string(stateOf(store, targetID).Artifact) == "artifact:v2" })
	if plan := store.planOf(targetID); plan.DesiredEpoch != 2 || plan.AppliedEpoch != 2 {
		t.Fatalf("the same inputs republished twice: %+v", plan)
	}
}

type countingStore struct {
	*fakeStore
	stateReads, reservations int
}

func (s *countingStore) ReadState(ctx context.Context, targetID string) (generation.State, error) {
	s.stateReads++
	return s.fakeStore.ReadState(ctx, targetID)
}

func (s *countingStore) ReservePlan(ctx context.Context, targetID string, seq int64, hash string, now int64) (generation.Plan, error) {
	s.reservations++
	return s.fakeStore.ReservePlan(ctx, targetID, seq, hash, now)
}

type countingResolver struct {
	*fakeResolver
	targetReads int
}

func (r *countingResolver) Target(ctx context.Context, config resources.Configuration, target resources.Target, previous map[string]string) (generation.FullSnapshot, []generation.Diagnostic, error) {
	r.targetReads++
	return r.fakeResolver.Target(ctx, config, target, previous)
}

func TestPlanningSkipsSettledTargetsUntilTheWorkspaceChanges(t *testing.T) {
	ctx := t.Context()
	store := &countingStore{fakeStore: newFakeStore()}
	resolver := &countingResolver{fakeResolver: &fakeResolver{version: "v1"}}
	runtime := New(store, resolver, Options{})
	const targets = 32
	for i := range targets {
		id := fmt.Sprint(i)
		store.addTarget(id, id)
	}
	jobs, retry := runtime.Pending(ctx, nil)
	if retry || len(jobs) != targets {
		t.Fatalf("initial plan: %d jobs, retry %v", len(jobs), retry)
	}
	for _, job := range jobs {
		runtime.Execute(ctx, job)
	}
	checkCalls := func(phase string, want int) {
		t.Helper()
		t.Logf("%s: state reads=%d, resolver calls=%d, plan writes=%d", phase, store.stateReads, resolver.targetReads, store.reservations)
		if store.stateReads != want || resolver.targetReads != want || store.reservations != want {
			t.Fatalf("%s: expected %d of each call", phase, want)
		}
		store.stateReads, resolver.targetReads, store.reservations = 0, 0, 0
	}
	checkCalls("initial plan", targets)
	jobs, retry = runtime.Pending(ctx, nil)
	if retry || len(jobs) != 0 {
		t.Fatalf("full settled scan: %d jobs, retry %v", len(jobs), retry)
	}
	checkCalls("full scan of settled targets", targets)
	jobs, retry = runtime.pending(ctx, nil, true)
	if retry || len(jobs) != 0 {
		t.Fatalf("optimized settled scan: %d jobs, retry %v", len(jobs), retry)
	}
	checkCalls("optimized scan of settled targets", 0)
	store.write()
	jobs, retry = runtime.pending(ctx, nil, true)
	if retry || len(jobs) != 0 {
		t.Fatalf("unchanged dependency on a new revision: %d jobs, retry %v", len(jobs), retry)
	}
	checkCalls("new revision", targets)
	store.addTarget("new", "New")
	for _, phase := range []string{"missing plan", "unapplied plan"} {
		jobs, retry = runtime.pending(ctx, nil, true)
		if retry || len(jobs) != 1 || jobs[0].Target.ID != "target-new" {
			t.Fatalf("%s: %v, retry %v", phase, jobs, retry)
		}
		checkCalls(phase, 1)
	}
}

func TestRunChecksCompilerAfterRestartWithoutAWorkspaceWrite(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store := newFakeStore()
	id := store.addTarget("config-1", "Config One")
	before := New(store, &fakeResolver{version: "old"}, Options{})
	jobs, retry := before.Pending(ctx, nil)
	if retry || len(jobs) != 1 {
		t.Fatalf("initial plan: %d jobs, retry %v", len(jobs), retry)
	}
	before.Execute(ctx, jobs[0])

	after := New(store, &fakeResolver{version: "new"}, Options{})
	var running sync.WaitGroup
	running.Go(func() { after.Run(ctx) })
	defer func() {
		cancel()
		running.Wait()
	}()
	waitFor(t, "publication with the new compiler", func() bool {
		return string(stateOf(store, id).Artifact) == "artifact:new"
	})
}

func TestRunWaitsForTheInFlightExecutionBeforeReturning(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	store := newFakeStore()
	store.addTarget("config-1", "Config One")
	resolver := &fakeResolver{version: "v1"}
	started, release := make(chan struct{}, 1), make(chan struct{})
	resolver.setRenderHook(func() {
		started <- struct{}{}
		<-release
	})
	runtime := New(store, resolver, Options{})
	done := make(chan struct{})
	go func() {
		runtime.Run(ctx)
		close(done)
	}()
	<-started
	cancel()
	select {
	case <-done:
		t.Fatal("Run returned while an execution was still rendering")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after the in-flight execution finished")
	}
	// The result was rendered into a cancelled run, so it must not be published:
	// the caller may already be closing the workspace.
	if store.commitCount() != 0 {
		t.Fatal("a cancelled run published its result")
	}
}

func TestExecuteDropsAResultPlannedInAnEarlierGeneration(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	targetID := store.addTarget("config-1", "Config One")
	resolver := &fakeResolver{version: "v1"}
	runtime := New(store, resolver, Options{})
	jobs, retry := runtime.Pending(ctx, nil)
	if retry || len(jobs) != 1 {
		t.Fatalf("expected one planned job, got %d (retry %v)", len(jobs), retry)
	}
	// A restore lands between planning and publication: the workspace generation
	// advances, so the resolved snapshot describes a workspace that is gone.
	store.advanceGeneration()
	runtime.Execute(ctx, jobs[0])
	if store.commitCount() != 0 {
		t.Fatal("published a snapshot from a superseded workspace generation")
	}
	if state := stateOf(store, targetID); len(state.Artifact) != 0 {
		t.Fatal("superseded snapshot produced a published artifact")
	}
}

func TestExecuteDropsAResultWhosePlanMovedOn(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	targetID := store.addTarget("config-1", "Config One")
	resolver := &fakeResolver{version: "v1"}
	runtime := New(store, resolver, Options{})
	jobs, _ := runtime.Pending(ctx, nil)
	if len(jobs) != 1 {
		t.Fatalf("expected one planned job, got %d", len(jobs))
	}
	// Another write reserves the target again after this job was planned.
	resolver.setVersion("v2")
	store.write()
	runtime.Execute(ctx, jobs[0])
	if store.commitCount() != 0 {
		t.Fatal("published a result the plan no longer described")
	}
	if state := stateOf(store, targetID); len(state.Artifact) != 0 {
		t.Fatal("stale plan produced a published artifact")
	}
}

func TestExecuteKeepsTheLastValidArtifactWhenRenderingFails(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	targetID := store.addTarget("config-1", "Config One")
	resolver := &fakeResolver{version: "v1"}
	observer := &recorder{}
	runtime := New(store, resolver, Options{Observer: observer})

	jobs, _ := runtime.Pending(ctx, nil)
	runtime.Execute(ctx, jobs[0])
	first := stateOf(store, targetID)
	if string(first.Artifact) != "artifact:v1" || first.Digest != digestOf([]byte("artifact:v1")) {
		t.Fatal("initial artifact was not published")
	}

	resolver.setVersion("v2")
	resolver.setFailure(errors.New("synthetic render failure"))
	store.write()
	jobs, _ = runtime.Pending(ctx, nil)
	if len(jobs) != 1 {
		t.Fatalf("expected the failed target to be planned again, got %d", len(jobs))
	}
	runtime.Execute(ctx, jobs[0])

	failed := stateOf(store, targetID)
	if string(failed.Artifact) != "artifact:v1" || failed.Digest != first.Digest || failed.LastSuccess != first.LastSuccess {
		t.Fatal("a failed attempt replaced the last valid artifact")
	}
	if len(failed.Diagnostics) != 1 || failed.Diagnostics[0].Code != CodeGenerationFailed {
		t.Fatalf("failed attempt did not record its diagnostic: %+v", failed.Diagnostics)
	}
	// The attempt is applied: the plan is no longer pending, otherwise the loop
	// would retry the same failing render forever without a new edit.
	if plan := store.planOf(targetID); plan.AppliedEpoch != plan.DesiredEpoch {
		t.Fatalf("failed attempt stayed pending: %+v", plan)
	}
	publication, ok := observer.latest()
	if !ok || publication.Produced || publication.Digest != first.Digest {
		t.Fatalf("observer did not report the kept artifact: %+v", publication)
	}
}

func TestPendingReportsRetryWhenTheSequenceMoved(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	store.addTarget("config-1", "Config One")
	// The scan reports an older sequence than the store now holds, which is what
	// a write landing mid-pass looks like to the runtime.
	store.mu.Lock()
	store.scanSeq = store.seq - 1
	store.mu.Unlock()
	runtime := New(store, &fakeResolver{version: "v1"}, Options{})
	jobs, retry := runtime.Pending(ctx, nil)
	if !retry {
		t.Fatal("a conflicted reservation was not reported for retry")
	}
	if len(jobs) != 0 {
		t.Fatalf("a conflicted reservation produced %d jobs", len(jobs))
	}
}

func TestRunRendersAtMostTheConcurrencyLimit(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	store := newFakeStore()
	for i := range maxConcurrent + 1 {
		store.addTarget(fmt.Sprintf("config-%d", i), fmt.Sprintf("Config %d", i))
	}
	release := make(chan struct{})
	resolver := &fakeResolver{version: "v1"}
	resolver.setRenderHook(func() {
		<-release
		// Wait until the peak has settled so the third target cannot start in the
		// window between the first two finishing.
		time.Sleep(20 * time.Millisecond)
	})
	runtime := New(store, resolver, Options{})
	var running sync.WaitGroup
	running.Go(func() { runtime.Run(ctx) })
	defer func() {
		cancel()
		running.Wait()
	}()

	waitFor(t, "the concurrency limit to be reached", func() bool { return resolver.peak.Load() >= int64(maxConcurrent) })
	close(release)
	waitFor(t, "every target to be published", func() bool { return store.commitCount() == maxConcurrent+1 })
	if peak := resolver.peak.Load(); peak > int64(maxConcurrent) {
		t.Fatalf("%d targets rendered at once, limit is %d", peak, maxConcurrent)
	}
}

func TestStatusClassifiesMissingCurrentAndStale(t *testing.T) {
	ctx := t.Context()
	store := newFakeStore()
	missing := store.addTarget("config-missing", "Missing")
	current := store.addTarget("config-current", "Current")
	stale := store.addTarget("config-stale", "Stale")
	pending := store.addTarget("config-pending", "Pending")
	runtime := New(store, &fakeResolver{version: "v1"}, Options{})

	store.mu.Lock()
	store.states[current] = generation.State{Digest: "digest-current", LastSuccess: "2026-01-01T00:00:00Z"}
	store.plans[current] = generation.Plan{DesiredEpoch: 1, AppliedEpoch: 1}
	store.states[stale] = generation.State{
		Digest: "digest-stale", LastSuccess: "2026-01-02T00:00:00Z",
		Diagnostics: []generation.Diagnostic{{Code: CodeGenerationFailed, TargetID: stale}},
	}
	store.plans[stale] = generation.Plan{DesiredEpoch: 2, AppliedEpoch: 2}
	store.states[pending] = generation.State{Digest: "digest-pending", LastSuccess: "2026-01-03T00:00:00Z"}
	store.plans[pending] = generation.Plan{DesiredEpoch: 2, AppliedEpoch: 1}
	store.mu.Unlock()

	for _, test := range []struct {
		target  string
		state   string
		digest  string
		desired int64
		applied int64
	}{
		{missing, StateMissing, "", 0, 0},
		{current, StateCurrent, "digest-current", 1, 1},
		// Diagnostics keep the previous artifact published, so it is stale and
		// the reader has to say so.
		{stale, StateStale, "digest-stale", 2, 2},
		// An unapplied plan is the same situation without diagnostics yet.
		{pending, StateStale, "digest-pending", 2, 1},
	} {
		status, err := runtime.Status(ctx, test.target)
		if err != nil {
			t.Fatalf("%s: %v", test.target, err)
		}
		if status.State != test.state || status.Digest != test.digest || status.DesiredEpoch != test.desired || status.AppliedEpoch != test.applied {
			t.Fatalf("%s: unexpected status %+v", test.target, status)
		}
	}
}

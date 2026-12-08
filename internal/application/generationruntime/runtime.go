// Package generationruntime owns the generation runtime the desktop transport
// used to embed: which targets need a new artifact, the debounced wake loop that
// executes them, the commit that publishes the result and the status the UI
// reads back.
//
// It is transport free on purpose. Scheduling, execution and publication are
// exported so another host — a Linux command, a terminal UI, a future mobile
// bridge — can assemble the same runtime with its own storage, clock and
// observer. The runtime reads and writes only through the narrow ports below;
// it never opens a database, a socket, a window or a file.
//
// The persisted change sequence and the per-target plan stay the source of
// truth; the change notification only wakes the loop. A planning pass may
// therefore interleave with a write: the write moves the sequence, the
// reservation of the affected target then fails its compare-and-set and the
// pass is retried. Nothing is published from a snapshot that has already been
// replaced.
package generationruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
)

const (
	// publishDebounce lets a burst of edits settle before the first attempt.
	publishDebounce = 300 * time.Millisecond
	// publishSettle bounds how long a continuous stream of edits may postpone
	// the first attempt, so a busy workspace still publishes.
	publishSettle = 2 * time.Second
	// retryDelay spaces the passes that follow an unreadable workspace.
	retryDelay = 300 * time.Millisecond
	// maxConcurrent is the number of targets rendered at once. It keeps the
	// two-slot admission the desktop has always used: one slow target cannot
	// serialize every other publication, and the work stays bounded without a
	// pool the host would have to size.
	maxConcurrent = 2
)

// Diagnostic codes the runtime itself reports. They are stable identifiers: the
// transport renders them through the shared diagnostic dictionary and tests
// assert on them.
const (
	// CodeGenerationFailed reports that rendering the resolved target failed.
	CodeGenerationFailed = "GENERATION_FAILED"
	// CodeArtifactLimit reports a rendered artifact above MaxArtifactBytes. The
	// previous artifact stays published.
	CodeArtifactLimit = "ARTIFACT_LIMIT"
)

// Publication states reported by Status.
const (
	StateMissing = "missing"
	StateCurrent = "current"
	StateStale   = "stale"
)

var (
	// ErrSuperseded reports that the workspace generation advanced before a
	// commit could land: the workspace was restored or rebound, so the result
	// describes a state that no longer exists and has to be dropped.
	ErrSuperseded = errors.New("generation runtime: workspace generation advanced")
	// ErrConflict reports that the persisted plan moved away from the plan the
	// result was rendered for, so the commit would publish a stale snapshot.
	ErrConflict = errors.New("generation runtime: plan conflict")
	// ErrStateRead reports that the published state of a target could not be
	// read. It lets a transport keep its "artifact read failed" message distinct
	// from the schedule failure below.
	ErrStateRead = errors.New("generation runtime: state read failed")
	// ErrPlanRead reports that the plan of a target could not be read.
	ErrPlanRead = errors.New("generation runtime: plan read failed")
)

// Scan is one consistent read of the persisted facts a planning pass starts
// from: the change sequence every reservation is checked against, the workspace
// generation the pass belongs to, and the configurations whose targets may need
// publication.
type Scan struct {
	ChangeSeq      int64
	Epoch          uint64
	Configurations []resources.Configuration
}

// Job is one planned publication. It carries the resolved snapshot so Execute
// never re-reads the workspace and a change arriving mid-flight cannot alter
// what this job publishes.
type Job struct {
	ConfigID   string
	ConfigName string
	Target     resources.Target
	Input      generation.FullSnapshot
	Issues     []generation.Diagnostic
	Plan       generation.Plan
	// Epoch is the workspace generation the job was planned under. A commit
	// under an older generation is refused.
	Epoch uint64
	// Previous is the published state the job started from. Its artifact is the
	// last valid output and is kept when this attempt fails.
	Previous generation.State
}

// Publication is one artifact state that reached the durable record. It is the
// post-commit observation: what an activity log, event bus or metrics sink
// needs, without the artifact bytes.
type Publication struct {
	ConfigID   string
	ConfigName string
	Target     resources.Target
	Plan       generation.Plan
	// Produced reports that this attempt rendered new artifact bytes. When it is
	// false the previous artifact, if any, remains published and Digest is that
	// artifact's digest.
	Produced    bool
	Digest      string
	Diagnostics []generation.Diagnostic
}

// Status is the classified publication state of one target.
type Status struct {
	State        string
	Digest       string
	LastSuccess  string
	Diagnostics  []generation.Diagnostic
	DesiredEpoch int64
	AppliedEpoch int64
}

// Record is one target's published state together with the plan it was
// published under.
type Record struct {
	State generation.State
	Plan  generation.Plan
}

// Ports is the persistence and notification side of the runtime, defined by
// what the runtime consumes.
//
// Every method is safe to call from the wake loop while a transport serves
// requests: the implementation owns whatever locking its storage needs and must
// not hold that lock across Execute.
type Ports interface {
	// Scan returns the planning inputs above. A change that lands after the scan
	// makes the reservations of the affected targets fail.
	Scan(ctx context.Context) (Scan, error)
	// Changes reports that a committed write may have invalidated a plan. It only
	// wakes the loop: the durable sequence decides what is still pending, so a
	// dropped notification costs latency, never a missed publication. A host
	// without notifications has to deliver something else on this channel — a
	// poll tick, for example — because the loop otherwise waits for its own
	// debounce timers only.
	Changes() <-chan struct{}
	// ReadPlan reads the schedule without loading published artifact bytes. It
	// returns the zero plan when the target has not been planned yet.
	ReadPlan(ctx context.Context, targetID string) (generation.Plan, error)
	// ReadState returns the published state of one target.
	ReadState(ctx context.Context, targetID string) (generation.State, error)
	// ReservePlan records the resolved dependency hash of one target against the
	// change sequence the pass scanned, and returns the plan that results. It
	// fails with ErrConflict when the sequence or the target moved.
	ReservePlan(ctx context.Context, targetID string, sequence int64, hash string, now int64) (generation.Plan, error)
	// Commit publishes one state under the epoch the job was planned in, but only
	// while the plan still matches: the persisted sequence must be unchanged and
	// the desired epoch must still be the unapplied one. It fails with
	// ErrSuperseded or ErrConflict when the result must be dropped; any error
	// means the record was left untouched, so the caller discards the result.
	Commit(ctx context.Context, epoch uint64, targetID string, plan generation.Plan, state generation.State) error
	// ReadRecord returns the published state and plan of one target as a
	// consistent pair, so a status read never sees half of a publication. It
	// wraps a failed state read with ErrStateRead and a failed plan read with
	// ErrPlanRead.
	ReadRecord(ctx context.Context, targetID string) (Record, error)
}

// Resolver is the generation use case as the runtime consumes it. The desktop
// passes *generation.Service; a test passes a stub.
type Resolver interface {
	Target(ctx context.Context, config resources.Configuration, target resources.Target, previous map[string]string) (generation.FullSnapshot, []generation.Diagnostic, error)
	DependencyHash(full generation.FullSnapshot, config resources.Configuration, issues []generation.Diagnostic) (string, error)
	Render(full generation.FullSnapshot) ([]byte, []generation.Diagnostic, error)
}

// Clock is the runtime's only time source. Readiness, retry delays and the
// timestamps published with a state all read it, so a test substitutes one to
// decide deterministically when planned work becomes ready.
type Clock interface{ Now() time.Time }

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

// Observer receives every committed publication. It runs on the publishing
// goroutine after the commit, so an implementation is limited to in-memory
// bookkeeping and transport notifications. A nil observer disables observation.
type Observer interface {
	Published(publication Publication)
}

// Options are the runtime's interchangeable collaborators.
type Options struct {
	Clock    Clock
	Observer Observer
}

// Runtime plans, executes and publishes generation work for one workspace.
type Runtime struct {
	ports    Ports
	resolver Resolver
	clock    Clock
	observer Observer
}

// New assembles a runtime over the given ports and resolver.
func New(ports Ports, resolver Resolver, options Options) *Runtime {
	clock := options.Clock
	if clock == nil {
		clock = systemClock{}
	}
	return &Runtime{ports: ports, resolver: resolver, clock: clock, observer: options.Observer}
}

func (r *Runtime) now() time.Time { return r.clock.Now() }

func (r *Runtime) stamp() string { return r.clock.Now().UTC().Format(time.RFC3339Nano) }

// digestOf returns the artifact digest published in the state.
func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

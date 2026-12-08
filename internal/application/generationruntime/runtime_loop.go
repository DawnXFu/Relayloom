package generationruntime

import (
	"context"
	"sync"
	"time"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
)

// Run publishes pending targets until ctx is cancelled, then waits for every
// in-flight execution before returning. Waiting is part of the contract: the
// caller closes the workspace right after Run returns, and a commit that raced
// that close would either fail against a closed handle or, worse, land in a
// database the host is already replacing.
func (r *Runtime) Run(ctx context.Context) {
	// completed is buffered for every slot, so a finishing execution never
	// blocks on a loop that has already left.
	completed := make(chan string, maxConcurrent)
	active := make(map[string]bool)
	var running sync.WaitGroup
	defer running.Wait()
	// The first complete pass checks the dependency hash against this binary's
	// compiler versions, even if no workspace write happened since the last run.
	checkedCompiler := false
	for ctx.Err() == nil {
		jobs, retry := r.pending(ctx, active, checkedCompiler)
		checkedCompiler = checkedCompiler || !retry
		var next time.Time
		if retry {
			next = r.now().Add(retryDelay)
		}
		now := r.now()
		for _, job := range jobs {
			id := job.Target.ID
			readyAt := job.readyAt()
			if len(active) < maxConcurrent && !readyAt.After(now) {
				active[id] = true
				running.Go(func() {
					r.Execute(ctx, job)
					completed <- id
				})
				continue
			}
			// A job that stays queued keeps its previous artifact bytes alive for
			// as long as it waits; drop them and re-read them when it executes.
			clear(job.Previous.Artifact)
			if len(active) < maxConcurrent {
				next = earliest(next, readyAt)
			}
		}
		var timer *time.Timer
		var wake <-chan time.Time
		if !next.IsZero() {
			timer = time.NewTimer(max(next.Sub(r.now()), 0))
			wake = timer.C
		}
		select {
		case <-ctx.Done():
		case <-r.ports.Changes():
		case id := <-completed:
			delete(active, id)
		case <-wake:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

// Pending plans every target whose desired publication epoch is ahead of the
// applied one and returns the jobs that are not already active. The bool
// reports that at least one target could not be planned, so the caller should
// come back after a short delay rather than wait for the next notification.
func (r *Runtime) Pending(ctx context.Context, active map[string]bool) ([]Job, bool) {
	return r.pending(ctx, active, false)
}

func (r *Runtime) pending(ctx context.Context, active map[string]bool, skipSettled bool) ([]Job, bool) {
	scan, err := r.ports.Scan(ctx)
	if err != nil {
		return nil, true
	}
	var jobs []Job
	retry := false
	for _, config := range scan.Configurations {
		for _, target := range config.Targets {
			if skipSettled {
				plan, err := r.ports.ReadPlan(ctx, target.ID)
				if err == nil && plan.DesiredEpoch > 0 && plan.DesiredEpoch == plan.AppliedEpoch && plan.ObservedSeq == scan.ChangeSeq {
					continue
				}
			}
			job, err := r.planTarget(ctx, scan, config, target)
			if err != nil {
				retry = true
				continue
			}
			if job.Plan.DesiredEpoch != job.Plan.AppliedEpoch && !active[target.ID] {
				jobs = append(jobs, job)
				continue
			}
			clear(job.Previous.Artifact)
		}
	}
	return jobs, retry
}

// planTarget resolves one target and reserves its plan. The reservation is the
// only write of a planning pass: it fails when the workspace sequence moved
// past the scan, which is what keeps a resolved-but-stale snapshot out of the
// schedule.
func (r *Runtime) planTarget(ctx context.Context, scan Scan, config resources.Configuration, target resources.Target) (Job, error) {
	job := Job{ConfigID: config.ID, ConfigName: config.Name, Target: target, Epoch: scan.Epoch}
	previous, err := r.ports.ReadState(ctx, target.ID)
	if err != nil {
		return job, err
	}
	input, issues, err := r.resolver.Target(ctx, config, target, previous.Selected)
	if err != nil {
		clear(previous.Artifact)
		return job, err
	}
	hash, err := r.resolver.DependencyHash(input, config, issues)
	if err != nil {
		clear(previous.Artifact)
		return job, err
	}
	job.Plan, err = r.ports.ReservePlan(ctx, target.ID, scan.ChangeSeq, hash, r.now().UnixMilli())
	job.Input, job.Issues, job.Previous = input, issues, previous
	if err != nil {
		clear(previous.Artifact)
	}
	return job, err
}

// readyAt is the first moment this job may render. A burst of edits settles one
// debounce interval after the last one, and a stream that never pauses is cut
// off one settle window after the edit that first made the target dirty.
func (j Job) readyAt() time.Time {
	return earliest(
		time.UnixMilli(j.Plan.LastDirtyAt).Add(publishDebounce),
		time.UnixMilli(j.Plan.FirstDirtyAt).Add(publishSettle),
	)
}

// earliest picks the earlier of two instants. A zero time means "no bound yet",
// so it yields the other one; the loop uses that to accumulate the next wake
// across every job of a pass.
func earliest(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}

// Execute renders one planned job and publishes the result. A rendering failure
// publishes diagnostics while keeping the previously published artifact, which
// is why the state is carried whole instead of byte by byte over the ports.
func (r *Runtime) Execute(ctx context.Context, job Job) {
	state := job.Previous
	defer clear(state.Artifact)
	var data []byte
	issues := job.Issues
	var err error
	if len(issues) == 0 {
		data, issues, err = r.resolver.Render(job.Input)
	}
	// The defer is registered after rendering: a defer registered earlier would
	// capture the empty slice and leave the rendered bytes in memory.
	defer clear(data)
	report := func(code string) {
		issues = append(issues, generation.Diagnostic{Code: code, SubjectID: job.ConfigID, TargetID: job.Target.ID, Field: "targets"})
	}
	if err != nil {
		report(CodeGenerationFailed)
	}
	if len(data) > generation.MaxArtifactBytes {
		report(CodeArtifactLimit)
	}
	state.Diagnostics = issues
	state.LastAttempt = r.stamp()
	produced := len(issues) == 0 && len(data) > 0
	if produced {
		state.LastSuccess = r.stamp()
		state.Digest = digestOf(data)
		state.Artifact = data
		state.Selected = make(map[string]string, len(job.Input.Nodes))
		for _, item := range job.Input.Nodes {
			state.Selected[item.NodeID] = item.Definition.ID
		}
	}
	// A cancelled run publishes nothing: the workspace may already be closing.
	if ctx.Err() != nil {
		return
	}
	// A refused commit is expected, not exceptional: the workspace moved on.
	if err := r.ports.Commit(ctx, job.Epoch, job.Target.ID, job.Plan, state); err != nil {
		return
	}
	if r.observer == nil {
		return
	}
	r.observer.Published(Publication{
		ConfigID: job.ConfigID, ConfigName: job.ConfigName, Target: job.Target, Plan: job.Plan,
		Produced: produced, Digest: state.Digest, Diagnostics: state.Diagnostics,
	})
}

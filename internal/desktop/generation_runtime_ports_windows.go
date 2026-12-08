package desktop

import (
	"context"
	"errors"
	"fmt"

	"relayloom/internal/application/generationruntime"
	"relayloom/internal/domain/generation"
	"relayloom/internal/infrastructure/sqlite"
)

// generationRuntimePorts adapts the workspace to the generation runtime's
// ports.
//
// Every method takes the workspace mutex itself. The runtime calls these from
// its own goroutine, so holding the lock here keeps the transport's discipline
// out of the application layer: the runtime never learns that the desktop
// serializes workspace access through one mutex, and another host is free to
// implement the same ports with a single writer or a wider transaction.
type generationRuntimePorts struct{ host *WorkspaceService }

// Scan reads the settings revision, the configurations and the workspace
// generation under one lock, so a pass never plans against a workspace that
// changed halfway through the read.
func (p generationRuntimePorts) Scan(ctx context.Context) (generationruntime.Scan, error) {
	p.host.mu.Lock()
	defer p.host.mu.Unlock()
	settings, err := p.host.workspace.Settings(ctx)
	if err != nil {
		return generationruntime.Scan{}, err
	}
	configs, err := p.host.workspace.Configurations(ctx)
	if err != nil {
		return generationruntime.Scan{}, err
	}
	return generationruntime.Scan{ChangeSeq: settings.Revision, Epoch: p.host.generation, Configurations: configs}, nil
}

func (p generationRuntimePorts) Changes() <-chan struct{} { return p.host.workspace.Changes() }

func (p generationRuntimePorts) ReadPlan(ctx context.Context, targetID string) (generation.Plan, error) {
	p.host.mu.Lock()
	defer p.host.mu.Unlock()
	return p.host.workspace.ReadGenerationPlan(ctx, targetID)
}

func (p generationRuntimePorts) ReadState(ctx context.Context, targetID string) (generation.State, error) {
	p.host.mu.Lock()
	defer p.host.mu.Unlock()
	return p.host.workspace.GenerationState(ctx, targetID)
}

func (p generationRuntimePorts) ReservePlan(ctx context.Context, targetID string, sequence int64, hash string, now int64) (generation.Plan, error) {
	p.host.mu.Lock()
	defer p.host.mu.Unlock()
	plan, err := p.host.workspace.PlanGeneration(ctx, targetID, sequence, hash, now)
	if errors.Is(err, sqlite.ErrRevisionConflict) {
		return generation.Plan{}, generationruntime.ErrConflict
	}
	return plan, err
}

// ReadRecord keeps the state and the plan in one critical section for the same
// reason Scan does: a status classified from two separate reads can report a
// publication as stale after it already landed.
func (p generationRuntimePorts) ReadRecord(ctx context.Context, targetID string) (generationruntime.Record, error) {
	p.host.mu.Lock()
	defer p.host.mu.Unlock()
	state, err := p.host.workspace.GenerationState(ctx, targetID)
	if err != nil {
		return generationruntime.Record{}, fmt.Errorf("%w: %w", generationruntime.ErrStateRead, err)
	}
	plan, err := p.host.workspace.ReadGenerationPlan(ctx, targetID)
	if err != nil {
		clear(state.Artifact)
		return generationruntime.Record{}, fmt.Errorf("%w: %w", generationruntime.ErrPlanRead, err)
	}
	return generationruntime.Record{State: state, Plan: plan}, nil
}

// Commit refuses a result planned in an earlier workspace generation and then
// publishes through the repository's own compare-and-set. The generation check
// covers a restored workspace, where the sequence alone could coincidentally
// match; the compare-and-set covers every ordinary write that landed since the
// plan was reserved.
func (p generationRuntimePorts) Commit(ctx context.Context, epoch uint64, targetID string, plan generation.Plan, state generation.State) error {
	p.host.mu.Lock()
	defer p.host.mu.Unlock()
	if p.host.generation != epoch {
		return generationruntime.ErrSuperseded
	}
	err := p.host.workspace.SaveGeneration(ctx, targetID, plan, state)
	if errors.Is(err, sqlite.ErrRevisionConflict) {
		return generationruntime.ErrConflict
	}
	return err
}

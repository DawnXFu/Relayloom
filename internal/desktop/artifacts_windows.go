package desktop

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/application/generation"
	"relayloom/internal/application/generationruntime"
)

type ArtifactStatus struct {
	State        string                  `json:"state"`
	Digest       string                  `json:"digest,omitempty"`
	LastSuccess  string                  `json:"lastSuccess,omitempty"`
	Diagnostics  []generation.Diagnostic `json:"diagnostics"`
	DesiredEpoch string                  `json:"desiredEpoch"`
	AppliedEpoch string                  `json:"appliedEpoch"`
}

func (s *ConfigService) GetArtifactStatus(ctx context.Context, request GroupRequest) Result[ArtifactStatus] {
	status, err := s.generationRuntime.Status(ctx, request.ID)
	switch {
	// The schedule read is reported separately: its message points the user at
	// the target plan, while a failed state read points at the artifact record.
	case errors.Is(err, generationruntime.ErrPlanRead):
		return problemKey[ArtifactStatus]("ARTIFACT_READ_FAILED", "err.artifacts.targetScheduleReadFailed", nil)
	case err != nil:
		return problemKey[ArtifactStatus]("ARTIFACT_READ_FAILED", "err.artifacts.artifactReadFailed", nil)
	}
	return success(ArtifactStatus{
		State:        status.State,
		Digest:       status.Digest,
		LastSuccess:  status.LastSuccess,
		Diagnostics:  status.Diagnostics,
		DesiredEpoch: strconv.FormatInt(status.DesiredEpoch, 10),
		AppliedEpoch: strconv.FormatInt(status.AppliedEpoch, 10),
	})
}

// ServiceStartup rebinds the subscription endpoint first and then runs the
// generation runtime, so an artifact published during startup is servable
// immediately instead of waiting for the next delivery rebind.
func (s *ConfigService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.RebindSubscriptionServer(ctx)
	ctx, s.stopGeneration = context.WithCancel(ctx)
	s.generationStopped = make(chan struct{})
	go func() {
		defer close(s.generationStopped)
		s.generationRuntime.Run(ctx)
	}()
	return nil
}

func (s *ConfigService) ServiceShutdown() error {
	s.prepareShutdown()
	waitShutdown(s.generationStopped, 2*time.Second)
	return nil
}

// prepareShutdown releases the subscription endpoint and stops the generation
// loop without waiting for it. Quitting runs it before Wails drains its services
// so the subscription port is free immediately: the old order closed the
// listener only after the two second shutdown wait, which made an immediate
// relaunch lose the port race against its own previous process.
//
// The gateway shutdown is the whole guarantee. It latches itself closed before
// it closes the socket and does not take the workspace mutex or wait for a bind
// retry, so every later start, rebind, toggle or resume is refused without
// needing a second flag here.
func (s *ConfigService) prepareShutdown() {
	s.shuttingDown.Store(true)
	s.gateway.Shutdown()
	if s.stopGeneration != nil {
		s.stopGeneration()
	}
}

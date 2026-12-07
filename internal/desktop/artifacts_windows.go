package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
	"relayloom/locales"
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
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	state, err := s.workspace.workspace.GenerationState(ctx, request.ID)
	if err != nil {
		return problemKey[ArtifactStatus]("ARTIFACT_READ_FAILED", "err.artifacts.artifactReadFailed", nil)
	}
	defer clear(state.Artifact)
	plan, err := s.workspace.workspace.ReadGenerationPlan(ctx, request.ID)
	if err != nil {
		return problemKey[ArtifactStatus]("ARTIFACT_READ_FAILED", "err.artifacts.targetScheduleReadFailed", nil)
	}
	status := ArtifactStatus{State: "missing", Digest: state.Digest, LastSuccess: state.LastSuccess, Diagnostics: state.Diagnostics}
	status.DesiredEpoch, status.AppliedEpoch = strconv.FormatInt(plan.DesiredEpoch, 10), strconv.FormatInt(plan.AppliedEpoch, 10)
	if state.Digest != "" {
		status.State = "current"
		if len(state.Diagnostics) > 0 || plan.DesiredEpoch != plan.AppliedEpoch {
			status.State = "stale"
		}
	}
	return success(status)
}

func (s *ConfigService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.RebindSubscriptionServer(ctx)
	ctx, s.stopGeneration = context.WithCancel(ctx)
	s.generationStopped = make(chan struct{})
	go func() {
		defer close(s.generationStopped)
		s.generationLoop(ctx)
	}()
	return nil
}

func (s *ConfigService) ServiceShutdown() error {
	s.prepareShutdown()
	waitShutdown(s.generationStopped, 2*time.Second)
	return nil
}

// prepareShutdown releases the loopback listener and stops the generation loop
// without waiting for it. Quitting runs it before Wails drains its services so
// the subscription port is free immediately: the old order closed the listener
// only after the two second shutdown wait, which made an immediate relaunch
// lose the port race against its own previous process.
//
// The latch is set before the listener closes and does not wait for
// workspace.mu. Shutdown can run while a settings change holds that lock, and
// binding the port again after Close would hand a relaunch a listener it does
// not own; every bind path checks shuttingDown first, so the latch is the real
// guarantee and clearing subscriptionActive below is only best effort for the
// diagnostic reader.
func (s *ConfigService) prepareShutdown() {
	s.shuttingDown.Store(true)
	if s.workspace.mu.TryLock() {
		s.subscriptionActive = false
		s.workspace.mu.Unlock()
	}
	s.subscriptions.Shutdown()
	if s.stopGeneration != nil {
		s.stopGeneration()
	}
}

type generationJob struct {
	configID       string
	configName     string
	input          generation.FullSnapshot
	issues         []generation.Diagnostic
	plan           sqlite.GenerationPlan
	workspaceEpoch uint64
	previous       generation.State
}

func (j generationJob) readyAt() time.Time {
	return minTime(time.UnixMilli(j.plan.LastDirtyAt).Add(300*time.Millisecond), time.UnixMilli(j.plan.FirstDirtyAt).Add(2*time.Second))
}

func minTime(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}

func (s *ConfigService) generationLoop(ctx context.Context) {
	completed := make(chan string, 2)
	active := make(map[string]bool)
	var running sync.WaitGroup
	defer running.Wait()
	for ctx.Err() == nil {
		jobs, retry := s.generationJobs(ctx, active)
		var next time.Time
		if retry {
			next = time.Now().Add(300 * time.Millisecond)
		}
		for _, job := range jobs {
			id := job.input.Target.ID
			if len(active) < cap(completed) && !job.readyAt().After(time.Now()) {
				active[id] = true
				running.Go(func() {
					s.generate(ctx, job)
					completed <- id
				})
				continue
			}
			clear(job.previous.Artifact)
			if len(active) < cap(completed) {
				next = minTime(next, job.readyAt())
			}
		}
		var timer *time.Timer
		var ready <-chan time.Time
		if !next.IsZero() {
			timer = time.NewTimer(time.Until(next))
			ready = timer.C
		}
		select {
		case <-ctx.Done():
		case <-s.workspace.workspace.Changes():
		case id := <-completed:
			delete(active, id)
		case <-ready:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

func (s *ConfigService) generatePending(ctx context.Context) {
	jobs, _ := s.generationJobs(ctx, nil)
	for _, job := range jobs {
		s.generate(ctx, job)
	}
}

func (s *ConfigService) generationJobs(ctx context.Context, active map[string]bool) ([]generationJob, bool) {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	workspace := s.workspace.workspace
	settings, err := workspace.Settings(ctx)
	if err != nil {
		return nil, true
	}
	configs, err := workspace.Configurations(ctx)
	if err != nil {
		return nil, true
	}
	var jobs []generationJob
	retry := false
	for _, config := range configs {
		for _, target := range config.Targets {
			job, err := s.planTarget(ctx, config, target, settings.Revision)
			if err != nil {
				retry = true
				continue
			}
			if job.plan.DesiredEpoch != job.plan.AppliedEpoch && !active[target.ID] {
				jobs = append(jobs, job)
			} else {
				clear(job.previous.Artifact)
			}
		}
	}
	return jobs, retry
}

func (s *ConfigService) planTarget(ctx context.Context, config resources.Configuration, target resources.Target, sequence int64) (generationJob, error) {
	job := generationJob{configID: config.ID, configName: config.Name, workspaceEpoch: s.workspace.generation}
	workspace := s.workspace.workspace
	previous, err := workspace.GenerationState(ctx, target.ID)
	if err != nil {
		return job, err
	}
	input, issues, err := s.resolveTarget(ctx, config, target, previous.Selected)
	if err != nil {
		clear(previous.Artifact)
		return job, err
	}
	hash, err := s.generation().DependencyHash(input, config, issues)
	if err != nil {
		clear(previous.Artifact)
		return job, err
	}
	job.plan, err = workspace.PlanGeneration(ctx, target.ID, sequence, hash, time.Now().UnixMilli())
	job.input, job.issues, job.previous = input, issues, previous
	if err != nil {
		clear(previous.Artifact)
	}
	return job, err
}

func targetFormatLabel(format string) string {
	switch format {
	case "mihomo":
		return "Mihomo YAML"
	case "singbox":
		return "sing-box JSON"
	case "uri_base64":
		return locales.T("delivery.formatNodes", nil)
	}
	return format
}

// targetFormatLabelKey carries the dictionary key for the labels that
// translate; product names such as "Mihomo YAML" stay as they are.
func targetFormatLabelKey(format string) string {
	if format == "uri_base64" {
		return "delivery.formatNodes"
	}
	return ""
}

func (s *ConfigService) generate(ctx context.Context, job generationJob) {
	target := job.input.Target
	state := job.previous
	defer clear(state.Artifact)
	var data []byte
	var err error
	issues := job.issues
	if len(issues) == 0 {
		data, issues, err = renderTarget(job.input)
	}
	defer clear(data)
	report := func(code string) {
		issues = append(issues, generation.Diagnostic{Code: code, SubjectID: job.configID, TargetID: target.ID, Field: "targets"})
	}
	if err != nil {
		report("GENERATION_FAILED")
	}
	if len(data) > generation.MaxArtifactBytes {
		report("ARTIFACT_LIMIT")
	}
	state.Diagnostics = issues
	state.LastAttempt = timestamp()
	if len(issues) == 0 && len(data) > 0 {
		state.LastSuccess = time.Now().UTC().Format(time.RFC3339Nano)
		digest := sha256.Sum256(data)
		state.Digest = hex.EncodeToString(digest[:])
		state.Artifact = data
		state.Selected = make(map[string]string, len(job.input.Nodes))
		for _, item := range job.input.Nodes {
			state.Selected[item.NodeID] = item.Definition.ID
		}
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	if ctx.Err() != nil || job.workspaceEpoch != s.workspace.generation ||
		s.workspace.workspace.SaveGeneration(ctx, target.ID, job.plan, state) != nil {
		return
	}
	code := ""
	item := ActivityLogDetail{Label: targetFormatLabel(target.Format), LabelKey: targetFormatLabelKey(target.Format)}
	valueKey := "activity.generation.updated"
	if len(issues) == 0 && len(data) > 0 {
		item.Status = "ok"
	} else {
		item.Status = "warn"
		if state.Digest != "" {
			valueKey = "activity.generation.kept"
		} else {
			valueKey = "activity.generation.none"
		}
		if len(issues) > 0 {
			code = issues[0].Code
		}
	}
	if code != "" {
		item.ValueKey = "activity.generation.withReason"
		item.Params = map[string]string{"status": locales.T(valueKey, nil), "reason": activityDetail(code)}
		item.Value = locales.T(item.ValueKey, item.Params)
	} else {
		item.ValueKey, item.Value = valueKey, locales.T(valueKey, nil)
	}
	s.workspace.upsertActivity(ActivityLogEntry{
		GroupKey:  "generation:" + job.configID + ":" + strconv.FormatInt(job.plan.ObservedSeq, 10),
		Time:      time.Now().UTC().Format(time.RFC3339Nano),
		Category:  "generation",
		Title:     locales.T("activity.generation.title", nil),
		TitleKey:  "activity.generation.title",
		Code:      code,
		SubjectID: job.configID, Subject: job.configName,
		Items: []ActivityLogDetail{item},
	})
	if app := application.Get(); app != nil {
		event := ChangeEvent{Type: "target.generation.changed", Seq: strconv.FormatInt(job.plan.ObservedSeq, 10), SubjectKind: "configuration", SubjectID: job.configID, TargetID: target.ID}
		app.Event.Emit(event.Type, event)
		event.Type = "diagnostics.changed"
		app.Event.Emit(event.Type, event)
	}
}

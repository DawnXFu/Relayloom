package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

type ArtifactStatus struct {
	State       string                  `json:"state"`
	Digest      string                  `json:"digest,omitempty"`
	LastSuccess string                  `json:"lastSuccess,omitempty"`
	Diagnostics []generation.Diagnostic `json:"diagnostics"`
}

func (s *ConfigService) GetArtifactStatus(ctx context.Context, request GroupRequest) Result[ArtifactStatus] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	state, err := s.workspace.workspace.GenerationState(ctx, request.ID)
	if err != nil {
		return problem[ArtifactStatus]("ARTIFACT_READ_FAILED", "无法读取生成状态。")
	}
	defer clear(state.Artifact)
	status := ArtifactStatus{State: "missing", Digest: state.Digest, LastSuccess: state.LastSuccess, Diagnostics: state.Diagnostics}
	if state.Digest != "" {
		status.State = "current"
		if len(state.Diagnostics) > 0 {
			status.State = "stale"
		}
	}
	return success(status)
}

func (s *ConfigService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.startSubscriptions()
	ctx, s.stopGeneration = context.WithCancel(ctx)
	s.generationStopped = make(chan struct{})
	go func() {
		defer close(s.generationStopped)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			s.generatePending(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return nil
}

func (s *ConfigService) ServiceShutdown() error {
	if s.subscriptionServer != nil {
		_ = s.subscriptionServer.Close()
	}
	if s.stopGeneration != nil {
		s.stopGeneration()
		<-s.generationStopped
	}
	return nil
}

func (s *ConfigService) generatePending(ctx context.Context) {
	s.workspace.mu.Lock()
	workspace := s.workspace.workspace
	settings, err := workspace.Settings(ctx)
	if err != nil || s.processedWorkspace == workspace && s.processedSequence == settings.Revision {
		s.workspace.mu.Unlock()
		return
	}
	configs, err := workspace.Configurations(ctx)
	s.workspace.mu.Unlock()
	if err != nil {
		return
	}
	for _, config := range configs {
		for _, target := range config.Targets {
			if ctx.Err() != nil || !s.generateOne(ctx, workspace, config, target, settings.Revision) {
				return
			}
		}
	}
	s.processedWorkspace = workspace
	s.processedSequence = settings.Revision
}

func (s *ConfigService) generateOne(ctx context.Context, workspace *sqlite.Workspace, config resources.Configuration, target resources.Target, sequence int64) bool {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	if workspace != s.workspace.workspace {
		return false
	}
	settings, err := workspace.Settings(ctx)
	if err != nil || settings.Revision != sequence {
		return false
	}
	state, err := workspace.GenerationState(ctx, target.ID)
	if err != nil {
		return false
	}
	defer clear(state.Artifact)
	if state.Sequence == sequence {
		return true
	}
	state.Sequence = sequence
	state.Diagnostics = nil
	if target.Format != "uri_base64" {
		state.Diagnostics = []generation.Diagnostic{{Code: "KERNEL_VALIDATION_PENDING", SubjectID: config.ID, TargetID: target.ID, Field: "targets"}}
		return workspace.SaveGeneration(ctx, target.ID, state) == nil
	}
	snapshot, data, issues, err := s.compileTarget(ctx, config, target, state.Selected)
	defer clear(data)
	if err != nil {
		issues = append(issues, generation.Diagnostic{Code: "GENERATION_FAILED", SubjectID: config.ID, TargetID: target.ID, Field: "targets"})
	}
	state.Diagnostics = issues
	if len(issues) == 0 && len(data) > 0 {
		digest := sha256.Sum256(data)
		encodedDigest := hex.EncodeToString(digest[:])
		if state.Digest != encodedDigest || state.LastSuccess == "" {
			state.LastSuccess = time.Now().UTC().Format(time.RFC3339)
		}
		state.Digest = encodedDigest
		state.Artifact = data
		state.Selected = make(map[string]string, len(snapshot.Nodes))
		for _, item := range snapshot.Nodes {
			state.Selected[item.NodeID] = item.Definition.ID
		}
	}
	return workspace.SaveGeneration(ctx, target.ID, state) == nil
}

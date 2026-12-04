package desktop

import (
	"context"
	"slices"

	"relayloom/internal/adapters/targetmihomo"
	"relayloom/internal/adapters/targetsingbox"
	"relayloom/internal/adapters/targeturi"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

// preflightTarget returns only diagnostic codes and selection identities.
func (s *ConfigService) preflightTarget(ctx context.Context, request GroupRequest) Result[TargetPreflight] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	configs, err := s.workspace.workspace.Configurations(ctx)
	if err != nil {
		return problemKey[TargetPreflight]("CONFIG_READ_FAILED", "err.generation.configReadFailed", nil)
	}
	for _, config := range configs {
		index := slices.IndexFunc(config.Targets, func(target resources.Target) bool { return target.ID == request.ID })
		if index < 0 {
			continue
		}
		target := config.Targets[index]
		snapshot, content, issues, err := s.compileTarget(ctx, config, target, nil)
		clear(content)
		if err != nil {
			return problemKey[TargetPreflight]("SOURCE_READ_FAILED", "err.generation.sourceReadFailed", nil)
		}
		result := TargetPreflight{Diagnostics: issues, Selections: []TargetSelection{}}
		for _, choice := range snapshot.Nodes {
			result.Selections = append(result.Selections, TargetSelection{NodeID: choice.NodeID, DefinitionID: choice.Definition.ID, Reason: choice.Reason})
		}
		return success(result)
	}
	return problemKey[TargetPreflight]("NOT_FOUND", "err.generation.notFound", nil)
}

type TargetPreflight struct {
	Diagnostics []generation.Diagnostic `json:"diagnostics"`
	Selections  []TargetSelection       `json:"selections"`
}

type TargetSelection struct {
	NodeID       string `json:"nodeId"`
	DefinitionID string `json:"definitionId"`
	Reason       string `json:"reason"`
}

func (s *ConfigService) resolveURI(ctx context.Context, config resources.Configuration, target resources.Target, previous map[string]string) (generation.Snapshot, []generation.Diagnostic, error) {
	return s.generation().Nodes(ctx, config, target, previous, s.generation().Compiler(target.Format).Compatible)
}

// generation wires the generation use case to the workspace and the single
// compiler registration point.
func (s *ConfigService) generation() *generation.Service {
	return generation.NewService(generationPort{workspace: s.workspace.workspace}, targetCompilers)
}

func (s *ConfigService) resolveNodes(ctx context.Context, config resources.Configuration, target resources.Target, previous map[string]string, compatible func(source.Connection) bool) (generation.Snapshot, []generation.Diagnostic, error) {
	return s.generation().Nodes(ctx, config, target, previous, compatible)
}

// compileTarget resolves and renders the workspace snapshot. Preflight uses it
// for preflight and tests. The generation worker also applies a size limit before publication.
func (s *ConfigService) compileTarget(ctx context.Context, config resources.Configuration, target resources.Target, previous map[string]string) (generation.Snapshot, []byte, []generation.Diagnostic, error) {
	return s.generation().Compile(ctx, config, target, previous)
}

// targetCompilers is the single registration point for output formats.
var targetCompilers = generation.NewCompilerRegistry(
	targetmihomo.Compiler{},
	targetsingbox.Compiler{},
	targeturi.Compiler{},
)

func renderTarget(full generation.FullSnapshot) ([]byte, []generation.Diagnostic, error) {
	compiler, ok := targetCompilers.For(full.Target.Format)
	if !ok {
		// Unknown formats have always rendered as Mihomo.
		compiler, _ = targetCompilers.For("mihomo")
	}
	return compiler.Compile(full)
}

func (s *ConfigService) resolveTarget(ctx context.Context, config resources.Configuration, target resources.Target, previous map[string]string) (generation.FullSnapshot, []generation.Diagnostic, error) {
	return s.generation().Target(ctx, config, target, previous)
}

func projectConfigurationMembers(config resources.Configuration, target resources.Target) (resources.Configuration, []generation.Diagnostic) {
	return generation.ProjectMembers(config, target)
}

func (s *ConfigService) readTargetNodes(ctx context.Context, sourceID string, ids []string, nodes map[string]generation.Node) (bool, error) {
	return s.generation().SourceNodes(ctx, sourceID, ids, nodes)
}

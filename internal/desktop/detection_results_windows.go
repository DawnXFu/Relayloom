package desktop

import (
	"context"
	"encoding/json"
	"slices"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/source"
)

func validDetectionScope(scope DetectionScope) bool {
	switch scope.Scope {
	case "all":
		return scope.SubjectID == ""
	case "definition", "node", "source":
		return validUUID(scope.SubjectID)
	}
	return false
}

func readDetectionDefinitions(ctx context.Context, host *WorkspaceService, scope DetectionScope, connections bool) ([]detection.Definition, map[string]source.Connection, error) {
	workspace := host.workspace
	graph, err := workspace.GroupGraph(ctx)
	if err != nil {
		return nil, nil, err
	}
	sourceID := scope.SubjectID
	switch scope.Scope {
	case "definition":
		sourceID = graph.Identities[graph.Identities[scope.SubjectID].Owner].Owner
	case "node":
		sourceID = graph.Identities[scope.SubjectID].Owner
	}
	var owners []string
	if scope.Scope == "all" {
		for id, kind := range graph.Identities {
			if kind.Kind == "source" && !kind.Missing {
				owners = append(owners, id)
			}
		}
		slices.Sort(owners)
	} else if sourceID != "" && graph.Identities[sourceID].Kind == "source" && !graph.Identities[sourceID].Missing {
		owners = []string{sourceID}
	}
	definitions := []detection.Definition{}
	params := make(map[string]source.Connection)
	for _, owner := range owners {
		raw, err := workspace.ReadSourceGraph(ctx, owner)
		if err != nil {
			return nil, nil, err
		}
		if len(raw) == 0 {
			continue
		}
		var identity source.Reconciliation
		err = json.Unmarshal(raw, &identity)
		clear(raw)
		if err != nil {
			return nil, nil, err
		}
		var wantNodes []string
		for _, d := range identity.State.Definitions {
			if !d.Present || scope.Scope == "node" && d.NodeID != scope.SubjectID || scope.Scope == "definition" && d.ID != scope.SubjectID {
				continue
			}
			definitions = append(definitions, detection.Definition{DefinitionID: d.ID, NodeID: d.NodeID, SourceID: owner, Fingerprint: d.Fingerprint})
			wantNodes = append(wantNodes, d.NodeID)
		}
		if connections && len(wantNodes) > 0 {
			nodes := make(map[string]generation.Node)
			targetReader := &ConfigService{workspace: host}
			if _, err := targetReader.readTargetNodes(ctx, owner, wantNodes, nodes); err != nil {
				return nil, nil, err
			}
			for _, node := range nodes {
				for _, def := range node.Definitions {
					params[def.ID] = def.Connection
				}
			}
		}
	}
	return definitions, params, nil
}

func (s *TasksService) ListDetectionResults(ctx context.Context, scope DetectionScope) Result[[]detection.Result] {
	if !validDetectionScope(scope) {
		return problemKey[[]detection.Result]("INVALID_INPUT", "err.detectionresults.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	_, results, err := s.currentResults(ctx, scope)
	if err != nil {
		return problemKey[[]detection.Result]("DETECTION_READ_FAILED", "err.detectionresults.detectionReadFailed", nil)
	}
	return success(results)
}

func (s *TasksService) GetDetectionSummary(ctx context.Context, scope DetectionScope) Result[detection.Summary] {
	if !validDetectionScope(scope) {
		return problemKey[detection.Summary]("INVALID_INPUT", "err.detectionresults.invalidInput2", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	definitions, results, err := s.currentResults(ctx, scope)
	if err != nil {
		return problemKey[detection.Summary]("DETECTION_READ_FAILED", "err.detectionresults.detectionReadFailed2", nil)
	}
	return success(detection.Summarize(definitions, results))
}

func (s *TasksService) currentResults(ctx context.Context, scope DetectionScope) ([]detection.Definition, []detection.Result, error) {
	items, _, err := readDetectionDefinitions(ctx, s.workspace, scope, false)
	if err != nil {
		return nil, nil, err
	}
	w := s.workspace.workspace
	if err := w.EnsureDetection(ctx); err != nil {
		return nil, nil, err
	}
	results, err := w.DetectionResults(ctx, detectionFingerprints(items))
	return items, results, err
}

func detectionFingerprints(items []detection.Definition) map[string]string {
	fingerprints := make(map[string]string, len(items))
	for _, item := range items {
		fingerprints[item.DefinitionID] = item.Fingerprint
	}
	return fingerprints
}

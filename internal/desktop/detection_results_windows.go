package desktop

import (
	"context"
	"encoding/json"
	"slices"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/resources"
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
	catalog, err := workspace.WorkspaceCatalog(ctx)
	if err != nil {
		return nil, nil, err
	}
	definitions := []detection.Definition{}
	params := make(map[string]source.Connection)
	configs, err := workspace.Configurations(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, config := range configs {
		if config.Snapshot == nil {
			continue
		}
		for _, owner := range config.Snapshot.Sources {
			appendSnapshotDefinitions(&definitions, params, owner, scope, connections)
		}
	}
	for _, owner := range detectionOwners(catalog, scope) {
		if err := appendGraphDefinitions(ctx, host, &definitions, params, owner, scope, connections); err != nil {
			return nil, nil, err
		}
	}
	return definitions, params, nil
}

// detectionOwners lists the sources whose reconciliation graphs hold the
// definitions a scope can see.
func detectionOwners(catalog resources.WorkspaceCatalog, scope DetectionScope) []string {
	sourceID := scope.SubjectID
	switch scope.Scope {
	case "definition":
		sourceID = catalog.Identities[catalog.Identities[scope.SubjectID].Owner].Owner
	case "node":
		sourceID = catalog.Identities[scope.SubjectID].Owner
	}
	if scope.Scope == "all" {
		owners := make([]string, 0, len(catalog.Identities))
		for id, identity := range catalog.Identities {
			if identity.Kind == "source" && !identity.Missing {
				owners = append(owners, id)
			}
		}
		slices.Sort(owners)
		return owners
	}
	if sourceID != "" && catalog.Identities[sourceID].Kind == "source" && !catalog.Identities[sourceID].Missing {
		return []string{sourceID}
	}
	return nil
}

// inDetectionScope reports whether one reconciled definition belongs to the
// requested scope.
func inDetectionScope(scope DetectionScope, sourceID, nodeID, definitionID string) bool {
	switch scope.Scope {
	case "source":
		return sourceID == scope.SubjectID
	case "node":
		return nodeID == scope.SubjectID
	case "definition":
		return definitionID == scope.SubjectID
	}
	return true
}

// appendSnapshotDefinitions adds the definitions a configuration snapshot
// resolves for the scope.
func appendSnapshotDefinitions(definitions *[]detection.Definition, params map[string]source.Connection, owner resources.OwnedSource, scope DetectionScope, connections bool) {
	if owner.Suppressed || scope.Scope == "source" && (owner.Missing || string(owner.ID) != scope.SubjectID) {
		return
	}
	for _, node := range owner.Nodes {
		if node.Missing || node.Suppressed || !inDetectionScope(scope, string(owner.ID), string(node.ID), node.DefinitionID) {
			continue
		}
		*definitions = append(*definitions, detection.Definition{
			DefinitionID: node.DefinitionID, NodeID: string(node.ID), SourceID: string(owner.ID), Fingerprint: node.Fingerprint,
		})
		if connections {
			params[node.DefinitionID] = node.Connection
		}
	}
}

// appendGraphDefinitions adds the definitions one stored reconciliation graph
// still holds, reading their connections when the caller needs them.
func appendGraphDefinitions(ctx context.Context, host *WorkspaceService, definitions *[]detection.Definition, params map[string]source.Connection, owner string, scope DetectionScope, connections bool) error {
	raw, err := host.workspace.ReadSourceGraph(ctx, owner)
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	var identity source.Reconciliation
	err = json.Unmarshal(raw, &identity)
	clear(raw)
	if err != nil {
		return err
	}
	wantNodes := appendGraphState(definitions, identity.State, owner, scope)
	if !connections || len(wantNodes) == 0 {
		return nil
	}
	nodes := make(map[string]generation.Node)
	if _, err := host.config().readTargetNodes(ctx, owner, wantNodes, nodes); err != nil {
		return err
	}
	for _, node := range nodes {
		for _, def := range node.Definitions {
			params[def.ID] = def.Connection
		}
	}
	return nil
}

// appendGraphState adds the present definitions of one source anchor and
// returns the node IDs whose connections the caller still needs.
func appendGraphState(definitions *[]detection.Definition, state source.IdentityState, owner string, scope DetectionScope) []string {
	var wantNodes []string
	for _, def := range state.Definitions {
		if !def.Present || !inDetectionScope(scope, owner, def.NodeID, def.ID) {
			continue
		}
		*definitions = append(*definitions, detection.Definition{DefinitionID: def.ID, NodeID: def.NodeID, SourceID: owner, Fingerprint: def.Fingerprint})
		wantNodes = append(wantNodes, def.NodeID)
	}
	return wantNodes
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
		return problemKey[detection.Summary]("INVALID_INPUT", "err.detectionresults.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	definitions, results, err := s.currentResults(ctx, scope)
	if err != nil {
		return problemKey[detection.Summary]("DETECTION_READ_FAILED", "err.detectionresults.detectionReadFailed", nil)
	}
	return success(detection.Summarize(definitions, results))
}

func (s *TasksService) currentResults(ctx context.Context, scope DetectionScope) ([]detection.Definition, []detection.Result, error) {
	items, _, err := readDetectionDefinitions(ctx, s.workspace, scope, false)
	if err != nil {
		return nil, nil, err
	}
	w := s.workspace.workspace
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

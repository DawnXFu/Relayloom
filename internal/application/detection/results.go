package detection

import (
	"context"
	"encoding/json"
	"slices"

	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

// Results reports the stored probe results of the definitions the scope
// currently resolves. A definition whose connection moved keeps no result: the
// fingerprint filter drops the stale row.
func (s *Service) Results(ctx context.Context, scope Scope) ([]detection.Result, *Failure) {
	if !validScope(scope) {
		return nil, failure(FailureInvalidScope)
	}
	s.lock.Lock()
	defer s.lock.Unlock()
	_, results, err := s.currentResults(ctx, scope)
	if err != nil {
		return nil, failure(FailureResultRead)
	}
	return results, nil
}

// Summary counts the current definition status across every endpoint.
func (s *Service) Summary(ctx context.Context, scope Scope) (detection.Summary, *Failure) {
	if !validScope(scope) {
		return detection.Summary{}, failure(FailureInvalidScope)
	}
	s.lock.Lock()
	defer s.lock.Unlock()
	definitions, results, err := s.currentResults(ctx, scope)
	if err != nil {
		return detection.Summary{}, failure(FailureResultRead)
	}
	return detection.Summarize(definitions, results), nil
}

func (s *Service) currentResults(ctx context.Context, scope Scope) ([]detection.Definition, []detection.Result, error) {
	items, _, err := s.definitions(ctx, scope, false)
	if err != nil {
		return nil, nil, err
	}
	results, err := s.ports.Results(ctx, Fingerprints(items))
	return items, results, err
}

// definitions resolves the probe definitions one scope covers. connections
// additionally reads the connection payload of every stored node a task will
// probe, so a queued task carries everything it needs to run after a restart.
func (s *Service) definitions(ctx context.Context, scope Scope, connections bool) ([]detection.Definition, map[string]source.Connection, error) {
	catalog, err := s.ports.WorkspaceCatalog(ctx)
	if err != nil {
		return nil, nil, err
	}
	definitions := []detection.Definition{}
	params := make(map[string]source.Connection)
	configs, err := s.ports.Configurations(ctx)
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
		if err := s.appendGraphDefinitions(ctx, &definitions, params, owner, scope, connections); err != nil {
			return nil, nil, err
		}
	}
	return definitions, params, nil
}

// detectionOwners lists the sources whose reconciliation graphs hold the
// definitions a scope can see.
func detectionOwners(catalog resources.WorkspaceCatalog, scope Scope) []string {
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
func inDetectionScope(scope Scope, sourceID, nodeID, definitionID string) bool {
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
func appendSnapshotDefinitions(definitions *[]detection.Definition, params map[string]source.Connection, owner resources.OwnedSource, scope Scope, connections bool) {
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
func (s *Service) appendGraphDefinitions(ctx context.Context, definitions *[]detection.Definition, params map[string]source.Connection, owner string, scope Scope, connections bool) error {
	raw, err := s.ports.ReadSourceGraph(ctx, owner)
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
	nodes, err := s.ports.Connections(ctx, owner, wantNodes)
	if err != nil {
		return err
	}
	for _, node := range nodes {
		params[node.DefinitionID] = node.Connection
	}
	return nil
}

// appendGraphState adds the present definitions of one source anchor and
// returns the node IDs whose connections the caller still needs.
func appendGraphState(definitions *[]detection.Definition, state source.IdentityState, owner string, scope Scope) []string {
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

// Fingerprints indexes the current definition fingerprint of every definition,
// so a result read only keeps rows that still describe the workspace.
func Fingerprints(items []detection.Definition) map[string]string {
	fingerprints := make(map[string]string, len(items))
	for _, item := range items {
		fingerprints[item.DefinitionID] = item.Fingerprint
	}
	return fingerprints
}

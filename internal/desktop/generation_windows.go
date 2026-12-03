package desktop

import (
	"context"
	"encoding/json"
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
	return s.resolveNodes(ctx, config, target, previous, targeturi.Compatible)
}

func (s *ConfigService) resolveNodes(ctx context.Context, config resources.Configuration, target resources.Target, previous map[string]string, compatible func(source.Connection) bool) (generation.Snapshot, []generation.Diagnostic, error) {
	if config.Snapshot != nil {
		catalog := config.Snapshot.Catalog()
		config, invalid := projectConfigurationMembers(config, target)
		scope := resources.ExpandScope(catalog, config)
		if target.Format == "uri_base64" {
			scope.Missing = nil
			invalid = nil
		}
		nodes := make(map[string]generation.Node)
		wanted := make(map[string]bool, len(scope.Nodes))
		for _, id := range scope.Nodes {
			wanted[id] = true
		}
		for _, item := range config.Snapshot.Sources {
			for _, node := range item.Nodes {
				id := string(node.ID)
				if wanted[id] {
					nodes[id] = generation.Node{Definitions: []generation.Definition{{
						ID: node.DefinitionID, Name: node.Name, Connection: node.Connection,
					}}}
				}
			}
		}
		resolved, issues := generation.Resolve(config, target, scope, nodes, previous, compatible)
		return resolved, append(issues, invalid...), nil
	}
	workspace := s.workspace.workspace
	catalog, err := workspace.WorkspaceCatalog(ctx)
	if err != nil {
		return generation.Snapshot{}, nil, err
	}
	scope := resources.ExpandScope(catalog, config)
	if scope.Limited {
		snapshot, issues := generation.Resolve(config, target, scope, nil, previous, compatible)
		return snapshot, issues, nil
	}
	owners := make(map[string][]string)
	for _, id := range scope.Nodes {
		owner := catalog.Identities[id].Owner
		owners[owner] = append(owners[owner], id)
	}
	for _, id := range scope.Sources {
		if _, known := owners[id]; !known {
			owners[id] = nil
		}
	}
	sourceIDs := make([]string, 0, len(owners))
	for id := range owners {
		sourceIDs = append(sourceIDs, id)
	}
	slices.Sort(sourceIDs)
	nodes := make(map[string]generation.Node)
	var issues []generation.Diagnostic
	for _, id := range sourceIDs {
		dynamic := slices.Contains(scope.Sources, id)
		unresolved, err := s.readTargetNodes(ctx, id, owners[id], nodes)
		if err != nil {
			return generation.Snapshot{}, nil, err
		}
		if dynamic && (unresolved || len(owners[id]) == 0) {
			code := "EMPTY_SOURCE"
			if unresolved {
				code = "IDENTITY_CONFLICT"
			}
			issues = append(issues, generation.Diagnostic{Code: code, SubjectID: id, TargetID: target.ID, Field: "scope"})
		}
	}
	for _, preference := range config.ConnectionPreferences {
		if preference.TargetID == target.ID && catalog.Identities[preference.DefinitionID].Missing {
			issues = append(issues, generation.Diagnostic{Code: "MISSING_REFERENCE", SubjectID: preference.DefinitionID, TargetID: target.ID, Field: "connectionPreferences"})
		}
	}
	snapshot, selectionIssues := generation.Resolve(config, target, scope, nodes, previous, compatible)
	return snapshot, append(selectionIssues, issues...), nil
}

// compileTarget resolves and renders the workspace snapshot. Preflight uses it
// for preflight and tests. The generation worker also applies a size limit before publication.
func (s *ConfigService) compileTarget(ctx context.Context, config resources.Configuration, target resources.Target, previous map[string]string) (generation.Snapshot, []byte, []generation.Diagnostic, error) {
	full, issues, err := s.resolveTarget(ctx, config, target, previous)
	if err != nil || len(issues) > 0 {
		return full.Snapshot, nil, issues, err
	}
	data, issues, err := renderTarget(full)
	return full.Snapshot, data, issues, err
}

func renderTarget(full generation.FullSnapshot) ([]byte, []generation.Diagnostic, error) {
	switch full.Target.Format {
	case "uri_base64":
		data, err := targeturi.Compile(full.Snapshot)
		return data, nil, err
	case "singbox":
		return targetsingbox.Compile(full)
	}
	return targetmihomo.Compile(full)
}

func (s *ConfigService) resolveTarget(ctx context.Context, config resources.Configuration, target resources.Target, previous map[string]string) (generation.FullSnapshot, []generation.Diagnostic, error) {
	compatible := targetmihomo.Compatible
	switch target.Format {
	case "uri_base64":
		compatible = targeturi.Compatible
	case "singbox":
		compatible = targetsingbox.Compatible
	}
	snapshot, issues, err := s.resolveNodes(ctx, config, target, previous, compatible)
	full := generation.FullSnapshot{Snapshot: snapshot}
	if target.Format == "uri_base64" || err != nil ||
		(len(issues) == 1 && issues[0].Code == resources.ExpansionLimit) {
		return full, issues, err
	}
	workspace := s.workspace.workspace
	catalog, err := s.configurationCatalog(ctx, config)
	if err != nil {
		return full, nil, err
	}
	if config.Snapshot != nil {
		config, _ = projectConfigurationMembers(config, target)
	}
	full, policyIssues := generation.ResolvePolicies(config, snapshot, resources.ExpandScope(catalog, config), catalog)
	runtime, err := loadRuntimeSettings(ctx, workspace)
	if err != nil {
		return full, nil, err
	}
	full.Geo = runtime.geoSettings()
	return full, append(issues, policyIssues...), nil
}

func projectConfigurationMembers(config resources.Configuration, target resources.Target) (resources.Configuration, []generation.Diagnostic) {
	type edgeKey struct {
		groupID string
		ref     resources.Ref
	}
	missing := make(map[edgeKey]bool)
	var issues []generation.Diagnostic
	for _, edge := range config.Snapshot.Edges {
		if edge.InvalidatedAt != "" {
			missing[edgeKey{edge.GroupID, edge.Target}] = true
			issues = append(issues, generation.Diagnostic{
				Code: "MISSING_REFERENCE", SubjectID: string(edge.ID), TargetID: target.ID, Field: "groups/" + edge.GroupID + "/members",
			})
		}
	}
	if len(missing) == 0 {
		return config, issues
	}
	config.Groups = slices.Clone(config.Groups)
	for i := range config.Groups {
		group := &config.Groups[i]
		group.Members = slices.DeleteFunc(slices.Clone(group.Members), func(ref resources.Ref) bool {
			return missing[edgeKey{group.ID, ref}]
		})
	}
	return config, issues
}

func (s *ConfigService) readTargetNodes(ctx context.Context, sourceID string, ids []string, nodes map[string]generation.Node) (bool, error) {
	workspace := s.workspace.workspace
	encoded, err := workspace.ReadSourceGraph(ctx, sourceID)
	if err != nil || len(encoded) == 0 {
		return false, err
	}
	var graph source.Reconciliation
	err = json.Unmarshal(encoded, &graph)
	clear(encoded)
	if err != nil {
		return false, err
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	byEntry := make(map[string][]source.ObservationLink)
	var unresolved bool
	for _, link := range graph.Links {
		unresolved = unresolved || link.Conflict && link.NodeID == ""
		if wanted[link.NodeID] {
			byEntry[link.EntryID] = append(byEntry[link.EntryID], link)
		}
	}
	entries := make([]string, 0, len(byEntry))
	for id := range byEntry {
		entries = append(entries, id)
	}
	slices.Sort(entries)
	seen := make(map[string]bool)
	for _, entry := range entries {
		payload, err := workspace.ReadSourceInput(ctx, entry)
		if err != nil {
			return false, err
		}
		var saved storedSourceInput
		err = json.Unmarshal(payload, &saved)
		clear(payload)
		if err != nil {
			return false, err
		}
		for _, link := range byEntry[entry] {
			node := nodes[link.NodeID]
			node.Conflict = node.Conflict || link.Conflict
			if !seen[link.DefinitionID] && link.Index > 0 && link.Index <= len(saved.Input.Records) {
				row := saved.Input.Records[link.Index-1]
				if row.Index == link.Index && row.State == source.Complete && row.Connection != nil {
					node.Definitions = append(node.Definitions, generation.Definition{ID: link.DefinitionID, Name: row.Name, Connection: *row.Connection})
					seen[link.DefinitionID] = true
				}
			}
			nodes[link.NodeID] = node
		}
	}
	return unresolved, nil
}

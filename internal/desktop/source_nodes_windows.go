package desktop

import (
	"context"
	"strconv"

	"relayloom/internal/domain/source"
	"relayloom/locales"
)

type DefinitionSummary struct {
	ID          string `json:"id"`
	NodeID      string `json:"nodeId"`
	SourceID    string `json:"sourceId"`
	Name        string `json:"name"`
	Protocol    string `json:"protocol"`
	Transport   string `json:"transport,omitempty"`
	TLS         bool   `json:"tls"`
	UDP         *bool  `json:"udp,omitempty"`
	Manual      bool   `json:"manual"`
	Revision    string `json:"revision"`
	RecordIndex int    `json:"recordIndex"`
}

type SourceNodeSummary struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Definitions []DefinitionSummary `json:"definitions"`
}

type SourceEntrySummary struct {
	ID     string      `json:"id"`
	Kind   string      `json:"kind"`
	Manual bool        `json:"manual"`
	Status EntryStatus `json:"status"`
}

type ManualDefinitionPage struct {
	SourceID string              `json:"sourceId"`
	Revision string              `json:"revision"`
	Items    []DefinitionSummary `json:"items"`
}

func (collection editableSource) definitionItems(revision string) []DefinitionSummary {
	links := make(map[int]source.ObservationLink)
	for _, link := range collection.graph.Links {
		if link.EntryID == collection.entryID {
			links[link.Index] = link
		}
	}
	items := make([]DefinitionSummary, 0, len(collection.input.Input.Records))
	for _, record := range collection.input.Input.Records {
		link, ok := links[record.Index]
		if !ok || link.DefinitionID == "" {
			continue
		}
		items = append(items, definitionSummary(link, collection.id, collection.input, revision))
	}
	return items
}

func manualNodeCount(graph source.Reconciliation) int {
	count := 0
	for _, node := range graph.State.Nodes {
		if node.Present {
			count++
		}
	}
	return count
}

func (s *SourceService) ListManualDefinitions(ctx context.Context) Result[ManualDefinitionPage] {
	return s.ListEditableDefinitions(ctx, SourceRequest{})
}

func (s *SourceService) ListEditableDefinitions(ctx context.Context, request SourceRequest) Result[ManualDefinitionPage] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[ManualDefinitionPage]("WORKSPACE_UNAVAILABLE", "err.sourcenodes.workspaceUnavailable", nil)
	}
	revision := strconv.FormatInt(settings.Revision, 10)
	collection, code := s.readEditableSource(ctx, request.SourceID)
	if code == "NOT_FOUND" {
		return success(ManualDefinitionPage{Revision: revision, Items: []DefinitionSummary{}})
	}
	if code != "" {
		return editableSourceProblem[ManualDefinitionPage](code)
	}
	return success(ManualDefinitionPage{SourceID: collection.id, Revision: revision, Items: collection.definitionItems(revision)})
}

func definitionSummary(link source.ObservationLink, owner string, input storedSourceInput, revision string) DefinitionSummary {
	view := DefinitionSummary{
		ID: link.DefinitionID, NodeID: link.NodeID, SourceID: owner, Name: link.Name,
		Manual: input.Manual, Revision: revision, RecordIndex: link.Index,
	}
	if link.Index > 0 && link.Index <= len(input.Input.Records) {
		if row := input.Input.Records[link.Index-1]; row.Connection != nil {
			view.Protocol, view.Transport, view.TLS = row.Connection.Protocol, row.Connection.Transport.Kind, row.Connection.TLS != nil
			view.UDP = row.Connection.UDP
		}
	}
	return view
}

func (s *SourceService) ListEntries(ctx context.Context, request SourceRequest) Result[[]SourceEntrySummary] {
	if !validUUID(request.SourceID) {
		return problemKey[[]SourceEntrySummary]("INVALID_INPUT", "err.sourcenodes.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	list, err := w.SourceEntries(ctx, request.SourceID, false)
	if err != nil {
		return problemKey[[]SourceEntrySummary]("SOURCE_READ_FAILED", "err.sourcenodes.sourceReadFailed", nil)
	}
	settings, err := w.Settings(ctx)
	if err != nil {
		return problemKey[[]SourceEntrySummary]("WORKSPACE_UNAVAILABLE", "err.sourcenodes.workspaceUnavailable", nil)
	}
	rows := make([]SourceEntrySummary, 0, len(list))
	for _, entry := range list {
		input, err := s.savedEntry(ctx, entry.ID)
		if err != nil {
			return problemKey[[]SourceEntrySummary]("SOURCE_READ_FAILED", "err.sourcenodes.sourceReadFailed", nil)
		}
		status := input.Refresh
		if input.Profile == nil {
			status.State = "static"
		}
		rows = append(rows, SourceEntrySummary{ID: entry.ID, Kind: entry.Kind, Manual: input.Manual,
			Status: EntryStatus{Revision: strconv.FormatInt(settings.Revision, 10), Refresh: status}})
	}
	return success(rows)
}

func (s *SourceService) ListNodes(ctx context.Context, request SourceRequest) Result[[]SourceNodeSummary] {
	if !validUUID(request.SourceID) {
		return problemKey[[]SourceNodeSummary]("INVALID_INPUT", "err.sourcenodes.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	nodes, err := s.listNodes(ctx, request.SourceID)
	if err != nil {
		return problemKey[[]SourceNodeSummary]("SOURCE_READ_FAILED", "err.sourcenodes.logicalNodeReadFailed", nil)
	}
	return success(nodes)
}

func (s *SourceService) GetNode(ctx context.Context, request GroupRequest) Result[SourceNodeSummary] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	catalog, err := s.workspace.workspace.WorkspaceCatalog(ctx)
	if err != nil {
		return problemKey[SourceNodeSummary]("SOURCE_READ_FAILED", "err.sourcenodes.logicalNodeReadFailed", nil)
	}
	nodes, err := s.listNodes(ctx, catalog.Identities[request.ID].Owner)
	if err == nil {
		for _, node := range nodes {
			if node.ID == request.ID {
				return success(node)
			}
		}
	}
	return problemKey[SourceNodeSummary]("NOT_FOUND", "err.sourcenodes.notFound", nil)
}

func (s *SourceService) getDefinition(ctx context.Context, request GroupRequest) Result[DefinitionSummary] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	catalog, err := s.workspace.workspace.WorkspaceCatalog(ctx)
	if err != nil {
		return problemKey[DefinitionSummary]("SOURCE_READ_FAILED", "err.sourcenodes.connectionDefinitionReadFailed", nil)
	}
	nodes, err := s.listNodes(ctx, catalog.Identities[catalog.Identities[request.ID].Owner].Owner)
	if err == nil {
		for _, node := range nodes {
			for _, definition := range node.Definitions {
				if definition.ID == request.ID {
					return success(definition)
				}
			}
		}
	}
	return problemKey[DefinitionSummary]("NOT_FOUND", "err.sourcenodes.connectionNotFound", nil)
}

func (s *SourceService) listNodes(ctx context.Context, owner string) ([]SourceNodeSummary, error) {
	graph, err := s.readGraph(ctx, owner)
	if err != nil {
		return nil, err
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return nil, err
	}
	revision := strconv.FormatInt(settings.Revision, 10)
	rows := []SourceNodeSummary{}
	index := make(map[string]int)
	seen := make(map[string]bool)
	inputs := make(map[string]storedSourceInput)
	for _, link := range graph.Links {
		if link.DefinitionID == "" || seen[link.DefinitionID] {
			continue
		}
		input, ok := inputs[link.EntryID]
		if !ok {
			input, err = s.savedEntry(ctx, link.EntryID)
			if err != nil {
				return nil, err
			}
			inputs[link.EntryID] = input
		}
		if link.Index <= 0 || link.Index > len(input.Input.Records) {
			continue
		}
		i, ok := index[link.NodeID]
		if !ok {
			i = len(rows)
			index[link.NodeID] = i
			name := link.Name
			if name == "" {
				name = locales.T("name.untitledNode", nil)
			}
			rows = append(rows, SourceNodeSummary{ID: link.NodeID, Name: name})
		}
		rows[i].Definitions = append(rows[i].Definitions, definitionSummary(link, owner, input, revision))
		seen[link.DefinitionID] = true
	}
	return rows, nil
}

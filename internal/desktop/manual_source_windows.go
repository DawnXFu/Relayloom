package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/domain/source"
	"relayloom/internal/infrastructure/sqlite"
)

type ManualDefinitionDraft struct {
	Name             string `json:"name"`
	URI              string `json:"uri"`
	DefinitionID     string `json:"definitionId,omitempty"`
	ExpectedRevision string `json:"expectedRevision,omitempty"`
}

type DefinitionSummary struct {
	ID        string `json:"id"`
	NodeID    string `json:"nodeId"`
	SourceID  string `json:"sourceId"`
	Name      string `json:"name"`
	Protocol  string `json:"protocol"`
	Transport string `json:"transport,omitempty"`
	TLS       bool   `json:"tls"`
	Manual    bool   `json:"manual"`
	Revision  string `json:"revision"`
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

// parseManual returns the stored input or the precise parse error code so the
// desktop binding can explain why a link was rejected instead of a generic
// "invalid input".
func parseManual(draft ManualDefinitionDraft) (storedSourceInput, string) {
	name := strings.TrimSpace(draft.Name)
	if name == "" || len(name) > 160 || strings.ContainsFunc(name, unicode.IsControl) || strings.Contains(name, "://") || len(draft.URI) > 8192 {
		return storedSourceInput{}, "INVALID_INPUT"
	}
	input := sourceinput.Parse([]byte(draft.URI))
	if input.Format != "uri" || len(input.Records) != 1 || input.Records[0].State != source.Complete {
		code := input.Code
		if len(input.Records) == 1 && input.Records[0].Code != "" {
			code = input.Records[0].Code
		}
		if code == "" {
			code = "INVALID_INPUT"
		}
		return storedSourceInput{}, code
	}
	input.Records[0].Name = name
	return storedSourceInput{Input: input, Manual: true}, ""
}

func manualParseMessage(code string) string {
	switch code {
	case "", "INVALID_INPUT":
		return "请输入有效的名称和单条节点链接。"
	case "UNSUPPORTED_ANYTLS_OPTIONS":
		return "该 anytls 链接包含暂不支持的参数。"
	case "INVALID_ANYTLS_OPTIONS":
		return "anytls 参数无效，请检查 udp 与空闲会话设置。"
	case "INVALID_TLS_OPTIONS":
		return "TLS 参数无效，请检查 insecure、alpn 与 sni。"
	case "INVALID_ENDPOINT":
		return "节点地址或端口无效。"
	case "INVALID_URI":
		return "节点链接格式不正确。"
	case "UNSUPPORTED_PROTOCOL":
		return "暂不支持该节点协议。"
	}
	if reason, _, _ := diagnosticMessage(code); reason != "" {
		return reason
	}
	return "请输入有效的名称和单条节点链接。"
}

func (s *SourceService) CreateManualDefinition(ctx context.Context, draft ManualDefinitionDraft) Result[DefinitionSummary] {
	input, code := parseManual(draft)
	if code != "" || draft.DefinitionID != "" || draft.ExpectedRevision != "" {
		if code == "" {
			code = "INVALID_INPUT"
		}
		return problem[DefinitionSummary](code, manualParseMessage(code))
	}
	sourceID, srcErr := uuid.NewRandom()
	entryID, entryErr := uuid.NewRandom()
	payload, marshalErr := json.Marshal(input)
	defer clear(payload)
	if err := errors.Join(srcErr, entryErr, marshalErr); err != nil {
		return problem[DefinitionSummary]("INTERNAL_ERROR", "无法准备自建节点。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	settings, err := w.Settings(ctx)
	if err != nil {
		return problem[DefinitionSummary]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	graph, reconciled, err := s.sourceGraph(ctx, sourceID.String(), entryID.String(), payload)
	defer clear(graph)
	if err != nil || len(reconciled.State.Definitions) != 1 {
		return problem[DefinitionSummary]("SOURCE_SAVE_FAILED", "无法计算节点关联。")
	}
	seq, err := w.CommitSourceInput(ctx, sqlite.SourceEntryImport{SourceID: sourceID.String(), EntryID: entryID.String(), Name: input.Input.Records[0].Name,
		Kind: "text", Payload: payload, Graph: graph, Identity: reconciled.State, Revision: settings.Revision})
	if err != nil {
		return problem[DefinitionSummary]("SOURCE_SAVE_FAILED", "无法保存自建节点。")
	}
	if s.workspace.autoDetection != nil {
		s.workspace.autoDetection(ctx, sourceID.String(), sourceIdentityDelta{next: reconciled.State})
	}
	revision := strconv.FormatInt(seq, 10)
	emitSourceDefinition(sourceID.String(), revision)
	return success(definitionSummary(reconciled.Links[0], sourceID.String(), input, revision))
}

func (s *SourceService) UpdateManualDefinition(ctx context.Context, draft ManualDefinitionDraft) Result[DefinitionSummary] {
	input, code := parseManual(draft)
	if code != "" || !validUUID(draft.DefinitionID) {
		if code == "" || !validUUID(draft.DefinitionID) {
			code = "INVALID_INPUT"
		}
		return problem[DefinitionSummary](code, manualParseMessage(code))
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	owner, graph, _, err := s.manualGraph(ctx, draft.DefinitionID)
	if err != nil {
		return problem[DefinitionSummary]("NOT_FOUND", "找不到可编辑的自建连接。")
	}
	w := s.workspace.workspace
	settings, err := w.Settings(ctx)
	if err != nil || strconv.FormatInt(settings.Revision, 10) != draft.ExpectedRevision {
		return problem[DefinitionSummary]("REVISION_CONFLICT", "工作区已更新，请重新读取。")
	}
	key, err := w.SourceRequestKey(ctx)
	if err != nil {
		return problem[DefinitionSummary]("WORKSPACE_UNAVAILABLE", "无法读取工作区密钥。")
	}
	defer clear(key)
	row := input.Input.Records[0]
	fingerprint, err := source.ConnectionFingerprint(key, *row.Connection)
	if err != nil {
		return problem[DefinitionSummary]("INTERNAL_ERROR", "无法计算连接参数。")
	}
	prior := graph.State
	prior.Definitions = slices.Clone(prior.Definitions)
	graph.State.Definitions[0].Fingerprint = fingerprint
	graph.State.Nodes[0].Names = []string{row.Name}
	graph.Links[0].Name, graph.Links[0].Fingerprint = row.Name, fingerprint
	payload, err := json.Marshal(input)
	defer clear(payload)
	graphBytes, graphErr := json.Marshal(graph)
	defer clear(graphBytes)
	if err != nil || graphErr != nil {
		return problem[DefinitionSummary]("INTERNAL_ERROR", "无法编码自建连接。")
	}
	seq, err := w.CommitSourceRefresh(ctx, sqlite.SourceEntryImport{SourceID: owner, EntryID: graph.Links[0].EntryID,
		Payload: payload, Graph: graphBytes, Identity: graph.State})
	if err != nil {
		return problem[DefinitionSummary]("SOURCE_SAVE_FAILED", "无法保存自建连接。")
	}
	if s.workspace.autoDetection != nil {
		s.workspace.autoDetection(ctx, owner, sourceIdentityDelta{prior, graph.State})
	}
	revision := strconv.FormatInt(seq, 10)
	emitSourceDefinition(owner, revision)
	return success(definitionSummary(graph.Links[0], owner, input, revision))
}

func (s *SourceService) PreviewDeleteManualDefinition(ctx context.Context, request SourceImpactRequest) Result[EntryRemovalPreview] {
	if !validUUID(request.ID) {
		return problem[EntryRemovalPreview]("INVALID_INPUT", "连接标识无效。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	dependencies, err := s.workspace.workspace.DependencyGraph(ctx)
	if err != nil {
		return problem[EntryRemovalPreview]("SOURCE_READ_FAILED", "无法读取自建连接。")
	}
	definition := dependencies.Identities[request.ID]
	owner := dependencies.Identities[definition.Owner].Owner
	graph, err := s.readGraph(ctx, owner)
	if err == nil && definition.Kind == "connection_definition" && !definition.Missing {
		for _, link := range graph.Links {
			if link.DefinitionID != request.ID {
				continue
			}
			if input, err := s.savedEntry(ctx, link.EntryID); err == nil && input.Manual {
				return s.previewEntryRemoval(ctx, link.EntryID, request.ExpectedRevision, true)
			}
		}
	}
	return problem[EntryRemovalPreview]("NOT_FOUND", "找不到自建连接。")
}

func (s *SourceService) DeleteManualDefinition(ctx context.Context, confirmation GroupConfirmation) Result[ImportedSourceChange] {
	return s.confirmEntryRemoval(ctx, confirmation.Token, true)
}

func (s *SourceService) manualGraph(ctx context.Context, id string) (string, source.Reconciliation, storedSourceInput, error) {
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return "", source.Reconciliation{}, storedSourceInput{}, err
	}
	owner := graph.Identities[graph.Identities[id].Owner].Owner
	value, err := s.readGraph(ctx, owner)
	if err != nil || len(value.State.Nodes) != 1 || len(value.State.Definitions) != 1 || len(value.Links) != 1 ||
		!value.State.Definitions[0].Present || value.State.Definitions[0].ID != id {
		return "", source.Reconciliation{}, storedSourceInput{}, errors.New("manual definition not found")
	}
	input, err := s.savedEntry(ctx, value.Links[0].EntryID)
	if err != nil || !input.Manual || len(input.Input.Records) != 1 {
		return "", source.Reconciliation{}, storedSourceInput{}, errors.New("definition is not manual")
	}
	return owner, value, input, nil
}

func definitionSummary(link source.ObservationLink, owner string, input storedSourceInput, revision string) DefinitionSummary {
	row := input.Input.Records[link.Index-1]
	view := DefinitionSummary{ID: link.DefinitionID, NodeID: link.NodeID, SourceID: owner, Name: link.Name, Manual: input.Manual, Revision: revision}
	if row.Connection != nil {
		view.Protocol, view.Transport, view.TLS = row.Connection.Protocol, row.Connection.Transport.Kind, row.Connection.TLS != nil
	}
	return view
}

func (s *SourceService) ListEntries(ctx context.Context, request SourceRequest) Result[[]SourceEntrySummary] {
	if !validUUID(request.SourceID) {
		return problem[[]SourceEntrySummary]("INVALID_INPUT", "来源标识无效。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	w := s.workspace.workspace
	list, err := w.SourceEntries(ctx, request.SourceID, false)
	if err != nil {
		return problem[[]SourceEntrySummary]("SOURCE_READ_FAILED", "无法读取来源入口。")
	}
	settings, err := w.Settings(ctx)
	if err != nil {
		return problem[[]SourceEntrySummary]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	rows := make([]SourceEntrySummary, 0, len(list))
	for _, entry := range list {
		input, err := s.savedEntry(ctx, entry.ID)
		if err != nil {
			return problem[[]SourceEntrySummary]("SOURCE_READ_FAILED", "无法读取来源入口。")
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
		return problem[[]SourceNodeSummary]("INVALID_INPUT", "来源标识无效。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	nodes, err := s.listNodes(ctx, request.SourceID)
	if err != nil {
		return problem[[]SourceNodeSummary]("SOURCE_READ_FAILED", "无法读取逻辑节点。")
	}
	return success(nodes)
}

func (s *SourceService) GetNode(ctx context.Context, request GroupRequest) Result[SourceNodeSummary] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problem[SourceNodeSummary]("SOURCE_READ_FAILED", "无法读取逻辑节点。")
	}
	nodes, err := s.listNodes(ctx, graph.Identities[request.ID].Owner)
	if err == nil {
		for _, node := range nodes {
			if node.ID == request.ID {
				return success(node)
			}
		}
	}
	return problem[SourceNodeSummary]("NOT_FOUND", "找不到逻辑节点。")
}

func (s *SourceService) getDefinition(ctx context.Context, request GroupRequest) Result[DefinitionSummary] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problem[DefinitionSummary]("SOURCE_READ_FAILED", "无法读取连接定义。")
	}
	nodes, err := s.listNodes(ctx, graph.Identities[graph.Identities[request.ID].Owner].Owner)
	if err == nil {
		for _, node := range nodes {
			for _, definition := range node.Definitions {
				if definition.ID == request.ID {
					return success(definition)
				}
			}
		}
	}
	return problem[DefinitionSummary]("NOT_FOUND", "找不到连接定义。")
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
				name = "未命名节点"
			}
			rows = append(rows, SourceNodeSummary{ID: link.NodeID, Name: name})
		}
		rows[i].Definitions = append(rows[i].Definitions, definitionSummary(link, owner, input, revision))
		seen[link.DefinitionID] = true
	}
	return rows, nil
}

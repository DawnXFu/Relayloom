package desktop

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

type GroupDraft struct {
	ID               string          `json:"id,omitempty"`
	Owner            string          `json:"owner,omitempty"`
	Name             string          `json:"name"`
	Mode             string          `json:"mode"`
	Members          []resources.Ref `json:"members"`
	Selected         *resources.Ref  `json:"selected,omitempty"`
	ExpectedRevision string          `json:"expectedRevision,omitempty"`
}

type GroupRequest struct {
	ID string `json:"id"`
}
type GroupList struct {
	Items       []resources.Group `json:"items"`
	SnapshotSeq string            `json:"snapshotSeq"`
}
type GroupCandidate struct {
	Ref  resources.Ref `json:"ref"`
	Name string        `json:"name"`
}
type GroupCandidates struct {
	Items []GroupCandidate `json:"items"`
}
type GroupCandidateRequest struct {
	Owner string `json:"owner,omitempty"`
}
type GroupEdit struct {
	ID               string `json:"id"`
	Owner            string `json:"owner,omitempty"`
	Name             string `json:"name,omitempty"`
	ExpectedRevision string `json:"expectedRevision"`
}
type GroupImpact struct {
	Token      string   `json:"token"`
	Dependents []string `json:"dependents"`
}
type GroupConfirmation struct {
	Token string `json:"token"`
}
type GroupView struct {
	Group   resources.Group `json:"group"`
	Missing []resources.Ref `json:"missing"`
	Empty   []resources.Ref `json:"empty"`
}
type groupConfirmation struct {
	group   resources.Group
	action  string
	token   string
	seq     int64
	expires time.Time
}
type ResourcesService struct {
	workspace   *WorkspaceService
	pending     *groupConfirmation
	ruleFiles   FileHandles
	pendingRule *ruleConfirmation
}

func NewResourcesService(workspace *WorkspaceService) *ResourcesService {
	return &ResourcesService{workspace: workspace}
}

func (s *ResourcesService) ListGroups(ctx context.Context) Result[GroupList] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problem[GroupList]("RESOURCE_READ_FAILED", "无法读取代理组。")
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problem[GroupList]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	items := make([]resources.Group, 0)
	for _, group := range graph.Groups {
		items = append(items, group)
	}
	slices.SortFunc(items, func(a, b resources.Group) int { return cmp.Compare(a.ID, b.ID) })
	return success(GroupList{Items: items, SnapshotSeq: strconv.FormatInt(settings.Revision, 10)})
}

func (s *ResourcesService) GetGroupCandidates(ctx context.Context, request GroupCandidateRequest) Result[GroupCandidates] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problem[GroupCandidates]("RESOURCE_READ_FAILED", "无法读取代理资源。")
	}
	sourceNames := make(map[string]string)
	nodeNames := make(map[string]string)
	manualSources := make(map[string]bool)
	for id, identity := range graph.Identities {
		if identity.Missing || identity.Kind != "source" {
			continue
		}
		if src, err := s.workspace.workspace.ImportedSource(ctx, id); err == nil {
			sourceNames[id] = src.Name
		} else if !errors.Is(err, sql.ErrNoRows) {
			return problem[GroupCandidates]("RESOURCE_READ_FAILED", "无法读取来源名称。")
		}
		// A source made only of manually added nodes is represented by those
		// nodes; offering the source itself duplicates the same choice.
		if entries, err := s.workspace.workspace.SourceEntries(ctx, id, false); err == nil && len(entries) > 0 {
			manual := true
			for _, entry := range entries {
				raw, err := s.workspace.workspace.ReadSourceInput(ctx, entry.ID)
				if err != nil {
					manual = false
					break
				}
				var stored struct{ Manual bool }
				err = json.Unmarshal(raw, &stored)
				clear(raw)
				if err != nil || !stored.Manual {
					manual = false
					break
				}
			}
			manualSources[id] = manual
		}
		raw, err := s.workspace.workspace.ReadSourceGraph(ctx, id)
		if err != nil {
			return problem[GroupCandidates]("RESOURCE_READ_FAILED", "无法读取节点名称。")
		}
		if len(raw) > 0 {
			var rec source.Reconciliation
			unmarshalErr := json.Unmarshal(raw, &rec)
			clear(raw)
			if unmarshalErr != nil {
				return problem[GroupCandidates]("RESOURCE_READ_FAILED", "无法解析节点名称。")
			}
			for _, node := range rec.State.Nodes {
				if !node.Present {
					continue
				}
				name := ""
				for _, candidate := range node.Names {
					if candidate != "" {
						name = candidate
						break
					}
				}
				if name == "" {
					name = "未命名节点"
				}
				nodeNames[node.ID] = name
			}
		}
	}
	items := []GroupCandidate{
		{Ref: resources.Ref{Kind: "builtin", ID: "DIRECT"}, Name: "DIRECT"},
		{Ref: resources.Ref{Kind: "builtin", ID: "REJECT"}, Name: "REJECT"},
	}
	for id, identity := range graph.Identities {
		if identity.Missing {
			continue
		}
		var kind, name string
		switch identity.Kind {
		case "proxy_node":
			kind = "node"
			nodeName := nodeNames[id]
			if nodeName == "" {
				nodeName = "未命名节点"
			}
			if srcName := sourceNames[identity.Owner]; srcName != "" && srcName != nodeName && !manualSources[identity.Owner] {
				name = srcName + " / " + nodeName
			} else {
				name = nodeName
			}
		case "source":
			if manualSources[id] {
				continue
			}
			kind, name = "source", sourceNames[id]
		case "proxy_group":
			if identity.Owner != "" && identity.Owner != request.Owner {
				continue
			}
			kind, name = "group", graph.Groups[id].Name
		default:
			continue
		}
		items = append(items, GroupCandidate{Ref: resources.Ref{Kind: kind, ID: id}, Name: name})
	}
	slices.SortFunc(items, func(a, b GroupCandidate) int {
		if order := cmp.Compare(a.Ref.Kind, b.Ref.Kind); order != 0 {
			return order
		}
		if order := cmp.Compare(a.Name, b.Name); order != 0 {
			return order
		}
		return cmp.Compare(a.Ref.ID, b.Ref.ID)
	})
	return success(GroupCandidates{Items: items})
}

func (s *ResourcesService) getGroup(ctx context.Context, request GroupRequest) Result[GroupView] {
	if !validUUID(request.ID) {
		return problem[GroupView]("INVALID_INPUT", "代理组标识无效。")
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problem[GroupView]("RESOURCE_READ_FAILED", "无法读取代理组。")
	}
	group, found := graph.Groups[request.ID]
	if !found {
		return problem[GroupView]("NOT_FOUND", "找不到代理组。")
	}
	scope := graph.Expand([]resources.Ref{{Kind: "group", ID: group.ID}})
	if scope.Limited {
		return problem[GroupView](resources.ExpansionLimit, "代理组展开超出工作量上限。")
	}
	return success(GroupView{Group: group, Missing: scope.Missing, Empty: scope.Empty})
}

func (s *ResourcesService) CreateGroup(ctx context.Context, draft GroupDraft) Result[resources.Group] {
	if draft.ID != "" || draft.ExpectedRevision != "" {
		return problem[resources.Group]("INVALID_INPUT", "新代理组无需提供标识或版本。")
	}
	return s.saveGroup(ctx, draft, true)
}

func (s *ResourcesService) UpdateGroup(ctx context.Context, draft GroupDraft) Result[resources.Group] {
	if !validUUID(draft.ID) {
		return problem[resources.Group]("INVALID_INPUT", "代理组标识无效。")
	}
	return s.saveGroup(ctx, draft, false)
}

func (s *ResourcesService) saveGroup(ctx context.Context, draft GroupDraft, create bool) Result[resources.Group] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problem[resources.Group]("RESOURCE_READ_FAILED", "无法读取代理资源。")
	}
	group := resources.Group{ID: draft.ID, Owner: draft.Owner, Name: draft.Name, Mode: draft.Mode, Members: draft.Members, Selected: draft.Selected}
	var previous *resources.Group
	if create {
		id, err := uuid.NewRandom()
		if err != nil {
			return problem[resources.Group]("INTERNAL_ERROR", "无法创建代理组标识。")
		}
		group.ID = id.String()
	} else {
		current, found := graph.Groups[group.ID]
		if !found {
			return problem[resources.Group]("NOT_FOUND", "找不到代理组。")
		}
		if current.Revision != draft.ExpectedRevision {
			return groupConflict(current.Revision)
		}
		if group.Owner != current.Owner {
			return problem[resources.Group]("OWNERSHIP_VIOLATION", "请通过公共化操作更改所属关系。")
		}
		previous = &current
	}
	return s.persistGroup(ctx, graph, group, previous, create)
}

func (s *ResourcesService) CopyGroup(ctx context.Context, request GroupEdit) Result[resources.Group] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problem[resources.Group]("RESOURCE_READ_FAILED", "无法读取代理组。")
	}
	group, found := graph.Groups[request.ID]
	if !found {
		return problem[resources.Group]("NOT_FOUND", "找不到代理组。")
	}
	if group.Revision != request.ExpectedRevision {
		return groupConflict(group.Revision)
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return problem[resources.Group]("INTERNAL_ERROR", "无法创建副本标识。")
	}
	group.ID, group.Owner, group.Name = id.String(), request.Owner, request.Name
	return s.persistGroup(ctx, graph, group, nil, true)
}

func (s *ResourcesService) PreviewDeleteGroup(ctx context.Context, request GroupEdit) Result[GroupImpact] {
	return s.previewGroup(ctx, request, "delete")
}

func (s *ResourcesService) PreviewPublicizeGroup(ctx context.Context, request GroupEdit) Result[GroupImpact] {
	return s.previewGroup(ctx, request, "publicize")
}

func (s *ResourcesService) previewGroup(ctx context.Context, request GroupEdit, action string) Result[GroupImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problem[GroupImpact]("RESOURCE_READ_FAILED", "无法读取代理资源。")
	}
	group, found := graph.Groups[request.ID]
	if !found {
		return problem[GroupImpact]("NOT_FOUND", "找不到代理组。")
	}
	if group.Revision != request.ExpectedRevision {
		return problem[GroupImpact]("REVISION_CONFLICT", "代理组已更改，请重新读取。")
	}
	if action == "publicize" {
		if group.Owner == "" {
			return problem[GroupImpact]("INVALID_INPUT", "请选择私有代理组。")
		}
		current := group
		group.Owner = ""
		if issue := graph.Validate(group, &current); issue != nil {
			return problem[GroupImpact](issue.Code, "代理组的引用当前无法公共化。")
		}
	}
	dependents, err := s.workspace.deletionImpact(ctx, group.ID)
	if err != nil {
		return problem[GroupImpact]("RESOURCE_READ_FAILED", "无法读取配置引用。")
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problem[GroupImpact]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return problem[GroupImpact]("INTERNAL_ERROR", "无法生成确认凭据。")
	}
	token := hex.EncodeToString(random[:])
	s.pending = &groupConfirmation{group: group, action: action, token: token, seq: settings.Revision, expires: time.Now().Add(5 * time.Minute)}
	return success(GroupImpact{Token: token, Dependents: dependencyIDs(dependents.Dependents)})
}

func (s *ResourcesService) DeleteGroup(ctx context.Context, confirm GroupConfirmation) Result[string] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.confirmGroup(ctx, confirm, "delete")
	if pending == nil {
		return problem[string]("STALE_CONFIRMATION", "请重新预览删除影响。")
	}
	seq, err := s.workspace.workspace.DeleteGroup(ctx, pending.group.ID, pending.seq)
	if err != nil {
		return problem[string]("RESOURCE_SAVE_FAILED", "无法删除代理组。")
	}
	emitGroupDefinition(pending.group.ID, seq)
	return success(seq)
}

func (s *ResourcesService) PublicizeGroup(ctx context.Context, confirm GroupConfirmation) Result[resources.Group] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.confirmGroup(ctx, confirm, "publicize")
	if pending == nil {
		return problem[resources.Group]("STALE_CONFIRMATION", "请重新预览公共化。")
	}
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problem[resources.Group]("RESOURCE_READ_FAILED", "无法读取代理资源。")
	}
	current := graph.Groups[pending.group.ID]
	return s.persistGroup(ctx, graph, pending.group, &current, false)
}

func (s *ResourcesService) confirmGroup(ctx context.Context, confirm GroupConfirmation, action string) *groupConfirmation {
	pending := s.pending
	if pending == nil || pending.action != action || pending.token != confirm.Token {
		return nil
	}
	s.pending = nil
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil || settings.Revision != pending.seq || !time.Now().Before(pending.expires) {
		return nil
	}
	return pending
}

func (s *ResourcesService) persistGroup(ctx context.Context, graph resources.GroupGraph, group resources.Group, prior *resources.Group, create bool) Result[resources.Group] {
	if issue := graph.Validate(group, prior); issue != nil {
		return problem[resources.Group](issue.Code, "请检查代理组的成员、选择方式与所属关系。")
	}
	result, err := s.workspace.workspace.SaveGroup(ctx, group, create)
	if err != nil {
		return problem[resources.Group]("RESOURCE_SAVE_FAILED", "无法保存代理组。")
	}
	emitGroupDefinition(result.ID, result.Revision)
	return success(result)
}

func groupConflict(revision string) Result[resources.Group] {
	result := problem[resources.Group]("REVISION_CONFLICT", "代理组已更改，请重新读取。")
	result.Error.CurrentRevision = revision
	return result
}

func emitGroupDefinition(id, seq string) {
	emitResourceDefinition("proxy_group", id, seq)
}

func emitResourceDefinition(kind, id, seq string) {
	if app := application.Get(); app != nil {
		app.Event.Emit("definition.changed", ChangeEvent{Type: "definition.changed", Seq: seq, SubjectKind: kind, SubjectID: id, Revision: seq})
	}
}

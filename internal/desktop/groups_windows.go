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
	"relayloom/locales"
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
	workspace    *WorkspaceService
	pending      *groupConfirmation
	ruleFiles    FileHandles
	pendingRule  *ruleConfirmation
	pendingBatch *batchRuleConfirmation
}

func NewResourcesService(workspace *WorkspaceService) *ResourcesService {
	return &ResourcesService{workspace: workspace}
}

func (s *ResourcesService) ListGroups(ctx context.Context) Result[GroupList] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problemKey[GroupList]("RESOURCE_READ_FAILED", "err.groups.resourceReadFailed", nil)
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[GroupList]("WORKSPACE_UNAVAILABLE", "err.groups.workspaceUnavailable", nil)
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
		return problemKey[GroupCandidates]("RESOURCE_READ_FAILED", "err.groups.resourceReadFailed2", nil)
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
			return problemKey[GroupCandidates]("RESOURCE_READ_FAILED", "err.groups.resourceReadFailed3", nil)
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
			return problemKey[GroupCandidates]("RESOURCE_READ_FAILED", "err.groups.resourceReadFailed4", nil)
		}
		if len(raw) > 0 {
			var rec source.Reconciliation
			unmarshalErr := json.Unmarshal(raw, &rec)
			clear(raw)
			if unmarshalErr != nil {
				return problemKey[GroupCandidates]("RESOURCE_READ_FAILED", "err.groups.resourceReadFailed5", nil)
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
					name = locales.T("name.untitledNode", nil)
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
				nodeName = locales.T("name.untitledNode", nil)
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
		return problemKey[GroupView]("INVALID_INPUT", "err.groups.invalidInput", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problemKey[GroupView]("RESOURCE_READ_FAILED", "err.groups.resourceReadFailed6", nil)
	}
	group, found := graph.Groups[request.ID]
	if !found {
		return problemKey[GroupView]("NOT_FOUND", "err.groups.notFound", nil)
	}
	scope := graph.Expand([]resources.Ref{{Kind: "group", ID: group.ID}})
	if scope.Limited {
		return problemKey[GroupView](resources.ExpansionLimit, "err.groups.expansionLimit", nil)
	}
	return success(GroupView{Group: group, Missing: scope.Missing, Empty: scope.Empty})
}

func (s *ResourcesService) CreateGroup(ctx context.Context, draft GroupDraft) Result[resources.Group] {
	if draft.ID != "" || draft.ExpectedRevision != "" {
		return problemKey[resources.Group]("INVALID_INPUT", "err.groups.invalidInput2", nil)
	}
	return s.saveGroup(ctx, draft, true)
}

func (s *ResourcesService) UpdateGroup(ctx context.Context, draft GroupDraft) Result[resources.Group] {
	if !validUUID(draft.ID) {
		return problemKey[resources.Group]("INVALID_INPUT", "err.groups.invalidInput3", nil)
	}
	return s.saveGroup(ctx, draft, false)
}

func (s *ResourcesService) saveGroup(ctx context.Context, draft GroupDraft, create bool) Result[resources.Group] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problemKey[resources.Group]("RESOURCE_READ_FAILED", "err.groups.resourceReadFailed7", nil)
	}
	group := resources.Group{ID: draft.ID, Owner: draft.Owner, Name: draft.Name, Mode: draft.Mode, Members: draft.Members, Selected: draft.Selected}
	var previous *resources.Group
	if create {
		id, err := uuid.NewRandom()
		if err != nil {
			return problemKey[resources.Group]("INTERNAL_ERROR", "err.groups.internalError", nil)
		}
		group.ID = id.String()
	} else {
		current, found := graph.Groups[group.ID]
		if !found {
			return problemKey[resources.Group]("NOT_FOUND", "err.groups.notFound2", nil)
		}
		if current.Revision != draft.ExpectedRevision {
			return groupConflict(current.Revision)
		}
		if group.Owner != current.Owner {
			return problemKey[resources.Group]("OWNERSHIP_VIOLATION", "err.groups.ownershipViolation", nil)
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
		return problemKey[resources.Group]("RESOURCE_READ_FAILED", "err.groups.resourceReadFailed8", nil)
	}
	group, found := graph.Groups[request.ID]
	if !found {
		return problemKey[resources.Group]("NOT_FOUND", "err.groups.notFound3", nil)
	}
	if group.Revision != request.ExpectedRevision {
		return groupConflict(group.Revision)
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return problemKey[resources.Group]("INTERNAL_ERROR", "err.groups.internalError2", nil)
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
		return problemKey[GroupImpact]("RESOURCE_READ_FAILED", "err.groups.resourceReadFailed9", nil)
	}
	group, found := graph.Groups[request.ID]
	if !found {
		return problemKey[GroupImpact]("NOT_FOUND", "err.groups.notFound4", nil)
	}
	if group.Revision != request.ExpectedRevision {
		return problemKey[GroupImpact]("REVISION_CONFLICT", "err.groups.revisionConflict", nil)
	}
	if action == "publicize" {
		if group.Owner == "" {
			return problemKey[GroupImpact]("INVALID_INPUT", "err.groups.invalidInput4", nil)
		}
		current := group
		group.Owner = ""
		if issue := graph.Validate(group, &current); issue != nil {
			return problemKey[GroupImpact](issue.Code, "err.groups.publicizeBlocked", nil)
		}
	}
	dependents, err := s.workspace.deletionImpact(ctx, group.ID)
	if err != nil {
		return problemKey[GroupImpact]("RESOURCE_READ_FAILED", "err.groups.resourceReadFailed10", nil)
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[GroupImpact]("WORKSPACE_UNAVAILABLE", "err.groups.workspaceUnavailable2", nil)
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return problemKey[GroupImpact]("INTERNAL_ERROR", "err.groups.internalError3", nil)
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
		return problemKey[string]("STALE_CONFIRMATION", "err.groups.staleConfirmation", nil)
	}
	seq, err := s.workspace.workspace.DeleteGroup(ctx, pending.group.ID, pending.seq)
	if err != nil {
		return problemKey[string]("RESOURCE_SAVE_FAILED", "err.groups.resourceSaveFailed", nil)
	}
	emitGroupDefinition(pending.group.ID, seq)
	return success(seq)
}

func (s *ResourcesService) PublicizeGroup(ctx context.Context, confirm GroupConfirmation) Result[resources.Group] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.confirmGroup(ctx, confirm, "publicize")
	if pending == nil {
		return problemKey[resources.Group]("STALE_CONFIRMATION", "err.groups.staleConfirmation2", nil)
	}
	graph, err := s.workspace.workspace.GroupGraph(ctx)
	if err != nil {
		return problemKey[resources.Group]("RESOURCE_READ_FAILED", "err.groups.resourceReadFailed11", nil)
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
		return problemKey[resources.Group](issue.Code, "err.groups.invalidMembers", nil)
	}
	result, err := s.workspace.workspace.SaveGroup(ctx, group, create)
	if err != nil {
		return problemKey[resources.Group]("RESOURCE_SAVE_FAILED", "err.groups.resourceSaveFailed2", nil)
	}
	emitGroupDefinition(result.ID, result.Revision)
	return success(result)
}

func groupConflict(revision string) Result[resources.Group] {
	result := problemKey[resources.Group]("REVISION_CONFLICT", "err.groups.revisionConflict2", nil)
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

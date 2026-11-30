package desktop

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
	"relayloom/internal/domain/resources"
)

type RuleNodeDraft struct {
	ID               string                `json:"id,omitempty"`
	Name             string                `json:"name"`
	SourceKind       string                `json:"sourceKind"`
	Atoms            []resources.RuleAtom  `json:"atoms,omitempty"`
	Remote           *resources.RemoteRule `json:"remote,omitempty"`
	InputHandle      string                `json:"inputHandle,omitempty"`
	ExpectedRevision string                `json:"expectedRevision,omitempty"`
}

type RuleSetDraft struct {
	ID               string          `json:"id,omitempty"`
	Name             string          `json:"name"`
	Owner            string          `json:"owner,omitempty"`
	Members          []resources.Ref `json:"members"`
	ExpectedRevision string          `json:"expectedRevision,omitempty"`
}

type RuleNodeSummary struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	SourceKind string `json:"sourceKind"`
	Revision   string `json:"revision"`
	MatchKind  string `json:"matchKind,omitempty"`
	Format     string `json:"format,omitempty"`
}

type RuleLibrary struct {
	Nodes []RuleNodeSummary   `json:"nodes"`
	Sets  []resources.RuleSet `json:"sets"`
}

type RuleNodeView struct {
	Summary RuleNodeSummary      `json:"summary"`
	Atoms   []resources.RuleAtom `json:"atoms"`
}

func (s *ResourcesService) GetRuleNode(ctx context.Context, request RuleImpactRequest) Result[RuleNodeView] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problem[RuleNodeView]("RESOURCE_READ_FAILED", "无法读取规则库。")
	}
	node, exists := graph.Nodes[request.ID]
	if !exists {
		return problem[RuleNodeView]("NOT_FOUND", "找不到规则资源。")
	}
	return success(RuleNodeView{Summary: summarizeRule(node), Atoms: node.Atoms})
}

type RuleCopyRequest struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Owner            string `json:"owner,omitempty"`
	ExpectedRevision string `json:"expectedRevision"`
}

type RuleImpactRequest struct {
	ID               string `json:"id"`
	ExpectedRevision string `json:"expectedRevision"`
}

type ruleConfirmation struct {
	id, kind, action, token string
	seq                     int64
	expires                 time.Time
}

func (s *ResourcesService) ListRules(ctx context.Context) Result[RuleLibrary] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problem[RuleLibrary]("RESOURCE_READ_FAILED", "无法读取规则库。")
	}
	result := RuleLibrary{Nodes: make([]RuleNodeSummary, 0, len(graph.Nodes)), Sets: make([]resources.RuleSet, 0, len(graph.Sets))}
	for _, node := range graph.Nodes {
		result.Nodes = append(result.Nodes, summarizeRule(node))
	}
	for _, set := range graph.Sets {
		result.Sets = append(result.Sets, set)
	}
	slices.SortFunc(result.Nodes, func(a, b RuleNodeSummary) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(result.Sets, func(a, b resources.RuleSet) int { return cmp.Compare(a.ID, b.ID) })
	return success(result)
}

func (s *ResourcesService) PickRuleFile() Result[PickedImportFile] {
	path, err := application.Get().Dialog.OpenFile().CanChooseFiles(true).CanChooseDirectories(false).
		AddFilter("规则文本", "*.txt;*.list").PromptForSingleSelection()
	if err != nil {
		return problem[PickedImportFile]("FILE_DIALOG_FAILED", "无法选择规则文件。")
	}
	if path == "" {
		return success(PickedImportFile{Cancelled: true})
	}
	handle, err := s.ruleFiles.AddSelection(path, "rule-import")
	if err != nil {
		return problem[PickedImportFile]("FILE_INPUT_INVALID", "无法读取规则文件。")
	}
	return success(PickedImportFile{Handle: handle})
}

func (s *ResourcesService) SaveRuleNode(ctx context.Context, draft RuleNodeDraft) Result[RuleNodeSummary] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problem[RuleNodeSummary]("RESOURCE_READ_FAILED", "无法读取规则库。")
	}
	node := resources.RuleNode{ID: draft.ID, Name: strings.TrimSpace(draft.Name), SourceKind: draft.SourceKind, Atoms: draft.Atoms, Remote: draft.Remote}
	if draft.ID != "" {
		current, found := graph.Nodes[draft.ID]
		if !found || current.Revision != draft.ExpectedRevision {
			return problem[RuleNodeSummary]("REVISION_CONFLICT", "规则已更改，请重新读取。")
		}
		if node.SourceKind == "remote" && node.Remote == nil && current.SourceKind == "remote" {
			node.Remote = current.Remote
		}
		// A preset that no longer matches its audited atoms is still a normal
		// rule the user may keep: convert it in place so existing rule sets
		// and policies keep pointing at the same ID.
		if current.SourceKind == "preset" && node.SourceKind == "preset" && !resources.IsAuditedPresetAtoms(node.Atoms) {
			node.SourceKind = "manual"
			node.License = ""
		}
	} else if draft.ExpectedRevision != "" {
		return problem[RuleNodeSummary]("INVALID_INPUT", "新规则无需提供版本。")
	}
	if draft.InputHandle != "" {
		if node.SourceKind != "file" || len(draft.Atoms) != 0 {
			return problem[RuleNodeSummary]("INVALID_INPUT", "请选择一种规则输入。")
		}
		contents, err := s.ruleFiles.Consume(draft.InputHandle, "rule-import")
		if err != nil {
			return problem[RuleNodeSummary]("FILE_HANDLE_INVALID", "请重新选择规则文件。")
		}
		defer clear(contents)
		node.Atoms, err = resources.ParseRuleFile(string(contents))
		if err != nil {
			return problem[RuleNodeSummary]("INVALID_RULE_ATOM", err.Error())
		}
	}
	return s.persistRuleNode(ctx, node)
}

func (s *ResourcesService) CopyRuleNode(ctx context.Context, request RuleCopyRequest) Result[RuleNodeSummary] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problem[RuleNodeSummary]("RESOURCE_READ_FAILED", "无法读取规则库。")
	}
	node, found := graph.Nodes[request.ID]
	if !found || node.Revision != request.ExpectedRevision {
		return problem[RuleNodeSummary]("REVISION_CONFLICT", "规则已更改，请重新读取。")
	}
	node.ID, node.Name = "", request.Name
	return s.persistRuleNode(ctx, node)
}

func (s *ResourcesService) persistRuleNode(ctx context.Context, node resources.RuleNode) Result[RuleNodeSummary] {
	if node.SourceKind == "preset" && resources.IsAuditedPresetAtoms(node.Atoms) {
		node.License = resources.AuditedPresetLicense
	}
	if code := resources.ValidateRuleNode(node); code != "" {
		return problem[RuleNodeSummary](code, "请检查规则内容、格式或使用许可。")
	}
	create := node.ID == ""
	if create {
		id, err := uuid.NewRandom()
		if err != nil {
			return problem[RuleNodeSummary]("INTERNAL_ERROR", "无法创建规则标识。")
		}
		node.ID = id.String()
	}
	saved, err := s.workspace.workspace.SaveRuleNode(ctx, node, create)
	if err != nil {
		return problem[RuleNodeSummary]("RESOURCE_SAVE_FAILED", "无法保存规则。")
	}
	emitResourceDefinition("rule_node", saved.ID, saved.Revision)
	return success(summarizeRule(saved))
}

func summarizeRule(node resources.RuleNode) RuleNodeSummary {
	result := RuleNodeSummary{ID: node.ID, Name: node.Name, SourceKind: node.SourceKind, Revision: node.Revision}
	if node.Remote != nil {
		result.MatchKind, result.Format = node.Remote.MatchKind, node.Remote.Format
	}
	return result
}

func (s *ResourcesService) SaveRuleSet(ctx context.Context, draft RuleSetDraft) Result[resources.RuleSet] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problem[resources.RuleSet]("RESOURCE_READ_FAILED", "无法读取规则库。")
	}
	set := resources.RuleSet{ID: draft.ID, Name: draft.Name, Owner: draft.Owner, Members: draft.Members}
	var prior *resources.RuleSet
	if draft.ID != "" {
		current, found := graph.Sets[draft.ID]
		if !found || current.Revision != draft.ExpectedRevision {
			return problem[resources.RuleSet]("REVISION_CONFLICT", "规则集已更改，请重新读取。")
		}
		if current.Owner != draft.Owner {
			return problem[resources.RuleSet]("OWNERSHIP_VIOLATION", "请使用规则集公共化操作。")
		}
		prior = &current
	}
	return s.persistRuleSet(ctx, graph, set, prior)
}

func (s *ResourcesService) CopyRuleSet(ctx context.Context, request RuleCopyRequest) Result[resources.RuleSet] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problem[resources.RuleSet]("RESOURCE_READ_FAILED", "无法读取规则库。")
	}
	set, found := graph.Sets[request.ID]
	if !found || set.Revision != request.ExpectedRevision {
		return problem[resources.RuleSet]("REVISION_CONFLICT", "规则集已更改，请重新读取。")
	}
	set.ID, set.Owner, set.Name = "", request.Owner, request.Name
	return s.persistRuleSet(ctx, graph, set, nil)
}

func (s *ResourcesService) persistRuleSet(ctx context.Context, graph resources.RuleGraph, set resources.RuleSet, prior *resources.RuleSet) Result[resources.RuleSet] {
	create := set.ID == ""
	if create {
		id, err := uuid.NewRandom()
		if err != nil {
			return problem[resources.RuleSet]("INTERNAL_ERROR", "无法创建规则集标识。")
		}
		set.ID = id.String()
	}
	if code := graph.ValidateSet(set, prior); code != "" {
		return problem[resources.RuleSet](code, "请检查规则集成员及所属关系。")
	}
	saved, err := s.workspace.workspace.SaveRuleSet(ctx, set, create)
	if err != nil {
		return problem[resources.RuleSet]("RESOURCE_SAVE_FAILED", "无法保存规则集。")
	}
	emitResourceDefinition("rule_set", saved.ID, saved.Revision)
	return success(saved)
}

func (s *ResourcesService) PreviewDeleteRule(ctx context.Context, request RuleImpactRequest) Result[GroupImpact] {
	return s.previewRule(ctx, request, "delete")
}

func (s *ResourcesService) PreviewPublicizeRuleSet(ctx context.Context, request RuleImpactRequest) Result[GroupImpact] {
	return s.previewRule(ctx, request, "publicize")
}

func (s *ResourcesService) previewRule(ctx context.Context, request RuleImpactRequest, action string) Result[GroupImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problem[GroupImpact]("RESOURCE_READ_FAILED", "无法读取规则库。")
	}
	set, isSet := graph.Sets[request.ID]
	node, isNode := graph.Nodes[request.ID]
	if !isSet && !isNode {
		return problem[GroupImpact]("NOT_FOUND", "找不到规则资源。")
	}
	kind, revision := "rule_node", node.Revision
	if isSet {
		kind, revision = "rule_set", set.Revision
	}
	if revision != request.ExpectedRevision {
		return problem[GroupImpact]("REVISION_CONFLICT", "规则资源已变更。")
	}
	if action == "publicize" {
		if !isSet || set.Owner == "" {
			return problem[GroupImpact]("INVALID_INPUT", "请选择私有规则集。")
		}
		public := set
		public.Owner = ""
		if code := graph.ValidateSet(public, &set); code != "" {
			return problem[GroupImpact](code, "规则集的引用无法公共化。")
		}
	}
	impact, err := s.workspace.deletionImpact(ctx, request.ID)
	if err != nil {
		return problem[GroupImpact]("RESOURCE_READ_FAILED", "无法读取规则引用。")
	}
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problem[GroupImpact]("WORKSPACE_UNAVAILABLE", "无法读取工作区版本。")
	}
	token, err := uuid.NewRandom()
	if err != nil {
		return problem[GroupImpact]("INTERNAL_ERROR", "无法生成确认凭据。")
	}
	s.pendingRule = &ruleConfirmation{id: request.ID, kind: kind, action: action, token: token.String(), seq: settings.Revision, expires: time.Now().Add(5 * time.Minute)}
	return success(GroupImpact{Token: token.String(), Dependents: dependencyIDs(impact.Dependents)})
}

func (s *ResourcesService) DeleteRule(ctx context.Context, confirmation GroupConfirmation) Result[string] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.confirmRule(ctx, confirmation.Token, "delete")
	if pending == nil {
		return problem[string]("STALE_CONFIRMATION", "请重新预览删除影响。")
	}
	seq, err := s.workspace.workspace.DeleteRule(ctx, pending.id, pending.seq)
	if err != nil {
		return problem[string]("RESOURCE_SAVE_FAILED", "无法删除规则资源。")
	}
	emitResourceDefinition(pending.kind, pending.id, seq)
	return success(seq)
}

func (s *ResourcesService) PublicizeRuleSet(ctx context.Context, confirmation GroupConfirmation) Result[resources.RuleSet] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	pending := s.confirmRule(ctx, confirmation.Token, "publicize")
	if pending == nil {
		return problem[resources.RuleSet]("STALE_CONFIRMATION", "请重新预览公共化。")
	}
	graph, err := s.workspace.workspace.RuleGraph(ctx)
	if err != nil {
		return problem[resources.RuleSet]("RESOURCE_READ_FAILED", "无法读取规则库。")
	}
	current := graph.Sets[pending.id]
	public := current
	public.Owner = ""
	return s.persistRuleSet(ctx, graph, public, &current)
}

func (s *ResourcesService) confirmRule(ctx context.Context, token, action string) *ruleConfirmation {
	pending := s.pendingRule
	if pending == nil || pending.token != token || pending.action != action {
		return nil
	}
	s.pendingRule = nil
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil || settings.Revision != pending.seq || !time.Now().Before(pending.expires) {
		return nil
	}
	return pending
}

const presetSeedMarker = ".presets-seeded-v1"

// SeedDefaultPresetsIfNeeded installs the audited default rule packs once per
// workspace. It must stay out of sqlite.OpenWorkspace: unit tests rely on a
// freshly opened workspace being empty. The marker file makes the seed
// idempotent and, deliberately, keeps deleted presets deleted.
func SeedDefaultPresetsIfNeeded(ctx context.Context, service *ResourcesService, workspaceDir string) error {
	if workspaceDir == "" {
		return nil
	}
	marker := filepath.Join(workspaceDir, presetSeedMarker)
	if _, err := os.Stat(marker); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	service.workspace.mu.Lock()
	defer service.workspace.mu.Unlock()
	for _, pack := range resources.BuiltinPresetPacks() {
		graph, err := service.workspace.workspace.RuleGraph(ctx)
		if err != nil {
			return err
		}
		nodeID := ""
		for id, node := range graph.Nodes {
			if node.Name == pack.Name {
				nodeID = id
				break
			}
		}
		if nodeID == "" {
			id, err := uuid.NewRandom()
			if err != nil {
				return err
			}
			node := resources.RuleNode{
				ID:         id.String(),
				Name:       pack.Name,
				SourceKind: "preset",
				Atoms:      pack.Atoms,
				License:    resources.AuditedPresetLicense,
			}
			saved, err := service.workspace.workspace.SaveRuleNode(ctx, node, true)
			if err != nil {
				return err
			}
			nodeID = saved.ID
			if graph, err = service.workspace.workspace.RuleGraph(ctx); err != nil {
				return err
			}
		}
		for _, set := range graph.Sets {
			if set.Owner == "" && set.Name == pack.Name {
				nodeID = ""
				break
			}
		}
		if nodeID == "" {
			continue
		}
		id, err := uuid.NewRandom()
		if err != nil {
			return err
		}
		set := resources.RuleSet{
			ID:      id.String(),
			Name:    pack.Name,
			Members: []resources.Ref{{Kind: "rule_node", ID: nodeID}},
		}
		if code := graph.ValidateSet(set, nil); code != "" {
			return fmt.Errorf("preset rule set %q rejected: %s", pack.Name, code)
		}
		if _, err := service.workspace.workspace.SaveRuleSet(ctx, set, true); err != nil {
			return err
		}
	}
	return os.WriteFile(marker, []byte("v1\n"), 0o600)
}

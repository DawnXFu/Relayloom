package desktop

import (
	"context"
	"slices"

	"relayloom/internal/application/configurations"
	"relayloom/internal/domain/resources"
)

type ConfigurationTreeRequest struct {
	ConfigID string          `json:"configId"`
	Path     []resources.Ref `json:"path,omitempty"`
}

type ConfigurationTree struct {
	Revision         string                    `json:"revision"`
	Sources          []ConfigurationTreeSource `json:"sources"`
	Members          []resources.MemberEdge    `json:"members"`
	RoutingPolicyRef string                    `json:"routingPolicyRef,omitempty"`
	RoutingMode      string                    `json:"routingMode,omitempty"`
	LocalRouting     []resources.RoutingRule   `json:"localRouting,omitempty"`
	DnsPolicyRef     string                    `json:"dnsPolicyRef,omitempty"`
	DNSMode          string                    `json:"dnsMode,omitempty"`
	LocalDNS         *resources.DNSDefinition  `json:"localDns,omitempty"`
	Remote           bool                      `json:"remote"`
	HasOrigin        bool                      `json:"hasOrigin"`
	ManagedGroups    []string                  `json:"managedGroups"`
	ManagedRuleSets  []string                  `json:"managedRuleSets"`
	Suppressed       []resources.Ref           `json:"suppressed"`
	SuppressedLabels map[string]string         `json:"suppressedLabels,omitempty"`
	Restorable       []resources.Ref           `json:"restorable"`
}

type ConfigurationTreeSource struct {
	ID      string                  `json:"id"`
	Name    string                  `json:"name"`
	Remote  bool                    `json:"remote"`
	Managed bool                    `json:"managed"`
	Missing bool                    `json:"missing"`
	Nodes   []ConfigurationTreeNode `json:"nodes"`
}

type ConfigurationTreeNode struct {
	ID           string `json:"id"`
	DefinitionID string `json:"definitionId"`
	Name         string `json:"name"`
	Managed      bool   `json:"managed"`
	Missing      bool   `json:"missing"`
}

func (s *ConfigService) GetConfigurationTree(ctx context.Context, request ConfigurationTreeRequest) Result[ConfigurationTree] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	config, err := s.configuration(ctx, request.ConfigID)
	if err != nil {
		return problemKey[ConfigurationTree]("RESOURCE_READ_FAILED", "err.configurations.configReadFailed", nil)
	}
	if config == nil {
		return problemKey[ConfigurationTree]("NOT_FOUND", "err.configurations.notFound", nil)
	}
	snapshot := config.Snapshot
	if snapshot == nil || (len(request.Path) > 0 && !validConfigurationPath(config, request.Path)) {
		return configurationConflict[ConfigurationTree]("OBJECT_OUT_OF_SCOPE", config.Revision)
	}
	tree := ConfigurationTree{
		Revision:         config.Revision,
		HasOrigin:        snapshot.Origin != nil,
		Remote:           snapshot.Origin != nil && snapshot.Origin.URL != "",
		RoutingPolicyRef: config.RoutingPolicyRef,
		DnsPolicyRef:     config.DnsPolicyRef,
		Sources:          []ConfigurationTreeSource{},
		Members:          slices.Clone(snapshot.Edges),
	}
	if problem := s.bindPolicies(ctx, config, &tree); problem != nil {
		return Result[ConfigurationTree]{Error: problem}
	}
	tree.applySnapshot(snapshot)
	if len(request.Path) > 0 {
		scopeConfigurationTree(&tree, request.Path[len(request.Path)-1])
	}
	return success(tree)
}

// bindPolicies fills the routing and DNS view from the referenced policies. A
// missing policy leaves the view empty; the missing-reference diagnostic covers
// that case.
func (s *ConfigService) bindPolicies(ctx context.Context, config *resources.Configuration, tree *ConfigurationTree) *Problem {
	if config.RoutingPolicyRef != "" {
		policy, err := s.workspace.workspace.RoutingPolicy(ctx, config.RoutingPolicyRef)
		if err != nil && !notFoundError(err) {
			return problemKey[ConfigurationTree]("POLICY_READ_FAILED", "err.policy.readFailed", nil).Error
		}
		if err == nil {
			tree.RoutingMode = policy.Mode
			tree.LocalRouting = slices.Clone(policy.LocalRules)
		}
	}
	if config.DnsPolicyRef == "" {
		return nil
	}
	policy, err := s.workspace.workspace.DnsPolicy(ctx, config.DnsPolicyRef)
	if err != nil && !notFoundError(err) {
		return problemKey[ConfigurationTree]("POLICY_READ_FAILED", "err.policy.readFailed", nil).Error
	}
	if err == nil {
		tree.DNSMode = policy.Mode
		local := policy.LocalDNS
		tree.LocalDNS = &local
	}
	return nil
}

// suppress records a hidden object and the label that explains it.
func (tree *ConfigurationTree) suppress(ref resources.Ref, label string) {
	tree.Suppressed = append(tree.Suppressed, ref)
	if label == "" {
		return
	}
	if tree.SuppressedLabels == nil {
		tree.SuppressedLabels = make(map[string]string)
	}
	tree.SuppressedLabels[ref.Kind+"/"+ref.ID] = label
}

// restore records an object the user can bring back from the origin profile.
func (tree *ConfigurationTree) restore(ref resources.Ref) {
	tree.Restorable = append(tree.Restorable, ref)
}

// applySnapshot projects the reconciled snapshot onto the tree.
func (tree *ConfigurationTree) applySnapshot(snapshot *resources.ConfigurationSnapshot) {
	if tree.Members == nil {
		tree.Members = []resources.MemberEdge{}
	}
	for _, binding := range snapshot.Bindings {
		ref := resources.Ref{Kind: binding.Kind, ID: binding.LocalID}
		if binding.Suppressed {
			tree.suppress(ref, binding.UpstreamKey)
		}
		if tree.Remote && !binding.Managed && (binding.Kind == "group" || binding.Kind == "rule_set") {
			tree.restore(ref)
		}
		if binding.Managed && binding.Kind == "group" {
			tree.ManagedGroups = append(tree.ManagedGroups, binding.LocalID)
		}
		if binding.Managed && binding.Kind == "rule_set" {
			tree.ManagedRuleSets = append(tree.ManagedRuleSets, binding.LocalID)
		}
	}
	for _, item := range snapshot.Sources {
		tree.applySource(item)
	}
}

// applySource appends one owned source and the nodes the user can still see or
// bring back.
func (tree *ConfigurationTree) applySource(item resources.OwnedSource) {
	ref := resources.Ref{Kind: "source", ID: string(item.ID)}
	if item.Suppressed {
		tree.suppress(ref, item.Name)
		if item.UpstreamKey != "" && (item.URL != "" || tree.Remote) {
			tree.restore(ref)
		}
		return
	}
	entry := ConfigurationTreeSource{ID: string(item.ID), Name: item.Name, Remote: item.URL != "",
		Missing: item.Missing, Managed: item.Managed, Nodes: []ConfigurationTreeNode{}}
	if !item.Managed && item.UpstreamKey != "" && (item.URL != "" || tree.Remote) {
		tree.restore(ref)
	}
	for _, node := range item.Nodes {
		tree.applyNode(item, node, &entry)
	}
	tree.Sources = append(tree.Sources, entry)
}

// applyNode appends one node of a source, keeping suppressed nodes visible only
// through the suppression list.
func (tree *ConfigurationTree) applyNode(item resources.OwnedSource, node resources.OwnedNode, entry *ConfigurationTreeSource) {
	ref := resources.Ref{Kind: "node", ID: string(node.ID)}
	if node.Suppressed {
		tree.suppress(ref, node.Name)
		if item.URL != "" || (tree.Remote && item.UpstreamKey != "") {
			tree.restore(ref)
		}
		return
	}
	entry.Nodes = append(entry.Nodes, ConfigurationTreeNode{ID: string(node.ID), DefinitionID: node.DefinitionID,
		Name: node.Name, Missing: node.Missing, Managed: node.Managed})
	if !node.Managed && (item.URL != "" || (tree.Remote && item.UpstreamKey != "")) {
		tree.restore(ref)
	}
}

func scopeConfigurationTree(tree *ConfigurationTree, target resources.Ref) {
	switch target.Kind {
	case "source":
		tree.Members = []resources.MemberEdge{}
		tree.Sources = slices.DeleteFunc(tree.Sources, func(src ConfigurationTreeSource) bool {
			return src.ID != target.ID
		})
	case "node":
		tree.Members = []resources.MemberEdge{}
		var scoped []ConfigurationTreeSource
		for _, src := range tree.Sources {
			nodes := slices.DeleteFunc(src.Nodes, func(node ConfigurationTreeNode) bool {
				return node.ID != target.ID
			})
			if len(nodes) > 0 {
				src.Nodes = nodes
				scoped = append(scoped, src)
			}
		}
		if scoped == nil {
			scoped = []ConfigurationTreeSource{}
		}
		tree.Sources = scoped
	case "group":
		tree.Members = slices.DeleteFunc(tree.Members, func(edge resources.MemberEdge) bool {
			return edge.GroupID != target.ID
		})
		wantedSources := make(map[string]bool)
		wantedNodes := make(map[string]bool)
		for _, edge := range tree.Members {
			if edge.Target.Kind == "source" {
				wantedSources[edge.Target.ID] = true
			} else if edge.Target.Kind == "node" {
				wantedNodes[edge.Target.ID] = true
			}
		}
		var scoped []ConfigurationTreeSource
		for _, src := range tree.Sources {
			if wantedSources[src.ID] {
				scoped = append(scoped, src)
				continue
			}
			nodes := slices.DeleteFunc(src.Nodes, func(node ConfigurationTreeNode) bool {
				return !wantedNodes[node.ID]
			})
			if len(nodes) > 0 {
				src.Nodes = nodes
				scoped = append(scoped, src)
			}
		}
		if scoped == nil {
			scoped = []ConfigurationTreeSource{}
		}
		tree.Sources = scoped
	default:
		tree.Members = []resources.MemberEdge{}
		tree.Sources = []ConfigurationTreeSource{}
	}
}

func validConfigurationPath(config *resources.Configuration, path []resources.Ref) bool {
	catalog := config.Snapshot.Catalog()
	groups := make(map[string]resources.Group, len(config.Groups))
	for _, group := range config.Groups {
		groups[group.ID] = group
	}
	for i, item := range path {
		if !liveConfigurationRef(*config, item) {
			return false
		}
		if i == 0 {
			continue
		}
		parent := path[i-1]
		if parent.Kind == "source" && item.Kind == "node" && catalog.Identities[item.ID].Owner == parent.ID {
			continue
		}
		if parent.Kind == "group" && slices.Contains(groups[parent.ID].Members, item) {
			continue
		}
		return false
	}
	return true
}

type ConfigurationDeleteImpactRequest struct {
	ConfigID string        `json:"configId"`
	Resource resources.Ref `json:"resource"`
}

type ConfigurationDeleteImpact struct {
	Revision   string          `json:"revision"`
	Dependents []resources.Ref `json:"dependents"`
	TargetIDs  []string        `json:"targetIds"`
}

func (s *ConfigService) GetDeleteImpact(ctx context.Context, request ConfigurationDeleteImpactRequest) Result[ConfigurationDeleteImpact] {
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	config, err := s.configuration(ctx, request.ConfigID)
	if err != nil {
		return problemKey[ConfigurationDeleteImpact]("RESOURCE_READ_FAILED", "err.configurations.configReadFailed", nil)
	}
	if config == nil {
		return problemKey[ConfigurationDeleteImpact]("NOT_FOUND", "err.configurations.notFound", nil)
	}
	var rp *resources.RoutingPolicy
	if config.RoutingPolicyRef != "" {
		got, err := s.workspace.workspace.RoutingPolicy(ctx, config.RoutingPolicyRef)
		switch {
		case notFoundError(err):
			// Tombstoned/missing policy: no dependent rules to reconcile.
		case err != nil:
			return problemKey[ConfigurationDeleteImpact]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
		default:
			rp = &got
		}
	}
	var dp *resources.DnsPolicy
	if config.DnsPolicyRef != "" {
		got, err := s.workspace.workspace.DnsPolicy(ctx, config.DnsPolicyRef)
		switch {
		case notFoundError(err):
			// Tombstoned/missing policy: no dependent DNS matches.
		case err != nil:
			return problemKey[ConfigurationDeleteImpact]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
		default:
			dp = &got
		}
	}
	graph, err := configurations.WalkDeleteGraph(ctx, configurationPort{workspace: s.workspace.workspace}, *config, request.Resource, rp, dp)
	if err != nil {
		return problemKey[ConfigurationDeleteImpact]("POLICY_READ_FAILED", "err.policy.readFailed", nil)
	}
	if config.Snapshot == nil || !graph.InScope {
		return configurationConflict[ConfigurationDeleteImpact]("OBJECT_OUT_OF_SCOPE", config.Revision)
	}
	return success(ConfigurationDeleteImpact{Revision: config.Revision, Dependents: graph.Dependents, TargetIDs: graph.TargetIDs})
}

type ConfigurationDeleteRequest struct {
	ConfigID         string `json:"configId"`
	ExpectedRevision string `json:"expectedRevision"`
	Confirmed        bool   `json:"confirmed"`
}

func (s *ConfigService) DeleteConfiguration(ctx context.Context, request ConfigurationDeleteRequest) Result[string] {
	if !request.Confirmed || request.ExpectedRevision == "" {
		return problemKey[string]("CONFIRMATION_REQUIRED", "err.configurations.confirmationRequired", nil)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	current, issue := s.editableConfiguration(ctx, request.ConfigID, request.ExpectedRevision, false)
	if issue != nil {
		return Result[string]{Error: issue}
	}
	return s.deleteConfiguration(ctx, current.ID)
}

func (s *ConfigService) deleteConfiguration(ctx context.Context, id string) Result[string] {
	settings, err := s.workspace.workspace.Settings(ctx)
	if err != nil {
		return problemKey[string]("WORKSPACE_UNAVAILABLE", "err.configurations.workspaceUnavailable", nil)
	}
	seq, err := s.workspace.workspace.DeleteConfiguration(ctx, id, settings.Revision)
	if err != nil {
		return problemKey[string]("CONFIG_SAVE_FAILED", "err.configurations.configSaveFailed", nil)
	}
	delete(s.workspace.routingRefreshFailures, id)
	emitResourceDefinition("configuration", id, seq)
	return success(seq)
}

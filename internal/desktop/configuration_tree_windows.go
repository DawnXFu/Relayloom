package desktop

import (
	"context"
	"slices"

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
	RoutingMode      string                    `json:"routingMode"`
	DNSMode          string                    `json:"dnsMode"`
	LocalRouting     resources.EmbeddedRouting `json:"localRouting"`
	LocalDNS         resources.EmbeddedDNS     `json:"localDns"`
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
	if err != nil || config == nil {
		return problemKey[ConfigurationTree]("NOT_FOUND", "err.configurations.notFound", nil)
	}
	snapshot := config.Snapshot
	if snapshot == nil || (len(request.Path) > 0 && !validConfigurationPath(config, request.Path)) {
		return configurationConflict[ConfigurationTree]("OBJECT_OUT_OF_SCOPE", config.Revision)
	}
	tree := ConfigurationTree{
		Revision: config.Revision, HasOrigin: snapshot.Origin != nil, Remote: snapshot.Origin != nil && snapshot.Origin.URL != "",
		RoutingMode: snapshot.Policy.RoutingMode, DNSMode: snapshot.Policy.DNSMode,
		LocalRouting: snapshot.Policy.LocalRouting, LocalDNS: snapshot.Policy.LocalDNS,
		Sources: []ConfigurationTreeSource{}, Members: slices.Clone(snapshot.Edges),
	}
	if tree.Members == nil {
		tree.Members = []resources.MemberEdge{}
	}
	addSuppressed := func(ref resources.Ref, label string) {
		tree.Suppressed = append(tree.Suppressed, ref)
		if label != "" {
			if tree.SuppressedLabels == nil {
				tree.SuppressedLabels = make(map[string]string)
			}
			tree.SuppressedLabels[ref.Kind+"/"+ref.ID] = label
		}
	}
	for _, binding := range snapshot.Bindings {
		if binding.Suppressed {
			addSuppressed(resources.Ref{Kind: binding.Kind, ID: binding.LocalID}, binding.UpstreamKey)
		}
		if tree.Remote && !binding.Managed && (binding.Kind == "group" || binding.Kind == "rule_set") {
			tree.Restorable = append(tree.Restorable, resources.Ref{Kind: binding.Kind, ID: binding.LocalID})
		}
		if binding.Managed && binding.Kind == "group" {
			tree.ManagedGroups = append(tree.ManagedGroups, binding.LocalID)
		}
		if binding.Managed && binding.Kind == "rule_set" {
			tree.ManagedRuleSets = append(tree.ManagedRuleSets, binding.LocalID)
		}
	}
	for _, item := range snapshot.Sources {
		if item.Suppressed {
			addSuppressed(resources.Ref{Kind: "source", ID: string(item.ID)}, item.Name)
			if item.UpstreamKey != "" && (item.URL != "" || tree.Remote) {
				tree.Restorable = append(tree.Restorable, resources.Ref{Kind: "source", ID: string(item.ID)})
			}
			continue
		}
		entry := ConfigurationTreeSource{ID: string(item.ID), Name: item.Name, Remote: item.URL != "",
			Missing: item.Missing, Managed: item.Managed, Nodes: []ConfigurationTreeNode{}}
		if !item.Managed && item.UpstreamKey != "" && (item.URL != "" || tree.Remote) {
			tree.Restorable = append(tree.Restorable, resources.Ref{Kind: "source", ID: string(item.ID)})
		}
		for _, node := range item.Nodes {
			if node.Suppressed {
				addSuppressed(resources.Ref{Kind: "node", ID: string(node.ID)}, node.Name)
				if item.URL != "" || (tree.Remote && item.UpstreamKey != "") {
					tree.Restorable = append(tree.Restorable, resources.Ref{Kind: "node", ID: string(node.ID)})
				}
				continue
			}
			entry.Nodes = append(entry.Nodes, ConfigurationTreeNode{ID: string(node.ID), DefinitionID: node.DefinitionID,
				Name: node.Name, Missing: node.Missing, Managed: node.Managed})
			if !node.Managed && (item.URL != "" || (tree.Remote && item.UpstreamKey != "")) {
				tree.Restorable = append(tree.Restorable, resources.Ref{Kind: "node", ID: string(node.ID)})
			}
		}
		tree.Sources = append(tree.Sources, entry)
	}
	if len(request.Path) > 0 {
		scopeConfigurationTree(&tree, request.Path[len(request.Path)-1])
	}
	return success(tree)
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
	if err != nil || config == nil {
		return problemKey[ConfigurationDeleteImpact]("NOT_FOUND", "err.configurations.notFound", nil)
	}
	if config.Snapshot == nil || !liveConfigurationRef(*config, request.Resource) {
		return configurationConflict[ConfigurationDeleteImpact]("OBJECT_OUT_OF_SCOPE", config.Revision)
	}
	result := ConfigurationDeleteImpact{Revision: config.Revision, Dependents: []resources.Ref{}, TargetIDs: []string{}}
	lost := map[resources.Ref]bool{request.Resource: true}
	if request.Resource.Kind == "source" {
		for _, id := range config.Snapshot.Catalog().SourceNodes[request.Resource.ID] {
			lost[resources.Ref{Kind: "node", ID: id}] = true
		}
	}
	report := func(ref resources.Ref) {
		if !slices.Contains(result.Dependents, ref) {
			result.Dependents = append(result.Dependents, ref)
		}
	}
	for expanded := true; expanded; {
		expanded = false
		for _, edge := range config.Snapshot.Edges {
			group := resources.Ref{Kind: "group", ID: edge.GroupID}
			if lost[edge.Target] && !lost[group] {
				report(group)
				lost[group], expanded = true, true
			}
		}
	}
	checkRouting := func(routing resources.EmbeddedRouting) {
		for _, rule := range routing.Rules {
			if lost[rule.Outbound] || (request.Resource.Kind == "rule_set" && slices.Contains(rule.RuleSetIDs, request.Resource.ID)) {
				report(resources.Ref{Kind: "routing_rule", ID: rule.ID})
			}
		}
	}
	checkDNS := func(dns resources.EmbeddedDNS) {
		for _, resolver := range dns.Resolvers {
			if lost[resolver.Outbound] {
				report(resources.Ref{Kind: "dns_resolver", ID: resolver.ID})
			}
		}
		for _, match := range dns.Matches {
			if request.Resource.Kind == "rule_set" && match.RuleSetID == request.Resource.ID {
				report(resources.Ref{Kind: "dns_resolver", ID: match.ResolverID})
			}
		}
	}
	checkRouting(config.Routing)
	checkRouting(config.Snapshot.Policy.LocalRouting)
	checkDNS(config.DNS)
	checkDNS(config.Snapshot.Policy.LocalDNS)
	for _, target := range config.Targets {
		if target.Format != "uri_base64" || request.Resource.Kind == "node" || request.Resource.Kind == "source" || request.Resource.Kind == "group" {
			result.TargetIDs = append(result.TargetIDs, target.ID)
		}
	}
	return success(result)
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
	current, issue := s.editableConfiguration(ctx, request.ConfigID, request.ExpectedRevision)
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
	emitResourceDefinition("configuration", id, seq)
	return success(seq)
}

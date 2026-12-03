package desktop

import (
	"context"
	"reflect"
	"slices"

	"github.com/google/uuid"

	"relayloom/internal/domain/resources"
)

type ConfigurationChange struct {
	ConfigID         string                     `json:"configId"`
	ExpectedRevision string                     `json:"expectedRevision"`
	Kind             string                     `json:"kind"`
	Resource         resources.Ref              `json:"resource"`
	Members          []resources.Ref            `json:"members,omitempty"`
	Reselect         []resources.Ref            `json:"reselect,omitempty"`
	Fixed            *resources.Ref             `json:"fixed,omitempty"`
	GroupName        string                     `json:"groupName,omitempty"`
	GroupMode        string                     `json:"groupMode,omitempty"`
	Routing          *resources.EmbeddedRouting `json:"routing,omitempty"`
	DNS              *resources.EmbeddedDNS     `json:"dns,omitempty"`
	Targets          []resources.Target         `json:"targets,omitempty"`
	Scope            []resources.Ref            `json:"scope,omitempty"`
	Confirmed        bool                       `json:"confirmed,omitempty"`
}

func (s *ConfigService) ApplyConfigurationChange(ctx context.Context, request ConfigurationChange) Result[resources.Configuration] {
	if request.ExpectedRevision == "" {
		return configurationConflict[resources.Configuration]("REVISION_CONFLICT", "")
	}
	if request.Kind == "restore-management" {
		return s.restoreConfigurationResource(ctx, request)
	}
	s.workspace.mu.Lock()
	defer s.workspace.mu.Unlock()
	current, issue := s.editableConfiguration(ctx, request.ConfigID, request.ExpectedRevision)
	if issue != nil {
		return Result[resources.Configuration]{Error: issue}
	}
	next := *current
	snapshot := *current.Snapshot
	next.Snapshot = &snapshot
	switch request.Kind {
	case "set-members":
		index := slices.IndexFunc(current.Groups, func(item resources.Group) bool { return item.ID == request.Resource.ID })
		if request.Resource.Kind != "group" || index < 0 {
			return configurationConflict[resources.Configuration]("OBJECT_OUT_OF_SCOPE", current.Revision)
		}
		if managedResource(&snapshot, request.Resource) {
			return takeoverRequired()
		}
		catalog := snapshot.Catalog()
		priorMembers := current.Groups[index].Members
		for _, ref := range request.Members {
			if identity, ok := catalog.Identities[ref.ID]; (ref.Kind == "node" || ref.Kind == "source") && (!ok || identity.Missing) &&
				(!slices.Contains(priorMembers, ref) || slices.Contains(request.Reselect, ref)) {
				return configurationConflict[resources.Configuration]("OBJECT_OUT_OF_SCOPE", current.Revision)
			}
		}
		for _, ref := range request.Reselect {
			if !slices.Contains(request.Members, ref) || !liveConfigurationRef(*current, ref) {
				return configurationConflict[resources.Configuration]("OBJECT_OUT_OF_SCOPE", current.Revision)
			}
		}
		next.Groups = slices.Clone(current.Groups)
		next.Groups[index].Members = request.Members
		next.Groups[index].Selected = request.Fixed
		if request.GroupName != "" {
			next.Groups[index].Name = request.GroupName
		}
		if request.GroupMode != "" {
			next.Groups[index].Mode = request.GroupMode
		}
		snapshot.Edges = slices.DeleteFunc(slices.Clone(snapshot.Edges), func(edge resources.MemberEdge) bool {
			return edge.GroupID == request.Resource.ID && edge.InvalidatedAt != "" && slices.Contains(request.Reselect, edge.Target)
		})
		snapshot.SyncMemberEdges(next.Groups, "", uuid.NewString)
	case "routing-overlay", "routing-replace", "routing-follow":
		snapshot.Policy.RoutingMode = request.Kind[len("routing-"):]
		if snapshot.Policy.RoutingMode != resources.PolicyFollow {
			if request.Routing == nil {
				return invalidConfigurationChange("INVALID_INPUT")
			}
			snapshot.Policy.LocalRouting = *request.Routing
		}
		routing, err := snapshot.Policy.EffectiveRouting()
		if err != nil {
			return invalidConfigurationChange("INVALID_CLASSIFICATION")
		}
		next.Routing = routing
	case "dns-local", "dns-follow":
		snapshot.Policy.DNSMode = request.Kind[len("dns-"):]
		if snapshot.Policy.DNSMode == resources.DNSLocal {
			if request.DNS == nil {
				return invalidConfigurationChange("INVALID_INPUT")
			}
			snapshot.Policy.LocalDNS = *request.DNS
		}
		dns, err := snapshot.Policy.EffectiveDNS()
		if err != nil {
			return invalidConfigurationChange("INVALID_DNS_RESOLVER")
		}
		next.DNS = dns
	case "set-scope":
		next.Scope = request.Scope
	case "set-targets":
		next.Targets = slices.Clone(request.Targets)
		if code := normalizeTargets(next.Targets, current); code != "" {
			return invalidConfigurationChange(code)
		}
		if !request.Confirmed && slices.ContainsFunc(current.Targets, func(item resources.Target) bool {
			return !slices.Contains(next.Targets, item)
		}) {
			return invalidConfigurationChange("CONFIRMATION_REQUIRED")
		}
		next.ConnectionPreferences = slices.DeleteFunc(slices.Clone(next.ConnectionPreferences), func(p resources.ConnectionPreference) bool {
			return !slices.ContainsFunc(next.Targets, func(target resources.Target) bool { return target.ID == p.TargetID })
		})
	case "take-over", "delete-resource":
		if !request.Confirmed {
			return invalidConfigurationChange("CONFIRMATION_REQUIRED")
		}
		code := modifyConfigurationResource(&next, request.Resource, request.Kind == "delete-resource")
		if code != "" {
			return invalidConfigurationChange(code)
		}
		// Deletion leaves dependent user definitions in place. Generation
		// diagnoses missing bindings and retains the last good artifact.
		if request.Kind == "delete-resource" {
			return s.persist(ctx, next, current)
		}
	default:
		return invalidConfigurationChange("INVALID_INPUT")
	}
	return s.saveOwnedConfiguration(ctx, next, current)
}

func normalizeTargets(targets []resources.Target, previous *resources.Configuration) string {
	for i := range targets {
		if targets[i].ID == "" {
			targets[i].ID = uuid.NewString()
		} else if previous == nil || !slices.Contains(previous.Targets, targets[i]) {
			return "INVALID_TARGET"
		}
	}
	return ""
}

func takeoverRequired() Result[resources.Configuration] {
	return problemKey[resources.Configuration]("MANAGEMENT_CHANGE_REQUIRED", "err.configurations.takeOverRequired", nil)
}

func invalidConfigurationChange(code string) Result[resources.Configuration] {
	return problemKey[resources.Configuration](code, configurationChangeMessageKey(code), nil)
}

func configurationChangeMessageKey(code string) string {
	switch code {
	case "MANAGEMENT_CHANGE_REQUIRED":
		return "err.configurations.takeOverRequired"
	case "REFRESH_FAILED":
		return "err.configurations.refreshFailed"
	case "UPSTREAM_OBJECT_NOT_FOUND":
		return "err.configurations.upstreamObjectNotFound"
	case "SOURCE_REQUEST_CANCELLED":
		return "err.sourcerefresh.sourceRequestCancelled"
	case "CONFIRMATION_REQUIRED":
		return "err.configurations.confirmationRequired"
	case "INVALID_CLASSIFICATION":
		return "err.configurations.invalidClassification"
	case "INVALID_DNS_RESOLVER", "INVALID_DNS_BOOTSTRAP", "DNS_BOOTSTRAP_CYCLE", "DEFAULT_DNS_RESOLVER_REQUIRED", "DNS_RULE_INAPPLICABLE", "INVALID_DNS_ADDRESS", "UNSUPPORTED_DNS_PROTOCOL", "DNS_BOOTSTRAP_REQUIRED":
		return "err.configurations.invalidDns"
	case "INVALID_TARGET":
		return "err.configurations.invalidTarget"
	case "OBJECT_OUT_OF_SCOPE":
		return "err.configurations.objectOutOfScope"
	case "INVALID_BINDING", "INVALID_REFERENCE", "CYCLE_DETECTED":
		return "err.configurations.code3"
	default:
		return "err.configurations.code3"
	}
}

func (s *ConfigService) saveOwnedConfiguration(ctx context.Context, next resources.Configuration, old *resources.Configuration) Result[resources.Configuration] {
	catalog := next.Snapshot.Catalog()
	if code := resources.ValidateConfiguration(catalog, next, old); code != "" {
		return invalidConfigurationChange(code)
	}
	return s.persist(ctx, next, old)
}

func managedResource(s *resources.ConfigurationSnapshot, ref resources.Ref) bool {
	index := s.BindingIndex(ref.Kind, ref.ID)
	return index >= 0 && s.Bindings[index].Managed
}

func modifyConfigurationResource(next *resources.Configuration, ref resources.Ref, remove bool) string {
	snapshot := next.Snapshot
	switch ref.Kind {
	case "source", "node":
		snapshot.Sources = slices.Clone(snapshot.Sources)
		if !modifyOwnedSource(snapshot, ref, remove) {
			return "OBJECT_OUT_OF_SCOPE"
		}
	case "group", "rule_set":
		binding := snapshot.BindingIndex(ref.Kind, ref.ID)
		exists := slices.ContainsFunc(next.Groups, func(item resources.Group) bool { return ref.Kind == "group" && item.ID == ref.ID }) ||
			slices.ContainsFunc(next.RuleSets, func(item resources.RuleSet) bool { return ref.Kind == "rule_set" && item.ID == ref.ID })
		if !exists {
			return "OBJECT_OUT_OF_SCOPE"
		}
		if binding >= 0 {
			snapshot.Bindings = slices.Clone(snapshot.Bindings)
			snapshot.Bindings[binding].Managed = false
			snapshot.Bindings[binding].Suppressed = remove
		}
		if remove && ref.Kind == "group" {
			next.Groups = slices.DeleteFunc(slices.Clone(next.Groups), func(item resources.Group) bool { return item.ID == ref.ID })
		}
		if remove && ref.Kind == "rule_set" {
			next.RuleSets = slices.DeleteFunc(slices.Clone(next.RuleSets), func(item resources.RuleSet) bool { return item.ID == ref.ID })
		}
	default:
		return "OBJECT_OUT_OF_SCOPE"
	}
	if remove {
		next.Scope = slices.DeleteFunc(slices.Clone(next.Scope), func(item resources.Ref) bool { return item == ref })
		missing := missingOwnedRefs(snapshot.Catalog())
		missing[ref] = true
		snapshot.Edges = resources.InvalidateMemberEdges(snapshot.Edges, missing, timestamp())
		snapshot.SyncMemberEdges(next.Groups, "", uuid.NewString)
	}
	return ""
}

func modifyOwnedSource(snapshot *resources.ConfigurationSnapshot, ref resources.Ref, remove bool) bool {
	for i := range snapshot.Sources {
		item := &snapshot.Sources[i]
		if ref.Kind == "source" && string(item.ID) == ref.ID && !item.Suppressed {
			item.Managed, item.Suppressed = false, remove
			return true
		}
		if ref.Kind != "node" {
			continue
		}
		index := slices.IndexFunc(item.Nodes, func(node resources.OwnedNode) bool { return string(node.ID) == ref.ID && !node.Suppressed })
		if index >= 0 {
			item.Nodes = slices.Clone(item.Nodes)
			item.Nodes[index].Managed, item.Nodes[index].Suppressed = false, remove
			return true
		}
	}
	return false
}

// The existing linked draft editor uses the resolved view. Server-owned
// subscription layers survive saving that view.
func applyOwnedDraft(next *resources.Configuration, previous *resources.Configuration) string {
	snapshot := *previous.Snapshot
	next.Snapshot = &snapshot
	for _, binding := range snapshot.Bindings {
		if !binding.Managed {
			continue
		}
		switch binding.Kind {
		case "group":
			before := slices.IndexFunc(previous.Groups, func(item resources.Group) bool { return item.ID == binding.LocalID })
			after := slices.IndexFunc(next.Groups, func(item resources.Group) bool { return item.ID == binding.LocalID })
			if before >= 0 && (after < 0 || !reflect.DeepEqual(previous.Groups[before], next.Groups[after])) {
				return "MANAGEMENT_CHANGE_REQUIRED"
			}
		case "rule_set":
			before := slices.IndexFunc(previous.RuleSets, func(item resources.RuleSet) bool { return item.ID == binding.LocalID })
			after := slices.IndexFunc(next.RuleSets, func(item resources.RuleSet) bool { return item.ID == binding.LocalID })
			if before >= 0 && (after < 0 || !reflect.DeepEqual(previous.RuleSets[before], next.RuleSets[after])) {
				return "MANAGEMENT_CHANGE_REQUIRED"
			}
		}
	}
	if !reflect.DeepEqual(previous.Routing, next.Routing) {
		if snapshot.Origin != nil && snapshot.Policy.RoutingMode == resources.RoutingOverlay {
			return "MANAGEMENT_CHANGE_REQUIRED"
		}
		if snapshot.Origin != nil && snapshot.Policy.RoutingMode != resources.RoutingReplace {
			return "MANAGEMENT_CHANGE_REQUIRED"
		}
		snapshot.Policy.LocalRouting = next.Routing
		snapshot.Policy.RoutingMode = resources.RoutingReplace
	}
	if !reflect.DeepEqual(previous.DNS, next.DNS) {
		if snapshot.Origin != nil && snapshot.Policy.DNSMode != resources.DNSLocal {
			return "MANAGEMENT_CHANGE_REQUIRED"
		}
		snapshot.Policy.LocalDNS = next.DNS
		snapshot.Policy.DNSMode = resources.DNSLocal
	}
	snapshot.SyncMemberEdges(next.Groups, "", uuid.NewString)
	return ""
}

func (s *ConfigService) restoreConfigurationResource(ctx context.Context, request ConfigurationChange) Result[resources.Configuration] {
	if !request.Confirmed {
		return invalidConfigurationChange("CONFIRMATION_REQUIRED")
	}
	current, work, issue := s.beginConfigurationRefresh(ctx, request.ConfigID, request.ExpectedRevision)
	if issue != nil {
		return Result[resources.Configuration]{Error: issue}
	}
	defer s.endConfigurationRefresh(request.ConfigID, work)
	staged := *current
	snapshot := *current.Snapshot
	staged.Snapshot = &snapshot
	ref := request.Resource
	if binding := snapshot.BindingIndex(ref.Kind, ref.ID); binding >= 0 && (ref.Kind == "group" || ref.Kind == "rule_set") {
		snapshot.Bindings = slices.Clone(snapshot.Bindings)
		snapshot.Bindings[binding].Suppressed = false
		snapshot.Bindings[binding].Managed = true
		return s.refreshRestoring(ctx, current, &staged, work, ref, "")
	}
	snapshot.Sources = slices.Clone(snapshot.Sources)
	for i := range snapshot.Sources {
		item := &snapshot.Sources[i]
		if ref.Kind == "source" && string(item.ID) == ref.ID && item.UpstreamKey != "" {
			item.Suppressed, item.Managed = false, true
			sourceID := item.ID
			if item.URL == "" {
				sourceID = ""
			}
			return s.refreshRestoring(ctx, current, &staged, work, ref, sourceID)
		}
		if ref.Kind != "node" {
			continue
		}
		index := slices.IndexFunc(item.Nodes, func(node resources.OwnedNode) bool {
			return string(node.ID) == ref.ID
		})
		if index < 0 || (item.URL == "" && item.UpstreamKey == "") {
			continue
		}
		item.Nodes = slices.Clone(item.Nodes)
		item.Nodes[index].Suppressed, item.Nodes[index].Managed = false, true
		sourceID := item.ID
		if item.URL == "" {
			sourceID = ""
		}
		return s.refreshRestoring(ctx, current, &staged, work, ref, sourceID)
	}
	return configurationConflict[resources.Configuration]("OBJECT_OUT_OF_SCOPE", current.Revision)
}

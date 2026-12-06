package desktop

import (
	"context"
	"reflect"
	"slices"

	"github.com/google/uuid"

	"relayloom/internal/domain/resources"
)

type ConfigurationChange struct {
	ConfigID         string             `json:"configId"`
	ExpectedRevision string             `json:"expectedRevision"`
	Kind             string             `json:"kind"`
	Resource         resources.Ref      `json:"resource"`
	Members          []resources.Ref    `json:"members,omitempty"`
	Reselect         []resources.Ref    `json:"reselect,omitempty"`
	Fixed            *resources.Ref     `json:"fixed,omitempty"`
	GroupName        string             `json:"groupName,omitempty"`
	GroupMode        string             `json:"groupMode,omitempty"`
	GroupIDs         []string           `json:"groupIds,omitempty"`
	RoutingPolicyRef string             `json:"routingPolicyRef,omitempty"`
	DnsPolicyRef     string             `json:"dnsPolicyRef,omitempty"`
	Targets          []resources.Target `json:"targets,omitempty"`
	Scope            []resources.Ref    `json:"scope,omitempty"`
	Confirmed        bool               `json:"confirmed,omitempty"`
	AfterDeleteMode  string             `json:"afterDeleteMode,omitempty"`
	Replacement      *resources.Ref     `json:"replacement,omitempty"`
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
	requireSnapshot := request.Kind == "set-members" || request.Kind == "take-over" ||
		request.Kind == "delete-resource" || request.Kind == "purge-suppressed"
	current, issue := s.editableConfiguration(ctx, request.ConfigID, request.ExpectedRevision, requireSnapshot)
	if issue != nil {
		return Result[resources.Configuration]{Error: issue}
	}
	next, snapshot := editableConfigurationCopy(current)
	persisted, problem := s.applyConfigurationKind(ctx, &next, snapshot, current, request)
	if problem != nil {
		return Result[resources.Configuration]{Error: problem}
	}
	if persisted != nil {
		return *persisted
	}
	return s.saveOwnedConfiguration(ctx, next, current)
}

// editableConfigurationCopy returns the configuration and snapshot a change
// edits, sharing no maps with the cached view.
func editableConfigurationCopy(current *resources.Configuration) (resources.Configuration, *resources.ConfigurationSnapshot) {
	next := *current
	var snapshot *resources.ConfigurationSnapshot
	if current.Snapshot != nil {
		snapCopy := *current.Snapshot
		next.Snapshot = &snapCopy
		snapshot = &snapCopy
	}
	return next, snapshot
}

// applyConfigurationKind applies one change to the editable copy. A persisted
// result means the change already wrote its own state and must not be saved
// again.
func (s *ConfigService) applyConfigurationKind(ctx context.Context, next *resources.Configuration, snapshot *resources.ConfigurationSnapshot, current *resources.Configuration, request ConfigurationChange) (*Result[resources.Configuration], *Problem) {
	switch request.Kind {
	case "set-members":
		if problem := applyMembers(next, snapshot, current, request); problem != nil {
			return nil, problem
		}
	case "reorder-groups":
		if problem := applyGroupOrder(next, current, request.GroupIDs); problem != nil {
			return nil, problem
		}
	case "set-routing-policy":
		if request.RoutingPolicyRef == "" {
			return nil, invalidConfigurationChange("INVALID_INPUT").Error
		}
		if problem := s.routingPolicyExists(ctx, request.RoutingPolicyRef, current.ID); problem != nil {
			return nil, problem
		}
		next.RoutingPolicyRef = request.RoutingPolicyRef
	case "clear-routing-policy":
		next.RoutingPolicyRef = ""
	case "set-dns-policy":
		if request.DnsPolicyRef == "" {
			return nil, invalidConfigurationChange("INVALID_INPUT").Error
		}
		if problem := s.dnsPolicyExists(ctx, request.DnsPolicyRef, current.ID); problem != nil {
			return nil, problem
		}
		next.DnsPolicyRef = request.DnsPolicyRef
	case "clear-dns-policy":
		next.DnsPolicyRef = ""
	case "set-scope":
		next.Scope = request.Scope
	case "set-targets":
		if problem := applyTargets(next, current, request); problem != nil {
			return nil, problem
		}
	case "purge-suppressed":
		if !request.Confirmed {
			return nil, invalidConfigurationChange("CONFIRMATION_REQUIRED").Error
		}
		if !purgeSuppressedResource(snapshot, request.Resource) {
			return nil, invalidConfigurationChange("OBJECT_OUT_OF_SCOPE").Error
		}
		persisted := s.persist(ctx, *next, current)
		return &persisted, nil
	case "take-over", "delete-resource":
		if !request.Confirmed {
			return nil, invalidConfigurationChange("CONFIRMATION_REQUIRED").Error
		}
		code := modifyConfigurationResource(next, request.Resource, request.Kind == "delete-resource")
		if code != "" {
			return nil, invalidConfigurationChange(code).Error
		}
		// Deletion leaves dependent user definitions in place. Generation
		// diagnoses missing bindings and retains the last good artifact.
		if request.Kind == "delete-resource" {
			switch request.AfterDeleteMode {
			case "", "mark-invalid":
				if request.Replacement != nil {
					return nil, invalidConfigurationChange("INVALID_INPUT").Error
				}
			case "replace", "remove-safe":
				if (request.AfterDeleteMode == "replace") != (request.Replacement != nil) {
					return nil, invalidConfigurationChange("INVALID_INPUT").Error
				}
				saved, _, issue := s.repairConfigurationReferences(ctx, current, *next, RepairReferencesRequest{
					Target: request.Resource, Replacement: request.Replacement,
				}, true)
				if issue != nil {
					return nil, issue
				}
				result := success(saved)
				return &result, nil
			default:
				return nil, invalidConfigurationChange("INVALID_INPUT").Error
			}
			persisted := s.persist(ctx, *next, current)
			return &persisted, nil
		}
	default:
		return nil, invalidConfigurationChange("INVALID_INPUT").Error
	}
	return nil, nil
}

func applyGroupOrder(next, current *resources.Configuration, orderedIDs []string) *Problem {
	if len(orderedIDs) != len(current.Groups) {
		return invalidConfigurationChange("INVALID_INPUT").Error
	}
	byID := make(map[string]resources.Group, len(current.Groups))
	for _, g := range current.Groups {
		byID[g.ID] = g
	}
	reordered := make([]resources.Group, 0, len(orderedIDs))
	seen := make(map[string]bool, len(orderedIDs))
	for _, id := range orderedIDs {
		g, ok := byID[id]
		if !ok || seen[id] {
			return invalidConfigurationChange("INVALID_INPUT").Error
		}
		seen[id] = true
		reordered = append(reordered, g)
	}
	next.Groups = reordered
	return nil
}

// routingPolicyExists reports whether the routing policy a change points at is
// still stored and owned by the target configuration.
func (s *ConfigService) routingPolicyExists(ctx context.Context, ref, configID string) *Problem {
	policy, err := s.workspace.workspace.RoutingPolicy(ctx, ref)
	if notFoundError(err) {
		return invalidConfigurationChange("INVALID_REFERENCE").Error
	} else if err != nil {
		return problemKey[resources.Configuration]("CONFIG_READ_FAILED", "err.configurations.configReadFailed", nil).Error
	}
	if policy.ConfigID != "" && policy.ConfigID != configID {
		return invalidConfigurationChange("INVALID_REFERENCE").Error
	}
	return nil
}

// dnsPolicyExists reports whether the DNS policy a change points at is still
// stored and owned by the target configuration.
func (s *ConfigService) dnsPolicyExists(ctx context.Context, ref, configID string) *Problem {
	policy, err := s.workspace.workspace.DnsPolicy(ctx, ref)
	if notFoundError(err) {
		return invalidConfigurationChange("INVALID_REFERENCE").Error
	} else if err != nil {
		return problemKey[resources.Configuration]("CONFIG_READ_FAILED", "err.configurations.configReadFailed", nil).Error
	}
	if policy.ConfigID != "" && policy.ConfigID != configID {
		return invalidConfigurationChange("INVALID_REFERENCE").Error
	}
	return nil
}

// applyMembers rewrites one group's members and its reconciliation edges.
func applyMembers(next *resources.Configuration, snapshot *resources.ConfigurationSnapshot, current *resources.Configuration, request ConfigurationChange) *Problem {
	index := slices.IndexFunc(current.Groups, func(item resources.Group) bool { return item.ID == request.Resource.ID })
	if request.Resource.Kind != "group" || index < 0 {
		return configurationConflict[resources.Configuration]("OBJECT_OUT_OF_SCOPE", current.Revision).Error
	}
	if managedResource(snapshot, request.Resource) {
		return takeoverRequired().Error
	}
	catalog := snapshot.Catalog()
	priorMembers := current.Groups[index].Members
	for _, ref := range request.Members {
		if identity, ok := catalog.Identities[ref.ID]; (ref.Kind == "node" || ref.Kind == "source") && (!ok || identity.Missing) &&
			(!slices.Contains(priorMembers, ref) || slices.Contains(request.Reselect, ref)) {
			return configurationConflict[resources.Configuration]("OBJECT_OUT_OF_SCOPE", current.Revision).Error
		}
	}
	for _, ref := range request.Reselect {
		if !slices.Contains(request.Members, ref) || !liveConfigurationRef(*current, ref) {
			return configurationConflict[resources.Configuration]("OBJECT_OUT_OF_SCOPE", current.Revision).Error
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
	return nil
}

// applyTargets rewrites the delivery targets and drops preferences for targets
// that are gone.
func applyTargets(next, current *resources.Configuration, request ConfigurationChange) *Problem {
	next.Targets = slices.Clone(request.Targets)
	if code := normalizeTargets(next.Targets, current); code != "" {
		return invalidConfigurationChange(code).Error
	}
	if !request.Confirmed && slices.ContainsFunc(current.Targets, func(item resources.Target) bool {
		return !slices.Contains(next.Targets, item)
	}) {
		return invalidConfigurationChange("CONFIRMATION_REQUIRED").Error
	}
	next.ConnectionPreferences = slices.DeleteFunc(slices.Clone(next.ConnectionPreferences), func(p resources.ConnectionPreference) bool {
		return !slices.ContainsFunc(next.Targets, func(target resources.Target) bool { return target.ID == p.TargetID })
	})
	return nil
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
	return validationCodeProblem[resources.Configuration](code)
}

func (s *ConfigService) saveOwnedConfiguration(ctx context.Context, next resources.Configuration, old *resources.Configuration) Result[resources.Configuration] {
	catalog, err := s.configurationCatalog(ctx, next)
	if err != nil {
		return problemKey[resources.Configuration]("RESOURCE_READ_FAILED", "err.configurations.resourceReadFailed", nil)
	}
	if result := resources.ValidateConfiguration(catalog, next, resources.ConfigurationOptions{Previous: old}); !result.OK() {
		return validationProblem[resources.Configuration](result)
	}
	return s.persist(ctx, next, old)
}

func managedResource(s *resources.ConfigurationSnapshot, ref resources.Ref) bool {
	if s == nil {
		return false
	}
	index := s.BindingIndex(ref.Kind, ref.ID)
	return index >= 0 && s.Bindings[index].Managed
}

func modifyConfigurationResource(next *resources.Configuration, ref resources.Ref, remove bool) string {
	snapshot := next.Snapshot
	missing := map[resources.Ref]bool{ref: true}
	switch ref.Kind {
	case "source", "node":
		if remove && ref.Kind == "source" {
			for _, source := range snapshot.Sources {
				if string(source.ID) == ref.ID {
					for _, node := range source.Nodes {
						missing[resources.Ref{Kind: "node", ID: string(node.ID)}] = true
					}
					break
				}
			}
		}
		snapshot.Sources = slices.Clone(snapshot.Sources)
		if !modifyOwnedSource(snapshot, ref, remove) {
			return "OBJECT_OUT_OF_SCOPE"
		}
	case "group":
		binding := snapshot.BindingIndex(ref.Kind, ref.ID)
		exists := slices.ContainsFunc(next.Groups, func(item resources.Group) bool { return item.ID == ref.ID })
		if !exists {
			return "OBJECT_OUT_OF_SCOPE"
		}
		if binding >= 0 {
			modifyOwnedBinding(snapshot, binding, remove)
		}
		if remove {
			next.Groups = slices.DeleteFunc(slices.Clone(next.Groups), func(item resources.Group) bool { return item.ID == ref.ID })
		}
	case "rule_set":
		binding := snapshot.BindingIndex("rule_set", ref.ID)
		if binding < 0 {
			return "OBJECT_OUT_OF_SCOPE"
		}
		modifyOwnedBinding(snapshot, binding, remove)
	default:
		return "OBJECT_OUT_OF_SCOPE"
	}
	if remove && ref.Kind != "rule_set" {
		next.Scope = slices.DeleteFunc(slices.Clone(next.Scope), func(item resources.Ref) bool { return item == ref })
		for ref := range missingOwnedRefs(snapshot.Catalog()) {
			missing[ref] = true
		}
		snapshot.Edges = resources.InvalidateMemberEdges(snapshot.Edges, missing, timestamp())
		snapshot.SyncMemberEdges(next.Groups, "", uuid.NewString)
	}
	return ""
}

func remoteConfiguration(snapshot *resources.ConfigurationSnapshot) bool {
	return snapshot.Origin != nil && snapshot.Origin.URL != ""
}

func nodeCanRestore(source resources.OwnedSource, remote bool) bool {
	return source.URL != "" || (remote && source.UpstreamKey != "")
}

func modifyOwnedBinding(snapshot *resources.ConfigurationSnapshot, index int, remove bool) {
	snapshot.Bindings = slices.Clone(snapshot.Bindings)
	if remove && !remoteConfiguration(snapshot) {
		snapshot.Bindings = slices.Delete(snapshot.Bindings, index, index+1)
		return
	}
	snapshot.Bindings[index].Managed = false
	snapshot.Bindings[index].Suppressed = remove
}

func modifyOwnedSource(snapshot *resources.ConfigurationSnapshot, ref resources.Ref, remove bool) bool {
	remote := remoteConfiguration(snapshot)
	for i := range snapshot.Sources {
		item := &snapshot.Sources[i]
		if ref.Kind == "source" && string(item.ID) == ref.ID && !item.Suppressed {
			if remove && !(remote && item.UpstreamKey != "") {
				snapshot.Sources = slices.Delete(snapshot.Sources, i, i+1)
				return true
			}
			item.Managed, item.Suppressed = false, remove
			return true
		}
		if ref.Kind != "node" {
			continue
		}
		index := slices.IndexFunc(item.Nodes, func(node resources.OwnedNode) bool { return string(node.ID) == ref.ID && !node.Suppressed })
		if index >= 0 {
			item.Nodes = slices.Clone(item.Nodes)
			if remove && !nodeCanRestore(*item, remote) {
				item.Nodes = slices.Delete(item.Nodes, index, index+1)
				return true
			}
			item.Nodes[index].Managed, item.Nodes[index].Suppressed = false, remove
			return true
		}
	}
	return false
}

func purgeSuppressedResource(snapshot *resources.ConfigurationSnapshot, ref resources.Ref) bool {
	remote := remoteConfiguration(snapshot)
	switch ref.Kind {
	case "group", "rule_set":
		i := snapshot.BindingIndex(ref.Kind, ref.ID)
		if i < 0 || remote || !snapshot.Bindings[i].Suppressed {
			return false
		}
		snapshot.Bindings = slices.Delete(slices.Clone(snapshot.Bindings), i, i+1)
		return true
	case "source", "node":
		for i, source := range snapshot.Sources {
			if ref.Kind == "source" && string(source.ID) == ref.ID && source.Suppressed &&
				!(source.UpstreamKey != "" && (source.URL != "" || remote)) {
				snapshot.Sources = slices.Delete(slices.Clone(snapshot.Sources), i, i+1)
				return true
			}
			if ref.Kind == "node" && !source.Suppressed && !nodeCanRestore(source, remote) {
				index := slices.IndexFunc(source.Nodes, func(node resources.OwnedNode) bool {
					return string(node.ID) == ref.ID && node.Suppressed
				})
				if index >= 0 {
					snapshot.Sources = slices.Clone(snapshot.Sources)
					snapshot.Sources[i].Nodes = slices.Delete(slices.Clone(source.Nodes), index, index+1)
					return true
				}
			}
		}
	}
	return false
}

func applyOwnedDraft(next *resources.Configuration, previous *resources.Configuration) string {
	snapshot := *previous.Snapshot
	next.Snapshot = &snapshot
	for _, binding := range snapshot.Bindings {
		if !binding.Managed || binding.Kind != "group" {
			continue
		}
		before := slices.IndexFunc(previous.Groups, func(item resources.Group) bool { return item.ID == binding.LocalID })
		after := slices.IndexFunc(next.Groups, func(item resources.Group) bool { return item.ID == binding.LocalID })
		if before >= 0 && (after < 0 || !reflect.DeepEqual(previous.Groups[before], next.Groups[after])) {
			return "MANAGEMENT_CHANGE_REQUIRED"
		}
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

package configurations

import (
	"context"
	"slices"
	"strings"

	"relayloom/internal/application/policies"
	"relayloom/internal/domain/resources"
)

// ConfigurationImportCommit is the atomic write a copy commits when it also
// clones the policies the copied configuration owned: the configuration and its
// two private policy copies must land or fail together, so a copied policy
// never outlives the configuration that points at it.
type ConfigurationImportCommit struct {
	Configuration resources.Configuration
	RoutingPolicy *resources.RoutingPolicy
	DnsPolicy     *resources.DnsPolicy
}

// Copy builds a private copy of one stored configuration under a new name. The
// caller loads the configuration, verifies the revision it copies and validates
// the name; this use case owns which identities the copy receives and how the
// copy is written.
//
// Two stored shapes exist. A configuration whose snapshot owns its sources gets
// a full identity remap, so editing the copy never moves the original. A legacy
// configuration whose members are workspace-level objects keeps their identity;
// only its own slices and policies are cloned.
//
// Copy rewrites the configuration value and its snapshot in place, so the caller
// passes a freshly read value it does not reuse. updatedAt stamps the cloned
// policies; the transport owns the clock so a test can fix the value.
func (s *DraftService) Copy(ctx context.Context, config resources.Configuration, name, updatedAt string) (resources.Configuration, *Failure) {
	if config.Snapshot != nil {
		return s.copyOwnedConfiguration(ctx, config, name, updatedAt)
	}
	return s.copySharedConfiguration(ctx, config, name, updatedAt)
}

// copyOwnedConfiguration reallocates every private identity of a snapshot-owned
// configuration and commits the configuration with its cloned policies.
func (s *DraftService) copyOwnedConfiguration(ctx context.Context, config resources.Configuration, name, updatedAt string) (resources.Configuration, *Failure) {
	// Reconnect rewrites the configuration and its snapshot in place, so the
	// copy starts from its own layers and the caller's value stays untouched.
	config.Scope = slices.Clone(config.Scope)
	config.Groups = cloneGroups(config.Groups)
	config.Targets = slices.Clone(config.Targets)
	config.ConnectionPreferences = slices.Clone(config.ConnectionPreferences)
	config.RuleSetDownloads = slices.Clone(config.RuleSetDownloads)
	config.Snapshot = cloneSnapshot(config.Snapshot)
	ids := make(map[string]string)
	var allocErr error
	// allocate mints one replacement identity per old one. An empty id keeps
	// meaning "no object", and a repeated id always maps to the same new one.
	allocate := func(id string) {
		if id == "" || ids[id] != "" || allocErr != nil {
			return
		}
		next, err := s.newID()
		if err != nil {
			allocErr = err
			return
		}
		ids[id] = next
	}
	addRef := func(ref resources.Ref) {
		if ref.Kind != "builtin" {
			allocate(ref.ID)
		}
	}
	allocate(config.ID)
	snapshot := config.Snapshot
	if snapshot.Origin != nil {
		allocate(string(snapshot.Origin.ID))
	}
	for _, item := range snapshot.Sources {
		allocate(string(item.ID))
		for _, node := range item.Nodes {
			allocate(string(node.ID))
			allocate(node.DefinitionID)
		}
	}
	for _, binding := range snapshot.Bindings {
		switch binding.Kind {
		case "group", "source", "node":
			allocate(binding.LocalID)
		}
	}
	for _, edge := range snapshot.Edges {
		allocate(string(edge.ID))
		allocate(edge.GroupID)
		addRef(edge.Target)
	}
	for _, item := range config.Scope {
		addRef(item)
	}
	for _, item := range config.Groups {
		allocate(item.ID)
		for _, ref := range item.Members {
			addRef(ref)
		}
		if item.Selected != nil {
			addRef(*item.Selected)
		}
	}
	var clonedRP *resources.RoutingPolicy
	if config.RoutingPolicyRef != "" {
		if rp, err := s.ports.RoutingPolicy(ctx, config.RoutingPolicyRef); err == nil {
			allocate(rp.ID)
			copied := rp
			copied.LocalRules = policies.CloneRoutingRules(rp.LocalRules)
			copied.SubscriptionRules = policies.CloneRoutingRules(rp.SubscriptionRules)
			if rp.Origin != nil {
				origin := *rp.Origin
				copied.Origin = &origin
			}
			clonedRP = &copied
		}
	}
	var clonedDP *resources.DnsPolicy
	if config.DnsPolicyRef != "" {
		if dp, err := s.ports.DnsPolicy(ctx, config.DnsPolicyRef); err == nil {
			allocate(dp.ID)
			copied := dp
			copied.LocalDNS = cloneDNSDefinition(dp.LocalDNS)
			copied.SubscriptionDNS = cloneDNSDefinition(dp.SubscriptionDNS)
			if dp.Origin != nil {
				origin := *dp.Origin
				copied.Origin = &origin
			}
			clonedDP = &copied
		}
	}
	for _, target := range config.Targets {
		allocate(target.ID)
	}
	for _, preference := range config.ConnectionPreferences {
		allocate(preference.TargetID)
		allocate(preference.NodeID)
		allocate(preference.DefinitionID)
	}
	// Download overrides name a private group or node, so their outbound joins
	// the copy's identity map. The rule sets they point at are workspace-shared
	// and keep their identity.
	for _, item := range config.RuleSetDownloads {
		addRef(item.Outbound)
	}
	if allocErr != nil {
		return resources.Configuration{}, failure(FailureInternal, "INTERNAL_ERROR")
	}
	config.Reconnect(ids)
	config.Name = strings.TrimSpace(name)
	if clonedRP != nil {
		reconnectRoutingPolicy(clonedRP, config.ID, ids, updatedAt)
	}
	if clonedDP != nil {
		reconnectDnsPolicy(clonedDP, config.ID, ids, updatedAt)
	}
	return s.writeCopy(ctx, config, clonedRP, clonedDP)
}

// copySharedConfiguration clones the slices of a legacy configuration whose
// members are workspace-level objects, so shared references keep their identity.
func (s *DraftService) copySharedConfiguration(ctx context.Context, config resources.Configuration, name, updatedAt string) (resources.Configuration, *Failure) {
	catalog, err := s.ports.WorkspaceCatalog(ctx)
	if err != nil {
		return resources.Configuration{}, failure(FailureConfigResourceRead, "RESOURCE_READ_FAILED")
	}
	id, err := s.newID()
	if err != nil {
		return resources.Configuration{}, failure(FailureInternal, "INTERNAL_ERROR")
	}
	copied := config
	copied.ID, copied.Name = id, name
	copied.Scope = slices.Clone(config.Scope)
	copied.Groups = slices.Clone(config.Groups)
	for i := range copied.Groups {
		copied.Groups[i].Members = slices.Clone(copied.Groups[i].Members)
		if copied.Groups[i].Selected != nil {
			selected := *copied.Groups[i].Selected
			copied.Groups[i].Selected = &selected
		}
	}
	copied.Targets = slices.Clone(config.Targets)
	copied.ConnectionPreferences = slices.Clone(config.ConnectionPreferences)
	// This path shares workspace groups and nodes, so refs keep their identity;
	// the copied configuration only needs its own binding slice.
	copied.RuleSetDownloads = slices.Clone(config.RuleSetDownloads)

	var clonedRP *resources.RoutingPolicy
	if config.RoutingPolicyRef != "" {
		if rp, err := s.ports.RoutingPolicy(ctx, config.RoutingPolicyRef); err == nil {
			clonedRP, err = s.cloneRoutingPolicy(rp, copied.ID, updatedAt)
			if err != nil {
				return resources.Configuration{}, failure(FailureInternal, "INTERNAL_ERROR")
			}
			copied.RoutingPolicyRef = clonedRP.ID
		}
	}
	var clonedDP *resources.DnsPolicy
	if config.DnsPolicyRef != "" {
		if dp, err := s.ports.DnsPolicy(ctx, config.DnsPolicyRef); err == nil {
			clonedDP, err = s.cloneDnsPolicy(dp, copied.ID, updatedAt)
			if err != nil {
				return resources.Configuration{}, failure(FailureInternal, "INTERNAL_ERROR")
			}
			copied.DnsPolicyRef = clonedDP.ID
		}
	}

	targetIDs := make(map[string]string, len(copied.Targets))
	for i := range copied.Targets {
		next, err := s.newID()
		if err != nil {
			return resources.Configuration{}, failure(FailureTargetAllocate, "INTERNAL_ERROR")
		}
		targetIDs[copied.Targets[i].ID] = next
		copied.Targets[i].ID = next
	}
	for i := range copied.ConnectionPreferences {
		copied.ConnectionPreferences[i].TargetID = targetIDs[copied.ConnectionPreferences[i].TargetID]
	}
	if result := resources.ValidateConfiguration(catalog, copied, resources.ConfigurationOptions{Previous: &copied}); !result.OK() {
		return resources.Configuration{}, validationFailure(result)
	}
	return s.writeCopy(ctx, copied, clonedRP, clonedDP)
}

// writeCopy persists the copy alone when it kept every policy reference shared,
// and commits the configuration together with its cloned policies otherwise.
func (s *DraftService) writeCopy(ctx context.Context, config resources.Configuration, routing *resources.RoutingPolicy, dns *resources.DnsPolicy) (resources.Configuration, *Failure) {
	if routing == nil && dns == nil {
		saved, err := s.ports.SaveConfiguration(ctx, config, nil)
		if err != nil {
			return resources.Configuration{}, failure(FailureWrite, "CONFIG_SAVE_FAILED")
		}
		return saved, nil
	}
	saved, err := s.ports.CommitConfigurationImport(ctx, ConfigurationImportCommit{
		Configuration: config,
		RoutingPolicy: routing,
		DnsPolicy:     dns,
	})
	if err != nil {
		return resources.Configuration{}, failure(FailureWrite, "CONFIG_SAVE_FAILED")
	}
	return saved, nil
}

// cloneRoutingPolicy copies one policy under a fresh identity for the
// configuration that now owns it.
func (s *DraftService) cloneRoutingPolicy(policy resources.RoutingPolicy, configID, updatedAt string) (*resources.RoutingPolicy, error) {
	id, err := s.newID()
	if err != nil {
		return nil, err
	}
	clone := policy
	clone.ID, clone.ConfigID, clone.Revision, clone.UpdatedAt = id, configID, "", updatedAt
	clone.LocalRules = policies.CloneRoutingRules(policy.LocalRules)
	clone.SubscriptionRules = policies.CloneRoutingRules(policy.SubscriptionRules)
	if policy.Origin != nil {
		origin := *policy.Origin
		clone.Origin = &origin
	}
	return &clone, nil
}

// cloneDnsPolicy copies one DNS policy under a fresh identity.
func (s *DraftService) cloneDnsPolicy(policy resources.DnsPolicy, configID, updatedAt string) (*resources.DnsPolicy, error) {
	id, err := s.newID()
	if err != nil {
		return nil, err
	}
	clone := policy
	clone.ID, clone.ConfigID, clone.Revision, clone.UpdatedAt = id, configID, "", updatedAt
	clone.LocalDNS = cloneDNSDefinition(policy.LocalDNS)
	clone.SubscriptionDNS = cloneDNSDefinition(policy.SubscriptionDNS)
	if policy.Origin != nil {
		origin := *policy.Origin
		clone.Origin = &origin
	}
	return &clone, nil
}

// reconnectRoutingPolicy finishes a remapped copy: the identity map already
// holds the new policy id, so only the owning configuration and its outbounds
// still need rewriting.
func reconnectRoutingPolicy(policy *resources.RoutingPolicy, configID string, ids map[string]string, updatedAt string) {
	policy.ID = ids[policy.ID]
	policy.ConfigID = configID
	policy.Revision = ""
	policy.UpdatedAt = updatedAt
	policy.ReconnectOutbounds(ids)
}

// reconnectDnsPolicy is the DNS half of reconnectRoutingPolicy.
func reconnectDnsPolicy(policy *resources.DnsPolicy, configID string, ids map[string]string, updatedAt string) {
	policy.ID = ids[policy.ID]
	policy.ConfigID = configID
	policy.Revision = ""
	policy.UpdatedAt = updatedAt
	policy.ReconnectOutbounds(ids)
}

// cloneDNSDefinition copies a DNS definition so the copy's policy can rewrite
// its resolvers without touching the original.
func cloneDNSDefinition(def resources.DNSDefinition) resources.DNSDefinition {
	out := def
	out.Resolvers = make([]resources.DNSResolver, len(def.Resolvers))
	for i, resolver := range def.Resolvers {
		if resolver.Outbound != nil {
			ref := *resolver.Outbound
			resolver.Outbound = &ref
		}
		out.Resolvers[i] = resolver
	}
	out.Matches = resources.CloneDNSMatches(def.Matches)
	return out
}

// cloneGroups copies the member slices and selected refs Reconnect rewrites.
func cloneGroups(groups []resources.Group) []resources.Group {
	clone := slices.Clone(groups)
	for i := range clone {
		clone[i].Members = slices.Clone(groups[i].Members)
		if groups[i].Selected != nil {
			selected := *groups[i].Selected
			clone[i].Selected = &selected
		}
	}
	return clone
}

// cloneSnapshot copies the snapshot layers Reconnect rewrites in place, so a
// copy never mutates the configuration it was built from.
func cloneSnapshot(snapshot *resources.ConfigurationSnapshot) *resources.ConfigurationSnapshot {
	if snapshot == nil {
		return nil
	}
	clone := *snapshot
	if snapshot.Origin != nil {
		origin := *snapshot.Origin
		clone.Origin = &origin
	}
	clone.Sources = make([]resources.OwnedSource, len(snapshot.Sources))
	for i, item := range snapshot.Sources {
		item.Nodes = slices.Clone(item.Nodes)
		clone.Sources[i] = item
	}
	clone.Bindings = slices.Clone(snapshot.Bindings)
	clone.Edges = slices.Clone(snapshot.Edges)
	if snapshot.Routing != nil {
		routing := *snapshot.Routing
		routing.Rules = slices.Clone(snapshot.Routing.Rules)
		clone.Routing = &routing
	}
	return &clone
}

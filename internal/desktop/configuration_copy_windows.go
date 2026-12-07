package desktop

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func (s *ConfigService) copyOwnedConfiguration(ctx context.Context, config resources.Configuration, name string) Result[resources.Configuration] {
	if !validSourceName(strings.TrimSpace(name)) {
		return invalidConfigurationChange("INVALID_INPUT")
	}
	ids := make(map[string]string)
	allocate := func(id string) {
		if id != "" && ids[id] == "" {
			ids[id] = uuid.NewString()
		}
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
		if rp, err := s.workspace.workspace.RoutingPolicy(ctx, config.RoutingPolicyRef); err == nil {
			allocate(rp.ID)
			cp := rp
			cp.LocalRules = cloneRoutingRules(rp.LocalRules)
			cp.SubscriptionRules = cloneRoutingRules(rp.SubscriptionRules)
			if rp.Origin != nil {
				o := *rp.Origin
				cp.Origin = &o
			}
			clonedRP = &cp
		}
	}
	var clonedDP *resources.DnsPolicy
	if config.DnsPolicyRef != "" {
		if dp, err := s.workspace.workspace.DnsPolicy(ctx, config.DnsPolicyRef); err == nil {
			allocate(dp.ID)
			cp := dp
			cp.LocalDNS = cloneDNSDefinition(dp.LocalDNS)
			cp.SubscriptionDNS = cloneDNSDefinition(dp.SubscriptionDNS)
			if dp.Origin != nil {
				o := *dp.Origin
				cp.Origin = &o
			}
			clonedDP = &cp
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
	// Download overrides name a private group/node, so their outbound joins the
	// copy's identity map. The rule sets they point at are workspace-shared and
	// keep their identity. Clone the slice: Reconnect rewrites it in place.
	for _, item := range config.RuleSetDownloads {
		addRef(item.Outbound)
	}
	config.RuleSetDownloads = slices.Clone(config.RuleSetDownloads)
	config.Reconnect(ids)
	config.Name = strings.TrimSpace(name)
	if clonedRP != nil {
		clonedRP.ID = ids[clonedRP.ID]
		clonedRP.ConfigID = config.ID
		clonedRP.Revision = ""
		clonedRP.UpdatedAt = timestamp()
		clonedRP.ReconnectOutbounds(ids)
	}
	if clonedDP != nil {
		clonedDP.ID = ids[clonedDP.ID]
		clonedDP.ConfigID = config.ID
		clonedDP.Revision = ""
		clonedDP.UpdatedAt = timestamp()
		clonedDP.ReconnectOutbounds(ids)
	}
	if clonedRP == nil && clonedDP == nil {
		return s.persist(ctx, config, nil)
	}
	committed, err := s.workspace.workspace.CommitConfigurationImport(ctx, sqlite.ConfigurationImportCommit{
		Configuration: config,
		RoutingPolicy: clonedRP,
		DnsPolicy:     clonedDP,
	})
	if err != nil {
		return problemKey[resources.Configuration]("CONFIG_SAVE_FAILED", "err.configurations.configWriteFailed", nil)
	}
	emitResourceDefinition("configuration", committed.Configuration.ID, committed.Configuration.Revision)
	return success(committed.Configuration)
}

func cloneDNSDefinition(def resources.DNSDefinition) resources.DNSDefinition {
	out := def
	out.Resolvers = make([]resources.DNSResolver, len(def.Resolvers))
	for i, r := range def.Resolvers {
		if r.Outbound != nil {
			ref := *r.Outbound
			r.Outbound = &ref
		}
		out.Resolvers[i] = r
	}
	out.Matches = resources.CloneDNSMatches(def.Matches)
	return out
}

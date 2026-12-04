package desktop

import (
	"context"
	"maps"
	"strings"

	"github.com/google/uuid"

	"relayloom/internal/domain/resources"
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
	config.CategoryBindings = maps.Clone(config.CategoryBindings)
	config.ResolverOutboundBindings = maps.Clone(config.ResolverOutboundBindings)
	for _, target := range config.Targets {
		allocate(target.ID)
	}
	for _, preference := range config.ConnectionPreferences {
		allocate(preference.TargetID)
		allocate(preference.NodeID)
		allocate(preference.DefinitionID)
	}
	config.Reconnect(ids)
	config.Name = strings.TrimSpace(name)
	return s.persist(ctx, config, nil)
}

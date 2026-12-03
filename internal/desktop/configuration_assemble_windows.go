package desktop

import (
	"slices"

	"github.com/google/uuid"

	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/domain/resources"
)

func assembleMihomo(draft sourceinput.MihomoDraft, name string, origin *resources.InputOrigin, key []byte, previous *resources.Configuration) (resources.Configuration, resources.SourceChanges, error) {
	snapshot := &resources.ConfigurationSnapshot{Origin: origin}
	next := resources.Configuration{
		ID: uuid.NewString(), Name: name, Snapshot: snapshot, Groups: draft.Groups,
		RuleSets: draft.RuleSets, Routing: draft.Routing, DNS: draft.DNS,
		Targets: []resources.Target{{ID: uuid.NewString(), Format: "mihomo"}},
	}
	ids := make(map[string]string)
	var changes resources.SourceChanges
	priorSources := make(map[string]resources.OwnedSource)
	if previous != nil {
		snapshot.Bindings = slices.Clone(previous.Snapshot.Bindings)
		for _, item := range previous.Snapshot.Sources {
			if item.UpstreamKey != "" {
				priorSources[item.UpstreamKey] = item
			} else {
				snapshot.Sources = append(snapshot.Sources, item)
			}
		}
	}
	for _, input := range draft.Sources {
		item, err := ownedSource(input, key, true)
		if err != nil {
			return resources.Configuration{}, changes, err
		}
		item.Managed = true
		if prior, found := priorSources[input.UpstreamKey]; found {
			delete(priorSources, input.UpstreamKey)
			resolved, delta, err := resources.ReconcileOwnedSource(prior, item, allocateConfigurationID)
			if err != nil {
				return resources.Configuration{}, changes, err
			}
			for i, node := range input.Nodes {
				local := item.Nodes[i].ID
				if id := delta.NodeIDs[local]; id != "" {
					local = id
				}
				ids[node.ID] = string(local)
			}
			item = resolved
		} else {
			for i, node := range input.Nodes {
				ids[node.ID] = string(item.Nodes[i].ID)
			}
		}
		ids[input.ID] = string(item.ID)
		snapshot.Sources = append(snapshot.Sources, item)
	}
	if previous != nil {
		for _, old := range previous.Snapshot.Sources {
			item, absent := priorSources[old.UpstreamKey]
			if !absent {
				continue
			}
			if item.Managed {
				item.Missing = true
				item.Nodes = slices.Clone(item.Nodes)
				for i := range item.Nodes {
					if item.Nodes[i].Managed {
						item.Nodes[i].Missing = true
					}
				}
			}
			snapshot.Sources = append(snapshot.Sources, item)
		}
	}
	type bindingKey struct{ kind, key string }
	bindings := make(map[bindingKey][]string, len(snapshot.Bindings))
	for _, item := range snapshot.Bindings {
		key := bindingKey{item.Kind, item.UpstreamKey}
		bindings[key] = append(bindings[key], item.LocalID)
	}
	incomingCounts := make(map[string]int, len(draft.Bindings))
	for _, key := range draft.Bindings {
		incomingCounts[key]++
	}
	bind := func(kind, temporary string) {
		upstream := draft.Bindings[temporary]
		key := bindingKey{kind, upstream}
		id := ""
		if prior := bindings[key]; len(prior) == 1 && upstream != "" && incomingCounts[upstream] == 1 {
			id = prior[0]
		}
		if id == "" {
			id = uuid.NewString()
			snapshot.Bindings = append(snapshot.Bindings, resources.UpstreamBinding{
				Kind: kind, LocalID: id, UpstreamKey: upstream, Managed: true,
			})
		}
		ids[temporary] = id
	}
	for _, group := range next.Groups {
		bind("group", group.ID)
	}
	for _, set := range next.RuleSets {
		bind("rule_set", set.ID)
	}
	for _, rule := range next.Routing.Rules {
		bind("routing_rule", rule.ID)
	}
	for _, resolver := range next.DNS.Resolvers {
		bind("dns_resolver", resolver.ID)
	}
	next.Reconnect(ids)
	if previous == nil {
		for _, item := range snapshot.Sources {
			next.Scope = append(next.Scope, resources.Ref{Kind: "source", ID: string(item.ID)})
		}
	} else {
		catalog := snapshot.Catalog()
		for _, ref := range previous.Scope {
			if item, ok := catalog.Identities[ref.ID]; ok && !item.Missing {
				next.Scope = append(next.Scope, ref)
			}
		}
		for _, item := range snapshot.Sources {
			if previous.Snapshot.SourceIndex(item.ID) < 0 {
				next.Scope = append(next.Scope, resources.Ref{Kind: "source", ID: string(item.ID)})
			}
			if item.Missing {
				for _, node := range item.Nodes {
					if !node.Managed && !node.Missing && !node.Suppressed {
						ref := resources.Ref{Kind: "node", ID: string(node.ID)}
						if !slices.Contains(next.Scope, ref) {
							next.Scope = append(next.Scope, ref)
						}
					}
				}
			}
		}
	}
	snapshot.SyncMemberEdges(next.Groups, "", uuid.NewString)
	snapshot.Policy.SubscriptionRouting, snapshot.Policy.SubscriptionDNS = next.Routing, next.DNS
	return next, changes, nil
}

func allocateConfigurationID() (string, error) {
	id, err := uuid.NewRandom()
	return id.String(), err
}

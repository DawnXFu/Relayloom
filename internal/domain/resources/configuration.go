package resources

import "slices"

type Binding struct {
	RequirementID string `json:"requirementId"`
	Outbound      Ref    `json:"outbound"`
}

type Target struct {
	ID     string `json:"id"`
	Format string `json:"format"`
}

type ConnectionPreference struct {
	TargetID     string `json:"targetId"`
	NodeID       string `json:"nodeId"`
	DefinitionID string `json:"definitionId"`
}

type Configuration struct {
	ID                    string                 `json:"id"`
	Name                  string                 `json:"name"`
	Revision              string                 `json:"revision"`
	Scope                 []Ref                  `json:"scope"`
	RoutingPolicyID       string                 `json:"routingPolicyId,omitempty"`
	DNSPolicyID           string                 `json:"dnsPolicyId,omitempty"`
	RoutingBindings       []Binding              `json:"routingBindings"`
	DNSBindings           []Binding              `json:"dnsBindings"`
	ConnectionPreferences []ConnectionPreference `json:"connectionPreferences"`
	Targets               []Target               `json:"targets"`
}

func (g GroupGraph) ConfigurationScope(config Configuration) Scope {
	members := slices.Clone(config.Scope)
	var private []string
	for id, group := range g.Groups {
		if group.Owner != "" && group.Owner == config.ID {
			private = append(private, id)
		}
	}
	slices.Sort(private)
	for _, id := range private {
		members = append(members, Ref{Kind: "group", ID: id})
	}
	return g.Expand(members)
}

func (g GroupGraph) ValidateConfiguration(config Configuration, prior *Configuration) string {
	if !validRuleName(config.Name) || len(config.Scope) > 1000 || len(config.Targets) > 3 ||
		len(config.RoutingBindings) > 1000 || len(config.DNSBindings) > 100 || len(config.ConnectionPreferences) > 10000 {
		return "INVALID_INPUT"
	}
	var old Configuration
	if prior != nil {
		old = *prior
	}
	if code := g.ValidateScope(config.ID, config.Scope, old.Scope); code != "" {
		return code
	}
	if !g.validPolicy(config.RoutingPolicyID, old.RoutingPolicyID, "routing_policy") ||
		!g.validPolicy(config.DNSPolicyID, old.DNSPolicyID, "dns_policy") {
		return "INVALID_REFERENCE"
	}
	scope := g.ConfigurationScope(config)
	if scope.Limited {
		return ExpansionLimit
	}
	if !g.validBindings(config.RoutingBindings, old.RoutingBindings, config.RoutingPolicyID, "classification", scope) ||
		!g.validBindings(config.DNSBindings, old.DNSBindings, config.DNSPolicyID, "dns_requirement", scope) {
		return "INVALID_BINDING"
	}
	formats := make(map[string]bool)
	targets := make(map[string]bool)
	for _, item := range config.Targets {
		if item.ID == "" || targets[item.ID] || formats[item.Format] {
			return "INVALID_TARGET"
		}
		switch item.Format {
		case "mihomo", "singbox", "uri_base64":
		default:
			return "INVALID_TARGET"
		}
		formats[item.Format], targets[item.ID] = true, true
	}
	preferences := make(map[[2]string]bool)
	for _, item := range config.ConnectionPreferences {
		key := [2]string{item.TargetID, item.NodeID}
		if !targets[item.TargetID] || preferences[key] {
			return "INVALID_CONNECTION_PREFERENCE"
		}
		preferences[key] = true
		definition := g.Identities[item.DefinitionID]
		if definition.Kind != "connection_definition" || definition.Owner != item.NodeID ||
			((definition.Missing || !slices.Contains(scope.Nodes, item.NodeID)) && !slices.Contains(old.ConnectionPreferences, item)) {
			return "INVALID_CONNECTION_PREFERENCE"
		}
	}
	return ""
}

// ValidateScope is shared by saved configuration edits and draft previews.
func (g GroupGraph) ValidateScope(configID string, refs, previous []Ref) string {
	if len(refs) > 1000 {
		return "INVALID_INPUT"
	}
	seen := make(map[Ref]bool)
	for _, ref := range refs {
		if seen[ref] {
			return "INVALID_INPUT"
		}
		seen[ref] = true
		identity, found := g.Identities[ref.ID]
		kind := map[string]string{"source": "source", "node": "proxy_node", "group": "proxy_group"}[ref.Kind]
		if kind == "" || !found || identity.Kind != kind || (identity.Missing && !slices.Contains(previous, ref)) {
			return "INVALID_REFERENCE"
		}
		if ref.Kind == "group" && identity.Owner != "" && identity.Owner != configID {
			return "OWNERSHIP_VIOLATION"
		}
	}
	return ""
}

func (g GroupGraph) validPolicy(id, previous, kind string) bool {
	if id == "" {
		return true
	}
	identity := g.Identities[id]
	return identity.Kind == kind && (!identity.Missing || id == previous)
}

func (g GroupGraph) validBindings(bindings, previous []Binding, owner, kind string, scope Scope) bool {
	seen := make(map[string]bool)
	for _, binding := range bindings {
		if seen[binding.RequirementID] {
			return false
		}
		seen[binding.RequirementID] = true
		if slices.Contains(previous, binding) {
			continue
		}
		requirement := g.Identities[binding.RequirementID]
		if owner == "" || requirement.Kind != kind || requirement.Owner != owner || requirement.Missing {
			return false
		}
		switch binding.Outbound.Kind {
		case "builtin":
			if binding.Outbound.ID != "DIRECT" && binding.Outbound.ID != "REJECT" {
				return false
			}
		case "node":
			if !slices.Contains(scope.Nodes, binding.Outbound.ID) {
				return false
			}
		case "group":
			if !slices.Contains(scope.Groups, binding.Outbound.ID) || slices.Contains(scope.Empty, binding.Outbound) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

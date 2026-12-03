package resources

import "slices"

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
	Groups                []Group                `json:"groups"`
	RuleSets              []RuleSet              `json:"ruleSets"`
	Routing               EmbeddedRouting        `json:"routing"`
	DNS                   EmbeddedDNS            `json:"dns"`
	ConnectionPreferences []ConnectionPreference `json:"connectionPreferences"`
	Targets               []Target               `json:"targets"`
	Snapshot              *ConfigurationSnapshot `json:"-"`
}

func ValidateConfiguration(catalog WorkspaceCatalog, config Configuration, prior *Configuration) string {
	if !validRuleName(config.Name) || len(config.Scope) > 1000 || len(config.Groups) > 1000 ||
		len(config.RuleSets) > 1000 || len(config.Routing.Rules) > 1000 ||
		len(config.DNS.Resolvers) > 100 || len(config.DNS.Matches) > 1000 ||
		len(config.Targets) > 3 || len(config.ConnectionPreferences) > 10000 {
		return "INVALID_INPUT"
	}
	var old Configuration
	if prior != nil {
		old = *prior
	}
	if code := ValidateScope(catalog, config.Scope, old.Scope); code != "" {
		return code
	}
	if issue := ValidateEmbeddedGroups(catalog, config.Groups, old.Groups); issue != nil {
		return issue.Code
	}
	scope := ExpandScope(catalog, config)
	if scope.Limited {
		return ExpansionLimit
	}
	ruleSets := make(map[string]RuleSet, len(config.RuleSets))
	for _, set := range config.RuleSets {
		if set.ID == "" || ruleSets[set.ID].ID != "" {
			return "INVALID_INPUT"
		}
		if code := ValidateRuleSet(set); code != "" {
			return code
		}
		ruleSets[set.ID] = set
	}
	if code := validateEmbeddedRouting(config.Routing, old.Routing, ruleSets, scope); code != "" {
		return code
	}
	if config.DNS.Enabled {
		if code := validateEmbeddedDNS(config.DNS, old.DNS, ruleSets, scope); code != "" {
			return code
		}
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
		definition := catalog.Identities[item.DefinitionID]
		if definition.Kind != "connection_definition" || definition.Owner != item.NodeID ||
			((definition.Missing || !slices.Contains(scope.Nodes, item.NodeID)) && !slices.Contains(old.ConnectionPreferences, item)) {
			return "INVALID_CONNECTION_PREFERENCE"
		}
	}
	return ""
}

// ValidateScope is shared by saved configuration edits and draft previews.
// Configuration scope accepts only source and node refs.
func ValidateScope(catalog WorkspaceCatalog, refs, previous []Ref) string {
	if len(refs) > 1000 {
		return "INVALID_INPUT"
	}
	seen := make(map[Ref]bool)
	for _, ref := range refs {
		if seen[ref] {
			return "INVALID_INPUT"
		}
		seen[ref] = true
		identity, found := catalog.Identities[ref.ID]
		kind := map[string]string{"source": "source", "node": "proxy_node"}[ref.Kind]
		if kind == "" || !found || identity.Kind != kind || (identity.Missing && !slices.Contains(previous, ref)) {
			return "INVALID_REFERENCE"
		}
	}
	return ""
}

func validateEmbeddedRouting(routing, previous EmbeddedRouting, ruleSets map[string]RuleSet, scope Scope) string {
	if len(routing.Rules) == 0 {
		return ""
	}
	prevByID := make(map[string]RoutingRule, len(previous.Rules))
	for _, row := range previous.Rules {
		prevByID[row.ID] = row
	}
	seenRules := make(map[string]bool, len(routing.Rules))
	for index, row := range routing.Rules {
		if !validRuleName(row.Name) || row.ID == "" || seenRules[row.ID] || row.Final != (index == len(routing.Rules)-1) ||
			(row.Final && len(row.RuleSetIDs) != 0) || len(row.RuleSetIDs) > 1000 {
			return "INVALID_CLASSIFICATION"
		}
		seenRules[row.ID] = true
		prevRule, hadPrev := prevByID[row.ID]
		seenSets := make(map[string]bool, len(row.RuleSetIDs))
		for _, id := range row.RuleSetIDs {
			if seenSets[id] {
				return "INVALID_INPUT"
			}
			seenSets[id] = true
			if _, ok := ruleSets[id]; !ok && (!hadPrev || !slices.Contains(prevRule.RuleSetIDs, id)) {
				return "INVALID_REFERENCE"
			}
		}
		if (!hadPrev || prevRule.Outbound != row.Outbound) && !validOutbound(row.Outbound, scope) {
			return "INVALID_BINDING"
		}
	}
	return ""
}

func validateEmbeddedDNS(dns, previous EmbeddedDNS, ruleSets map[string]RuleSet, scope Scope) string {
	prevResolvers := make(map[string]DNSResolver, len(previous.Resolvers))
	for _, item := range previous.Resolvers {
		prevResolvers[item.ID] = item
	}
	resolvers := make(map[string]DNSResolver, len(dns.Resolvers))
	for _, item := range dns.Resolvers {
		if item.ID == "" || resolvers[item.ID].ID != "" || !validRuleName(item.Name) {
			return "INVALID_DNS_RESOLVER"
		}
		if _, code := ParseDNSResolverAddress(item); code != "" {
			return code
		}
		prev, hadPrev := prevResolvers[item.ID]
		if (!hadPrev || prev.Outbound != item.Outbound) && !validOutbound(item.Outbound, scope) {
			return "INVALID_BINDING"
		}
		resolvers[item.ID] = item
	}
	if resolvers[dns.DefaultResolverID].ID == "" {
		return "DEFAULT_DNS_RESOLVER_REQUIRED"
	}
	for id := range resolvers {
		seen := map[string]bool{id: true}
		for next := resolvers[id].BootstrapID; next != ""; next = resolvers[next].BootstrapID {
			if seen[next] {
				return "DNS_BOOTSTRAP_CYCLE"
			}
			if resolvers[next].ID == "" {
				return "INVALID_DNS_BOOTSTRAP"
			}
			seen[next] = true
		}
	}
	prevMatches := make(map[DNSMatch]bool, len(previous.Matches))
	if previous.Enabled {
		for _, item := range previous.Matches {
			prevMatches[item] = true
		}
	}
	for _, item := range dns.Matches {
		if resolvers[item.ResolverID].ID == "" {
			return "INVALID_DNS_RESOLVER"
		}
		set, ok := ruleSets[item.RuleSetID]
		if !ok {
			if prevMatches[item] {
				continue
			}
			return "INVALID_REFERENCE"
		}
		if !set.DNSApplicable() {
			return "DNS_RULE_INAPPLICABLE"
		}
	}
	return ""
}

func validOutbound(ref Ref, scope Scope) bool {
	switch ref.Kind {
	case "builtin":
		return ref.ID == "DIRECT" || ref.ID == "REJECT"
	case "node":
		return slices.Contains(scope.Nodes, ref.ID)
	case "group":
		return slices.Contains(scope.Groups, ref.ID) && !slices.Contains(scope.Empty, ref)
	default:
		return false
	}
}

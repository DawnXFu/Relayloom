package resources

import "slices"

// RoutingOutboundMapping connects a source configuration's original outbound
// to an outbound in the target configuration. Names are presentation only.
type RoutingOutboundMapping struct {
	Source Ref `json:"source"`
	Target Ref `json:"target"`
}

// ProjectImportedRouting rebinds imported rules to target outbounds. A missing
// mapping always clears the outbound so generation can report the missing binding.
func ProjectImportedRouting(snapshot ImportedRoutingSnapshot, mappings []RoutingOutboundMapping) []RoutingRule {
	targets := make(map[Ref]Ref, len(mappings))
	for _, mapping := range mappings {
		targets[mapping.Source] = mapping.Target
	}
	rules := slices.Clone(snapshot.Rules)
	for i := range rules {
		rule := &rules[i]
		rule.RuleSetIDs = slices.Clone(rule.RuleSetIDs)
		if rule.Outbound.Kind == "builtin" && (rule.Outbound.ID == "DIRECT" || rule.Outbound.ID == "REJECT") {
			continue
		}
		rule.Outbound = targets[rule.Outbound]
	}
	return rules
}

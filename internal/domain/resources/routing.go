package resources

import "slices"

type Classification struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	RuleSetIDs []string `json:"ruleSetIds"`
	Final      bool     `json:"isFinal"`
}

type RoutingPolicy struct {
	ID              string           `json:"id"`
	Name            string           `json:"name"`
	Revision        string           `json:"revision"`
	Classifications []Classification `json:"classifications"`
}

func (g RuleGraph) ValidateRouting(policy RoutingPolicy, prior *RoutingPolicy) string {
	if !validRuleName(policy.Name) || len(policy.Classifications) == 0 || len(policy.Classifications) > 1000 {
		return "INVALID_INPUT"
	}
	known := make(map[string]Classification)
	if prior != nil {
		for _, row := range prior.Classifications {
			known[row.ID] = row
		}
	}
	seen := make(map[string]bool)
	for index, row := range policy.Classifications {
		if !validRuleName(row.Name) || row.ID == "" || seen[row.ID] || row.Final != (index == len(policy.Classifications)-1) ||
			(row.Final && len(row.RuleSetIDs) != 0) || len(row.RuleSetIDs) > 1000 {
			return "INVALID_CLASSIFICATION"
		}
		seen[row.ID] = true
		if row.Final && prior != nil && !known[row.ID].Final {
			return "FINAL_CLASSIFICATION_REQUIRED"
		}
		if code := g.ValidatePolicyRuleSets(policy.ID, row.RuleSetIDs, known[row.ID].RuleSetIDs, false); code != "" {
			return code
		}
	}
	return ""
}

func (g RuleGraph) ValidatePolicyRuleSets(owner string, selected, existing []string, dns bool) string {
	seen := make(map[string]bool)
	for _, id := range selected {
		if seen[id] {
			return "INVALID_INPUT"
		}
		seen[id] = true
		identity, found := g.Identities[id]
		if !found || identity.Kind != "rule_set" || (identity.Missing && !slices.Contains(existing, id)) {
			return "INVALID_REFERENCE"
		}
		if identity.Owner != "" && identity.Owner != owner {
			return "OWNERSHIP_VIOLATION"
		}
		if dns && !identity.Missing && !slices.Contains(existing, id) {
			scope := g.Expand(id)
			if scope.Limited {
				return ExpansionLimit
			}
			if !scope.DNSApplicable {
				return "DNS_RULE_INAPPLICABLE"
			}
		}
	}
	return ""
}

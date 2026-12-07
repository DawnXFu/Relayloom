package shared

import (
	"slices"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
)

// ValidRoutes reports whether the resolved routing policy is structurally
// encodable by one target format.
func ValidRoutes(s generation.FullSnapshot, format string) bool {
	if s.Target.Format != format {
		return false
	}
	// A configuration with no routing policy binding compiles an empty rule
	// set; the target keeps its native default behavior.
	if len(s.Routes) == 0 {
		return true
	}
	for index, r := range s.Routes {
		if r.Final != (index == len(s.Routes)-1) || r.Final && len(r.Conditions) > 0 {
			return false
		}
		for _, condition := range r.Conditions {
			switch condition.Kind {
			case generation.ConditionAtom:
				if condition.Atom == nil {
					return false
				}
			case generation.ConditionRemote, generation.ConditionGeo:
				if condition.Set == nil {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

// ValidDNSAtom reports whether an inline atom can participate in DNS matching.
func ValidDNSAtom(atom resources.RuleAtom) bool {
	return slices.Contains([]string{"domain", "suffix", "keyword"}, atom.Kind) && resources.ValidRuleAtom(atom)
}

package generation

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	domaingen "relayloom/internal/domain/generation"
	"relayloom/internal/domain/resources"
)

const MaxArtifactBytes = domaingen.MaxArtifactBytes

// DependencyHash covers the effective compilation inputs, omitting lifecycle
// fields that do not influence emitted bytes or preflight. Display names that
// the target actually consumes stay in the hash, so renaming a node, group,
// rule set or (for sing-box) resolver republishes only the affected target.
// outputVersion comes from the compiler registry and invalidates stored output
// when an adapter's emitted structure changes.
func DependencyHash(full FullSnapshot, config resources.Configuration, issues []Diagnostic, outputVersion int) (string, error) {
	var preferences []resources.ConnectionPreference
	for _, p := range config.ConnectionPreferences {
		if p.TargetID == full.Target.ID {
			preferences = append(preferences, p)
		}
	}
	slices.SortFunc(preferences, func(a, b resources.ConnectionPreference) int { return cmp.Compare(a.NodeID, b.NodeID) })
	full.Nodes = slices.Clone(full.Nodes)
	full.Groups = slices.Clone(full.Groups)
	full.Routes = slices.Clone(full.Routes)
	full.Resolvers = slices.Clone(full.Resolvers)
	full.DNSMatches = slices.Clone(full.DNSMatches)
	for i := range full.Nodes {
		full.Nodes[i].Reason = ""
	}
	for i := range full.Routes {
		conditions := slices.Clone(full.Routes[i].Conditions)
		for j := range conditions {
			condition := &conditions[j]
			switch condition.Kind {
			case ConditionRemote:
				set := hashRuleSet(*condition.Set, true)
				condition.Set = &set
			case ConditionGeo:
				set := hashRuleSet(*condition.Set, full.Target.Format == "singbox")
				condition.Set = &set
			}
		}
		full.Routes[i].Conditions = conditions
	}
	for i := range full.DNSMatches {
		full.DNSMatches[i].Remote = hashRuleSets(full.DNSMatches[i].Remote, true)
		full.DNSMatches[i].Geo = hashRuleSets(full.DNSMatches[i].Geo, full.Target.Format == "singbox")
	}
	if full.Target.Format != "singbox" {
		// Only sing-box emits resolver names as DNS server tags. Mihomo and
		// URI targets would otherwise recompile for a display-only change.
		for i := range full.Resolvers {
			full.Resolvers[i].Name = ""
		}
	}
	bytes, err := json.Marshal(struct {
		Version       int
		OutputVersion int
		Target        FullSnapshot
		Preferences   []resources.ConnectionPreference
		Diagnostics   []Diagnostic
	}{3, outputVersion, full, preferences, issues})
	if err != nil {
		return "", err
	}
	defer clear(bytes)
	digest := sha256.Sum256(bytes)
	return hex.EncodeToString(digest[:]), nil
}

// hashRuleSets keeps the readable name that targets emit as a provider tag and
// drops display grouping and revision metadata. Geo sets keep their name only
// when the target materializes them as named providers (sing-box); Mihomo
// renders native GeoSite/GeoIP codes, so its Geo names are display-only.
func hashRuleSets(nodes []resources.RuleSet, keepName bool) []resources.RuleSet {
	nodes = slices.Clone(nodes)
	for i := range nodes {
		nodes[i] = hashRuleSet(nodes[i], keepName)
	}
	return nodes
}

func hashRuleSet(node resources.RuleSet, keepName bool) resources.RuleSet {
	if !keepName {
		node.Name = ""
	}
	node.Category = ""
	node.Revision = ""
	return node
}

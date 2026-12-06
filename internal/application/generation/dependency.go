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

// DependencyHash covers the effective compilation inputs, omitting display and
// lifecycle fields that do not influence emitted bytes or preflight.
func DependencyHash(full FullSnapshot, config resources.Configuration, issues []Diagnostic) (string, error) {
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
		if full.Target.Format != "uri_base64" {
			full.Nodes[i].Definition.Name = ""
		}
	}
	for i := range full.Groups {
		full.Groups[i].Name = ""
	}
	for i := range full.Routes {
		full.Routes[i].Remote = hashRuleSets(full.Routes[i].Remote)
		full.Routes[i].Geo = hashRuleSets(full.Routes[i].Geo)
	}
	for i := range full.DNSMatches {
		full.DNSMatches[i].Remote = hashRuleSets(full.DNSMatches[i].Remote)
		full.DNSMatches[i].Geo = hashRuleSets(full.DNSMatches[i].Geo)
	}
	for i := range full.Resolvers {
		full.Resolvers[i].Name = ""
	}
	bytes, err := json.Marshal(struct {
		Version     int
		Target      FullSnapshot
		Preferences []resources.ConnectionPreference
		Diagnostics []Diagnostic
	}{2, full, preferences, issues})
	if err != nil {
		return "", err
	}
	defer clear(bytes)
	digest := sha256.Sum256(bytes)
	return hex.EncodeToString(digest[:]), nil
}

func hashRuleSets(nodes []resources.RuleSet) []resources.RuleSet {
	nodes = slices.Clone(nodes)
	for i := range nodes {
		nodes[i].Name = ""
		nodes[i].Category = ""
		nodes[i].Revision = ""
	}
	return nodes
}

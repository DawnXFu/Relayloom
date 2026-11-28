package generation

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"relayloom/internal/domain/resources"
)

const MaxArtifactBytes = 64 << 20

// DependencyHash covers the effective compilation inputs, omitting display and
// lifecycle fields that do not influence emitted bytes or preflight.
func DependencyHash(full FullSnapshot, config resources.Configuration, issues []Diagnostic, validationPolicy string) (string, error) {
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
		full.Groups[i].Name, full.Groups[i].Revision, full.Groups[i].Owner = "", "", ""
	}
	for i := range full.Routes {
		full.Routes[i].Remote = hashRemoteRules(full.Routes[i].Remote)
	}
	for i := range full.DNSMatches {
		full.DNSMatches[i].Remote = hashRemoteRules(full.DNSMatches[i].Remote)
	}
	for i := range full.Resolvers {
		full.Resolvers[i].Name = ""
	}
	bytes, err := json.Marshal(struct {
		Version     int
		Target      FullSnapshot
		Preferences []resources.ConnectionPreference
		Diagnostics []Diagnostic
		Policy      string
	}{1, full, preferences, issues, validationPolicy})
	if err != nil {
		return "", err
	}
	defer clear(bytes)
	digest := sha256.Sum256(bytes)
	return hex.EncodeToString(digest[:]), nil
}

func hashRemoteRules(nodes []resources.RuleNode) []resources.RuleNode {
	nodes = slices.Clone(nodes)
	for i := range nodes {
		nodes[i].Name, nodes[i].Revision = "", ""
	}
	return nodes
}

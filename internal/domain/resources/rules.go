package resources

import (
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"
)

func ParseRuleFile(text string) ([]RuleAtom, error) {
	var atoms []RuleAtom
	lineNumber := 0
	for line := range strings.Lines(strings.TrimPrefix(text, "\ufeff")) {
		lineNumber++
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		kind, value, found := strings.Cut(line, ",")
		kinds := map[string]string{"DOMAIN": "domain", "DOMAIN-SUFFIX": "suffix", "DOMAIN-KEYWORD": "keyword", "IP-CIDR": "cidr", "IP-CIDR6": "cidr"}
		atom := RuleAtom{Kind: kinds[strings.TrimSpace(kind)], Value: strings.TrimSpace(value)}
		if !found || !ValidRuleAtom(atom) || len(atoms) == 10000 {
			return nil, fmt.Errorf("invalid rule on line %d", lineNumber)
		}
		if atom.Kind == "cidr" {
			prefix, _ := netip.ParsePrefix(atom.Value)
			if (strings.TrimSpace(kind) == "IP-CIDR") != prefix.Addr().Is4() {
				return nil, fmt.Errorf("invalid address family on line %d", lineNumber)
			}
		}
		atoms = append(atoms, atom)
	}
	return atoms, nil
}

type RuleAtom struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type RemoteRule struct {
	URL       string `json:"url"`
	Format    string `json:"format"`
	MatchKind string `json:"matchKind"`
}

type RuleNode struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	SourceKind string      `json:"sourceKind"`
	Atoms      []RuleAtom  `json:"atoms,omitempty"`
	Remote     *RemoteRule `json:"remote,omitempty"`
	License    string      `json:"license,omitempty"`
	Revision   string      `json:"revision"`
}

type RuleSet struct {
	ID       string `json:"id"`
	Owner    string `json:"owner,omitempty"`
	Name     string `json:"name"`
	Members  []Ref  `json:"members"`
	Revision string `json:"revision"`
}

type RuleGraph struct {
	Nodes      map[string]RuleNode
	Sets       map[string]RuleSet
	Identities map[string]Identity
}

func ValidateRuleNode(node RuleNode) string {
	if !validRuleName(node.Name) || len(node.Atoms) > 10000 {
		return "INVALID_INPUT"
	}
	switch node.SourceKind {
	case "manual", "file":
		if node.Remote != nil || node.License != "" {
			return "INVALID_INPUT"
		}
	case "preset":
		if node.Remote != nil || node.License == "" || len(node.Atoms) == 0 {
			return "PRESET_LICENSE_REQUIRED"
		}
	case "remote":
		if len(node.Atoms) != 0 || node.Remote == nil || len(node.Remote.URL) > 8192 {
			return "INVALID_INPUT"
		}
		address, err := url.Parse(node.Remote.URL)
		if err != nil || address.Hostname() == "" || (address.Scheme != "https" && address.Scheme != "http") || address.User != nil || address.Fragment != "" {
			return "INVALID_INPUT"
		}
		switch node.Remote.Format {
		case "mihomo_yaml", "mihomo_text", "singbox_source", "singbox_binary":
		default:
			return "UNSUPPORTED_CAPABILITY"
		}
		switch node.Remote.MatchKind {
		case "domain", "ip", "mixed":
		default:
			return "INVALID_INPUT"
		}
	default:
		return "INVALID_INPUT"
	}
	for _, atom := range node.Atoms {
		if !ValidRuleAtom(atom) {
			return "INVALID_RULE_ATOM"
		}
	}
	return ""
}

func validRuleName(value string) bool {
	return strings.TrimSpace(value) != "" && len(value) <= 160 && !strings.ContainsAny(value, "\r\n\x00")
}

func ValidRuleAtom(atom RuleAtom) bool {
	value := atom.Value
	switch atom.Kind {
	case "cidr":
		prefix, err := netip.ParsePrefix(value)
		return err == nil && prefix == prefix.Masked() && !prefix.Addr().Is4In6()
	case "domain", "suffix", "keyword":
		if len(value) == 0 || len(value) > 253 {
			return false
		}
		for _, character := range value {
			if !(character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || character == '-' || character == '.') {
				return false
			}
		}
		if atom.Kind == "keyword" {
			return true
		}
		for _, label := range strings.Split(value, ".") {
			if len(label) == 0 || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
				return false
			}
		}
		return true
	}
	return false
}

func (g RuleGraph) ValidateSet(candidate RuleSet, prior *RuleSet) string {
	if !validRuleName(candidate.Name) || len(candidate.Members) > 1000 {
		return "INVALID_INPUT"
	}
	if candidate.Owner != "" {
		owner := g.Identities[candidate.Owner]
		if owner.Missing || (owner.Kind != "routing_policy" && owner.Kind != "dns_policy") {
			return "OWNERSHIP_VIOLATION"
		}
	}
	seen := make(map[Ref]bool)
	for _, ref := range candidate.Members {
		if seen[ref] {
			return "INVALID_INPUT"
		}
		seen[ref] = true
		identity, exists := g.Identities[ref.ID]
		if ref.Kind == "rule_set" && ref.ID == candidate.ID {
			return "CYCLE_DETECTED"
		}
		if (ref.Kind != "rule_set" && ref.Kind != "rule_node") || !exists || identity.Kind != ref.Kind ||
			(identity.Missing && (prior == nil || !slices.Contains(prior.Members, ref))) {
			return "INVALID_REFERENCE"
		}
		if ref.Kind == "rule_set" && identity.Owner != "" && identity.Owner != candidate.Owner {
			return "OWNERSHIP_VIOLATION"
		}
	}
	visited := make(map[string]uint8)
	var visit func(string) bool
	visit = func(id string) bool {
		if visited[id] != 0 {
			return visited[id] == 1
		}
		visited[id] = 1
		set := g.Sets[id]
		if id == candidate.ID {
			set = candidate
		}
		for _, ref := range set.Members {
			if ref.Kind == "rule_set" && visit(ref.ID) {
				return true
			}
		}
		visited[id] = 2
		return false
	}
	if visit(candidate.ID) {
		return "CYCLE_DETECTED"
	}
	return ""
}

type RuleScope struct {
	Nodes         []RuleNode
	Missing       []Ref
	DNSApplicable bool
	Limited       bool
}

func (g RuleGraph) Expand(setID string) RuleScope {
	return g.ExpandWithBudget(setID, &ExpansionBudget{})
}

func (g RuleGraph) ExpandWithBudget(setID string, budget *ExpansionBudget) RuleScope {
	result := RuleScope{DNSApplicable: true}
	seen := make(map[Ref]bool)
	var visit func(Ref) bool
	visit = func(ref Ref) bool {
		if !budget.Take(1) {
			return false
		}
		if seen[ref] {
			return true
		}
		seen[ref] = true
		if ref.Kind == "rule_set" {
			if set, found := g.Sets[ref.ID]; found {
				for _, item := range set.Members {
					if !visit(item) {
						return false
					}
				}
				return true
			}
		} else if node, found := g.Nodes[ref.ID]; found {
			if !budget.Take(len(node.Atoms)) {
				return false
			}
			result.Nodes = append(result.Nodes, node)
			if node.Remote != nil && node.Remote.MatchKind != "domain" {
				result.DNSApplicable = false
			}
			for _, atom := range node.Atoms {
				if atom.Kind == "cidr" {
					result.DNSApplicable = false
				}
			}
			return true
		}
		result.Missing = append(result.Missing, ref)
		result.DNSApplicable = false
		return true
	}
	if !visit(Ref{Kind: "rule_set", ID: setID}) {
		return RuleScope{Limited: true}
	}
	return result
}

package resources

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

type Ref struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type Group struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Mode     string `json:"mode"`
	Members  []Ref  `json:"members"`
	Selected *Ref   `json:"selected,omitempty"`
}

type Identity struct {
	Kind    string
	Owner   string
	Missing bool
}

// WorkspaceCatalog holds live source, node, and connection-definition
// identities for validating and expanding self-contained configurations.
type WorkspaceCatalog struct {
	Identities  map[string]Identity
	SourceNodes map[string][]string
}

// GroupOptions carries the previously saved groups so unchanged historical
// member references stay valid after their target disappears.
type GroupOptions struct {
	Previous []Group
}

func ValidateEmbeddedGroups(catalog WorkspaceCatalog, groups []Group, options GroupOptions) ValidationResult {
	prevByID := make(map[string]Group, len(options.Previous))
	for _, g := range options.Previous {
		prevByID[g.ID] = g
	}
	groupMap := make(map[string]Group, len(groups))
	for index, g := range groups {
		path := indexedPath("groups", index)
		if g.ID == "" || groupMap[g.ID].ID != "" {
			return invalidIssue("INVALID_INPUT", path)
		}
		if strings.TrimSpace(g.Name) == "" || len(g.Name) > 160 || strings.ContainsFunc(g.Name, unicode.IsControl) {
			return invalidIssue("INVALID_INPUT", path+".name")
		}
		switch g.Mode {
		case "fixed", "select", "urltest":
		default:
			return invalidIssue("INVALID_INPUT", path+".mode")
		}
		if len(g.Members) > 1000 ||
			(g.Selected != nil && (g.Mode != "fixed" || !slices.Contains(g.Members, *g.Selected))) ||
			(g.Mode == "fixed" && len(g.Members) > 0 && g.Selected == nil) {
			return invalidIssue("INVALID_INPUT", path+".members")
		}
		groupMap[g.ID] = g
	}
	for index, g := range groups {
		path := indexedPath("groups", index)
		prev, hasPrev := prevByID[g.ID]
		seen := make(map[Ref]bool, len(g.Members))
		for memberIndex, member := range g.Members {
			memberPath := fmt.Sprintf("%s.members[%d]", path, memberIndex)
			if seen[member] {
				return refIssue("INVALID_INPUT", memberPath, member)
			}
			seen[member] = true
			switch member.Kind {
			case "builtin":
				if member.ID != "DIRECT" && member.ID != "REJECT" {
					return refIssue("INVALID_REFERENCE", memberPath, member)
				}
			case "group":
				if member.ID == g.ID {
					return refIssue("CYCLE_DETECTED", memberPath, member)
				}
				if _, ok := groupMap[member.ID]; !ok && (!hasPrev || !slices.Contains(prev.Members, member)) {
					return refIssue("INVALID_REFERENCE", memberPath, member)
				}
			case "node", "source":
				kind := map[string]string{"node": "proxy_node", "source": "source"}[member.Kind]
				identity, exists := catalog.Identities[member.ID]
				if exists && identity.Kind != kind {
					return refIssue("INVALID_REFERENCE", memberPath, member)
				}
				if (!exists || identity.Missing) && (!hasPrev || !slices.Contains(prev.Members, member)) {
					return refIssue("INVALID_REFERENCE", memberPath, member)
				}
			default:
				return refIssue("INVALID_REFERENCE", memberPath, member)
			}
		}
		if hasGroupCycle(groupMap, g.ID) {
			return refIssue("CYCLE_DETECTED", path, Ref{Kind: "group", ID: g.ID})
		}
	}
	return ValidationResult{}
}

func hasGroupCycle(groupMap map[string]Group, root string) bool {
	visited := make(map[string]uint8)
	var visit func(string) bool
	visit = func(id string) bool {
		if visited[id] != 0 {
			return visited[id] == 1
		}
		visited[id] = 1
		for _, member := range groupMap[id].Members {
			if member.Kind == "group" && visit(member.ID) {
				return true
			}
		}
		visited[id] = 2
		return false
	}
	return visit(root)
}

type Scope struct {
	Nodes   []string
	Groups  []string
	Sources []string
	Missing []Ref
	Empty   []Ref
	Limited bool `json:"-"`
}

func ExpandScope(catalog WorkspaceCatalog, config Configuration) Scope {
	members := slices.Clone(config.Scope)
	for _, group := range config.Groups {
		members = append(members, Ref{Kind: "group", ID: group.ID})
	}
	return expandRefs(catalog, config.Groups, members)
}

func expandRefs(catalog WorkspaceCatalog, groups []Group, members []Ref) Scope {
	groupMap := make(map[string]Group, len(groups))
	for _, g := range groups {
		groupMap[g.ID] = g
	}
	var result Scope
	usable := make(map[Ref]bool)
	var budget ExpansionBudget
	var visit func(Ref) (bool, bool)
	visit = func(ref Ref) (available, withinBudget bool) {
		if !budget.Take(1) {
			return false, false
		}
		if ref.Kind == "builtin" {
			return ref.ID == "DIRECT" || ref.ID == "REJECT", true
		}
		if available, seen := usable[ref]; seen {
			return available, true
		}
		usable[ref] = false
		switch ref.Kind {
		case "node":
			identity, exists := catalog.Identities[ref.ID]
			if !exists || identity.Missing || identity.Kind != "proxy_node" {
				result.Missing = append(result.Missing, ref)
				return false, true
			}
			result.Nodes = append(result.Nodes, ref.ID)
			available = true
		case "source":
			identity, exists := catalog.Identities[ref.ID]
			if !exists || identity.Missing || identity.Kind != "source" {
				result.Missing = append(result.Missing, ref)
				return false, true
			}
			result.Sources = append(result.Sources, ref.ID)
			for _, id := range catalog.SourceNodes[ref.ID] {
				found, withinBudget := visit(Ref{Kind: "node", ID: id})
				if !withinBudget {
					return false, false
				}
				available = available || found
			}
			if !available {
				result.Empty = append(result.Empty, ref)
			}
		case "group":
			group, exists := groupMap[ref.ID]
			if !exists {
				result.Missing = append(result.Missing, ref)
				return false, true
			}
			result.Groups = append(result.Groups, ref.ID)
			for _, member := range group.Members {
				found, withinBudget := visit(member)
				if !withinBudget {
					return false, false
				}
				available = available || found
			}
			if !available {
				result.Empty = append(result.Empty, ref)
			}
		default:
			result.Missing = append(result.Missing, ref)
			return false, true
		}
		usable[ref] = available
		return available, true
	}
	for _, member := range members {
		if _, withinBudget := visit(member); !withinBudget {
			return Scope{Limited: true}
		}
	}
	return result
}

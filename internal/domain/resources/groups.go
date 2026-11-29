package resources

import (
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
	Owner    string `json:"owner,omitempty"`
	Name     string `json:"name"`
	Mode     string `json:"mode"`
	Members  []Ref  `json:"members"`
	Selected *Ref   `json:"selected,omitempty"`
	Revision string `json:"revision"`
}

type Identity struct {
	Kind    string
	Owner   string
	Missing bool
}

type GroupGraph struct {
	Groups      map[string]Group
	Identities  map[string]Identity
	SourceNodes map[string][]string
}

type Issue struct {
	Code string
	Ref  Ref
}

func (g GroupGraph) Validate(candidate Group, previous *Group) *Issue {
	if strings.TrimSpace(candidate.Name) == "" || len(candidate.Name) > 160 || strings.ContainsFunc(candidate.Name, unicode.IsControl) {
		return &Issue{Code: "INVALID_INPUT"}
	}
	switch candidate.Mode {
	case "fixed", "select", "urltest":
	default:
		return &Issue{Code: "INVALID_INPUT"}
	}
	if len(candidate.Members) > 1000 || (candidate.Selected != nil &&
		(candidate.Mode != "fixed" || !slices.Contains(candidate.Members, *candidate.Selected))) ||
		(candidate.Mode == "fixed" && len(candidate.Members) > 0 && candidate.Selected == nil) {
		return &Issue{Code: "INVALID_INPUT"}
	}
	if candidate.Owner != "" {
		owner, found := g.Identities[candidate.Owner]
		if !found || owner.Missing || owner.Kind != "configuration" {
			return &Issue{Code: "OWNERSHIP_VIOLATION"}
		}
	}
	seen := make(map[Ref]bool)
	for _, member := range candidate.Members {
		if seen[member] {
			return &Issue{Code: "INVALID_INPUT", Ref: member}
		}
		seen[member] = true
		if member.Kind == "builtin" {
			if member.ID != "DIRECT" && member.ID != "REJECT" {
				return &Issue{Code: "INVALID_REFERENCE", Ref: member}
			}
			continue
		}
		identity, exists := g.Identities[member.ID]
		if member.Kind == "group" && member.ID == candidate.ID {
			return &Issue{Code: "CYCLE_DETECTED", Ref: member}
		}
		kind := map[string]string{"node": "proxy_node", "source": "source", "group": "proxy_group"}[member.Kind]
		if kind == "" || !exists || identity.Kind != kind {
			return &Issue{Code: "INVALID_REFERENCE", Ref: member}
		}
		if member.Kind == "group" && identity.Owner != "" && identity.Owner != candidate.Owner {
			return &Issue{Code: "OWNERSHIP_VIOLATION", Ref: member}
		}
		if identity.Missing && (previous == nil || !slices.Contains(previous.Members, member)) {
			return &Issue{Code: "INVALID_REFERENCE", Ref: member}
		}
	}
	if g.hasCycle(candidate.ID, candidate) {
		return &Issue{Code: "CYCLE_DETECTED", Ref: Ref{Kind: "group", ID: candidate.ID}}
	}
	return nil
}

func (g GroupGraph) hasCycle(root string, candidate Group) bool {
	visited := make(map[string]uint8)
	var visit func(string) bool
	visit = func(id string) bool {
		if visited[id] != 0 {
			return visited[id] == 1
		}
		visited[id] = 1
		group := g.Groups[id]
		if id == root {
			group = candidate
		}
		for _, member := range group.Members {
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

func (g GroupGraph) Expand(members []Ref) Scope {
	var result Scope
	seen := make(map[Ref]bool)
	var budget ExpansionBudget
	var visit func(Ref) bool
	visit = func(ref Ref) bool {
		if !budget.Take(1) {
			return false
		}
		if seen[ref] || ref.Kind == "builtin" {
			return true
		}
		seen[ref] = true
		identity, exists := g.Identities[ref.ID]
		if !exists || identity.Missing {
			result.Missing = append(result.Missing, ref)
			return true
		}
		switch ref.Kind {
		case "node":
			result.Nodes = append(result.Nodes, ref.ID)
		case "source":
			result.Sources = append(result.Sources, ref.ID)
			nodes := g.SourceNodes[ref.ID]
			if len(nodes) == 0 {
				result.Empty = append(result.Empty, ref)
			}
			for _, id := range nodes {
				if !visit(Ref{Kind: "node", ID: id}) {
					return false
				}
			}
		case "group":
			result.Groups = append(result.Groups, ref.ID)
			group := g.Groups[ref.ID]
			if len(group.Members) == 0 {
				result.Empty = append(result.Empty, ref)
			}
			for _, member := range group.Members {
				if !visit(member) {
					return false
				}
			}
		}
		return true
	}
	for _, member := range members {
		if !visit(member) {
			return Scope{Limited: true}
		}
	}
	return result
}

func (g GroupGraph) GroupDependents(id string) []string {
	var result []string
	for key, group := range g.Groups {
		if slices.Contains(group.Members, Ref{Kind: "group", ID: id}) {
			result = append(result, key)
		}
	}
	slices.Sort(result)
	return result
}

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
		identity, exists := g.Identities[ref.ID]
		if !exists || identity.Missing {
			result.Missing = append(result.Missing, ref)
			return false, true
		}
		switch ref.Kind {
		case "node":
			result.Nodes = append(result.Nodes, ref.ID)
			available = true
		case "source":
			result.Sources = append(result.Sources, ref.ID)
			for _, id := range g.SourceNodes[ref.ID] {
				found, withinBudget := visit(Ref{Kind: "node", ID: id})
				if !withinBudget {
					return false, false
				}
				available = available || found
			}
		case "group":
			result.Groups = append(result.Groups, ref.ID)
			for _, member := range g.Groups[ref.ID].Members {
				found, withinBudget := visit(member)
				if !withinBudget {
					return false, false
				}
				available = available || found
			}
		}
		if !available && (ref.Kind == "source" || ref.Kind == "group") {
			result.Empty = append(result.Empty, ref)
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

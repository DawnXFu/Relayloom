package generation

import (
	"slices"
	"strings"

	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

// Definition contains connection secrets and stays inside the Go host.
type Definition struct {
	ID         string
	Name       string
	Connection source.Connection
}

type Node struct {
	ID          string
	Definitions []Definition
	Conflict    bool
}

type Selection struct {
	NodeID     string
	Definition Definition
	Reason     string
}

type Diagnostic struct {
	Code      string `json:"code"`
	SubjectID string `json:"subjectId"`
	TargetID  string `json:"targetId"`
	Field     string `json:"field"`
}

type Snapshot struct {
	Target resources.Target
	Nodes  []Selection
}

// Resolve selects exactly one representable definition per effective logical node.
func Resolve(config resources.Configuration, target resources.Target, scope resources.Scope, nodes map[string]Node,
	previous map[string]string, compatible func(source.Connection) bool) (Snapshot, []Diagnostic) {
	snapshot := Snapshot{Target: target}
	issues := []Diagnostic{}
	report := func(code, subject, field string) {
		issues = append(issues, Diagnostic{Code: code, SubjectID: subject, TargetID: target.ID, Field: field})
	}
	if scope.Limited {
		report(resources.ExpansionLimit, config.ID, "scope")
		return snapshot, issues
	}
	for _, missing := range scope.Missing {
		report("MISSING_REFERENCE", missing.ID, "scope")
	}
	if len(scope.Nodes) == 0 {
		report("EMPTY_NODE_SCOPE", config.ID, "scope")
	}
	preferred := make(map[string]string)
	for _, item := range config.ConnectionPreferences {
		if item.TargetID == target.ID {
			preferred[item.NodeID] = item.DefinitionID
		}
	}
	for _, id := range scope.Nodes {
		node := nodes[id]
		if node.Conflict {
			report("IDENTITY_CONFLICT", id, "scope")
			continue
		}
		if manual := preferred[id]; manual != "" {
			index := slices.IndexFunc(node.Definitions, func(d Definition) bool { return d.ID == manual })
			if index < 0 || !compatible(node.Definitions[index].Connection) {
				report("MANUAL_DEFINITION_INCOMPATIBLE", manual, "connectionPreferences")
				continue
			}
			snapshot.Nodes = append(snapshot.Nodes, Selection{NodeID: id, Definition: node.Definitions[index], Reason: "manual"})
			continue
		}
		var winner Definition
		reason := "stable_id"
		for _, candidate := range node.Definitions {
			if !compatible(candidate.Connection) {
				continue
			}
			if candidate.ID == previous[id] {
				winner, reason = candidate, "previous"
				break
			}
			if winner.ID == "" || strings.Compare(candidate.ID, winner.ID) < 0 {
				winner = candidate
			}
		}
		if winner.ID == "" {
			report("TARGET_INCOMPATIBLE", id, "scope")
			continue
		}
		snapshot.Nodes = append(snapshot.Nodes, Selection{NodeID: id, Definition: winner, Reason: reason})
	}
	return snapshot, issues
}

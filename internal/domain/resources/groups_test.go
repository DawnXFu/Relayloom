package resources

import (
	"slices"
	"testing"
)

func TestGroupValidationAndDynamicScope(t *testing.T) {
	node := Ref{Kind: "node", ID: "node"}
	missing := Ref{Kind: "node", ID: "missing"}
	source := Ref{Kind: "source", ID: "source"}
	child := Ref{Kind: "group", ID: "child"}
	root := Ref{Kind: "group", ID: "root"}
	graph := GroupGraph{
		Identities: map[string]Identity{
			"node": {Kind: "proxy_node"}, "other": {Kind: "proxy_node"}, "missing": {Kind: "proxy_node", Missing: true},
			"source": {Kind: "source"}, "child": {Kind: "proxy_group"}, "root": {Kind: "proxy_group"},
			"private": {Kind: "proxy_group", Owner: "config"},
		},
		Groups: map[string]Group{
			"child": {ID: "child", Name: "Child", Mode: "select", Members: []Ref{node, root}},
		},
		SourceNodes: map[string][]string{"source": {"node", "other"}},
	}
	group := Group{ID: "root", Name: "Root", Mode: "select", Members: []Ref{node, source, child}}
	if issue := graph.Validate(group, nil); issue == nil || issue.Code != "CYCLE_DETECTED" {
		t.Fatalf("cycle result: %+v", issue)
	}
	graph.Groups["child"] = Group{ID: "child", Name: "Child", Mode: "select", Members: []Ref{node}}
	if issue := graph.Validate(group, nil); issue != nil {
		t.Fatalf("unexpected issue: %+v", issue)
	}
	graph.Groups["root"] = group
	if scope := graph.Expand([]Ref{root, missing}); !slices.Equal(scope.Nodes, []string{"node", "other"}) || !slices.Equal(scope.Missing, []Ref{missing}) {
		t.Fatalf("scope: %+v", scope)
	}
	group.Members = append(group.Members, Ref{Kind: "group", ID: "private"})
	if issue := graph.Validate(group, nil); issue == nil || issue.Code != "OWNERSHIP_VIOLATION" {
		t.Fatalf("ownership result: %+v", issue)
	}
	group.Members = []Ref{missing}
	if issue := graph.Validate(group, nil); issue == nil || issue.Code != "INVALID_REFERENCE" {
		t.Fatalf("new missing reference result: %+v", issue)
	}
	if issue := graph.Validate(group, &group); issue != nil {
		t.Fatalf("retaining an existing missing reference failed: %+v", issue)
	}
}

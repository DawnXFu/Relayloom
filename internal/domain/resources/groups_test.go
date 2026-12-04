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
	catalog := WorkspaceCatalog{
		Identities: map[string]Identity{
			"node":    {Kind: "proxy_node"},
			"other":   {Kind: "proxy_node"},
			"missing": {Kind: "proxy_node", Missing: true},
			"source":  {Kind: "source"},
		},
		SourceNodes: map[string][]string{"source": {"node", "other"}},
	}
	cyclicGroups := []Group{
		{ID: "child", Name: "Child", Mode: "select", Members: []Ref{node, root}},
		{ID: "root", Name: "Root", Mode: "select", Members: []Ref{node, source, child}},
	}
	if result := ValidateEmbeddedGroups(catalog, cyclicGroups, GroupOptions{}); result.OK() || result.Code() != "CYCLE_DETECTED" {
		t.Fatalf("cycle result: %+v", result)
	}
	validGroups := []Group{
		{ID: "child", Name: "Child", Mode: "select", Members: []Ref{node}},
		{ID: "root", Name: "Root", Mode: "select", Members: []Ref{node, source, child}},
	}
	if result := ValidateEmbeddedGroups(catalog, validGroups, GroupOptions{}); !result.OK() {
		t.Fatalf("unexpected issue: %+v", result)
	}
	if scope := expandRefs(catalog, validGroups, []Ref{root, missing}); !slices.Equal(scope.Nodes, []string{"node", "other"}) || !slices.Equal(scope.Missing, []Ref{missing}) {
		t.Fatalf("scope: %+v", scope)
	}
	missingGroups := []Group{
		{ID: "root", Name: "Root", Mode: "select", Members: []Ref{missing}},
	}
	if result := ValidateEmbeddedGroups(catalog, missingGroups, GroupOptions{}); result.OK() || result.Code() != "INVALID_REFERENCE" {
		t.Fatalf("new missing reference result: %+v", result)
	}
	if result := ValidateEmbeddedGroups(catalog, missingGroups, GroupOptions{Previous: missingGroups}); !result.OK() {
		t.Fatalf("retaining an existing missing reference failed: %+v", result)
	}
	missingChildGroup := []Group{
		{ID: "root", Name: "Root", Mode: "select", Members: []Ref{child}},
	}
	if result := ValidateEmbeddedGroups(catalog, missingChildGroup, GroupOptions{}); result.OK() || result.Code() != "INVALID_REFERENCE" {
		t.Fatalf("new missing child group result: %+v", result)
	}
	if result := ValidateEmbeddedGroups(catalog, missingChildGroup, GroupOptions{Previous: validGroups}); !result.OK() {
		t.Fatalf("retaining an existing missing child group reference failed: %+v", result)
	}
}

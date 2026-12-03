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
	if issue := ValidateEmbeddedGroups(catalog, cyclicGroups, nil); issue == nil || issue.Code != "CYCLE_DETECTED" {
		t.Fatalf("cycle result: %+v", issue)
	}
	validGroups := []Group{
		{ID: "child", Name: "Child", Mode: "select", Members: []Ref{node}},
		{ID: "root", Name: "Root", Mode: "select", Members: []Ref{node, source, child}},
	}
	if issue := ValidateEmbeddedGroups(catalog, validGroups, nil); issue != nil {
		t.Fatalf("unexpected issue: %+v", issue)
	}
	if scope := expandRefs(catalog, validGroups, []Ref{root, missing}); !slices.Equal(scope.Nodes, []string{"node", "other"}) || !slices.Equal(scope.Missing, []Ref{missing}) {
		t.Fatalf("scope: %+v", scope)
	}
	missingGroups := []Group{
		{ID: "root", Name: "Root", Mode: "select", Members: []Ref{missing}},
	}
	if issue := ValidateEmbeddedGroups(catalog, missingGroups, nil); issue == nil || issue.Code != "INVALID_REFERENCE" {
		t.Fatalf("new missing reference result: %+v", issue)
	}
	if issue := ValidateEmbeddedGroups(catalog, missingGroups, missingGroups); issue != nil {
		t.Fatalf("retaining an existing missing reference failed: %+v", issue)
	}
	missingChildGroup := []Group{
		{ID: "root", Name: "Root", Mode: "select", Members: []Ref{child}},
	}
	if issue := ValidateEmbeddedGroups(catalog, missingChildGroup, nil); issue == nil || issue.Code != "INVALID_REFERENCE" {
		t.Fatalf("new missing child group result: %+v", issue)
	}
	if issue := ValidateEmbeddedGroups(catalog, missingChildGroup, validGroups); issue != nil {
		t.Fatalf("retaining an existing missing child group reference failed: %+v", issue)
	}
}

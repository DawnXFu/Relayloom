package source

import (
	"strconv"
	"testing"
)

func TestSourceReconciliationAnchorsAndConflicts(t *testing.T) {
	next := 0
	allocate := func() (string, error) {
		next++
		return strconv.Itoa(next), nil
	}
	match := func(prior IdentityState, rows ...Observation) Reconciliation {
		t.Helper()
		result, err := Reconcile(prior, rows, allocate)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	a := Observation{EntryID: "one", Index: 1, Name: "first", Fingerprint: "a"}
	b := Observation{EntryID: "two", Index: 1, Name: "second", Fingerprint: "b"}
	prior := match(IdentityState{}, a, b)
	if prior.Added != 2 || prior.Links[0].NodeID == prior.Links[1].NodeID {
		t.Fatal("different nodes collapsed")
	}
	renamed := a
	renamed.Name = "new"
	duplicate := renamed
	duplicate.EntryID = "two"
	updated := match(prior.State, renamed, duplicate, b)
	if updated.Conflicts != 0 || updated.Changed != 0 ||
		updated.Links[0].NodeID != prior.Links[0].NodeID ||
		updated.Links[0].DefinitionID != updated.Links[1].DefinitionID {
		t.Fatal("equivalent connection did not retain a single stable identity")
	}
	bridge := renamed
	bridge.Name = b.Name
	conflicted := match(updated.State, renamed, bridge, b)
	if conflicted.Conflicts != 3 || conflicted.Links[0].NodeID == conflicted.Links[2].NodeID {
		t.Fatal("transitive conflict changed previously distinct anchors")
	}
	reduced := match(updated.State, b)
	revived := match(reduced.State, a, b)
	if reduced.Removed != 1 || revived.Added != 1 || revived.Links[0].NodeID != prior.Links[0].NodeID {
		t.Fatal("disappearance did not preserve the historical identity")
	}
}

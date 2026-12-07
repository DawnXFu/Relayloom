package shared

import (
	"reflect"
	"testing"
)

func TestAllocateNamesKeepsReadableUniqueNamesIndependentOfOrder(t *testing.T) {
	requests := []NameRequest{
		{Key: "node/n3", Raw: "日本,02#test&x\nline"},
		{Key: "node/n1", Raw: "香港 01"},
		{Key: "node/n2", Raw: "香港 01"},
		{Key: "node/n4", Raw: "   ", Fallback: "node-n4"},
	}
	options := NameOptions{Forbidden: `,#&"`, MaxRunes: 120}
	first := AllocateNames(requests, options)
	reordered := []NameRequest{requests[2], requests[0], requests[3], requests[1]}
	second := AllocateNames(reordered, options)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("name allocation depends on request order:\n%v\n%v", first, second)
	}
	if first["node/n3"] != "日本 02 test x line" {
		t.Fatalf("readable punctuation/unicode was not preserved: %q", first["node/n3"])
	}
	if first["node/n1"] != "香港 01 (n1)" || first["node/n2"] != "香港 01 (n2)" {
		t.Fatalf("duplicate names did not get stable suffixes: %v", first)
	}
	if first["node/n4"] != "node-n4" {
		t.Fatalf("empty name did not fall back to its stable tag: %q", first["node/n4"])
	}
}

func TestAllocateNamesKeepsPunctuationTheTargetAllows(t *testing.T) {
	names := AllocateNames([]NameRequest{
		{Key: "node/n1", Raw: "A,B: C&D \"E\""},
	}, NameOptions{})
	if names["node/n1"] != "A,B: C&D \"E\"" {
		t.Fatalf("JSON-safe punctuation was stripped: %q", names["node/n1"])
	}
}

func TestAllocateNamesReservesTargetNames(t *testing.T) {
	names := AllocateNames([]NameRequest{
		{Key: "group/g1", Raw: "DIRECT"},
		{Key: "rule/r1", Raw: "dns-keyword-2"},
	}, NameOptions{
		Reserved:   []string{"direct"},
		ReservedFn: inlineName,
	})
	if names["group/g1"] != "DIRECT (g1)" {
		t.Fatalf("reserved builtin name was reused: %q", names["group/g1"])
	}
	if names["rule/r1"] == "dns-keyword-2" {
		t.Fatalf("inline provider namespace was reused: %q", names["rule/r1"])
	}
}

func inlineName(name string) bool {
	// Mirrors Mihomo's dns-keyword-<n> inline provider tags.
	if len(name) < len("dns-keyword-0") {
		return false
	}
	for i := len("dns-keyword-"); i < len(name); i++ {
		if name[i] < '0' || name[i] > '9' {
			return false
		}
	}
	return name[:len("dns-keyword-")] == "dns-keyword-"
}

func TestAllocateNamesDisambiguatesCollidingShortTokensWithinBounds(t *testing.T) {
	names := AllocateNames([]NameRequest{
		{Key: "node/a.b", Raw: "Same"},
		{Key: "node/a_b", Raw: "Same"},
	}, NameOptions{MaxRunes: 12, MaxBytes: 12})
	first, second := names["node/a.b"], names["node/a_b"]
	if first == second || first == "" || second == "" {
		t.Fatalf("colliding short tokens were not disambiguated: %v", names)
	}
	for key, name := range names {
		if len([]rune(name)) > 12 || len(name) > 12 {
			t.Fatalf("%s exceeded limits after disambiguation: %q", key, name)
		}
	}
	// Reversing the request order must keep each key bound to the same name.
	reordered := AllocateNames([]NameRequest{
		{Key: "node/a_b", Raw: "Same"},
		{Key: "node/a.b", Raw: "Same"},
	}, NameOptions{MaxRunes: 12, MaxBytes: 12})
	if reordered["node/a.b"] != first || reordered["node/a_b"] != second {
		t.Fatalf("disambiguation depends on request order: %v %v", names, reordered)
	}
}

func TestAllocateNamesBoundsRunesAndBytes(t *testing.T) {
	long := ""
	for range 200 {
		long += "香港"
	}
	names := AllocateNames([]NameRequest{
		{Key: "node/long", Raw: long},
		{Key: "node/dup1", Raw: long},
		{Key: "node/dup2", Raw: long},
	}, NameOptions{MaxRunes: 40, MaxBytes: 30})
	for key, name := range names {
		if len([]rune(name)) > 40 || len(name) > 30 {
			t.Fatalf("%s exceeded limits: %d runes, %d bytes", key, len([]rune(name)), len(name))
		}
	}
}

package resources

import "testing"

func TestRuleFileAndDNSApplicability(t *testing.T) {
	atoms, err := ParseRuleFile("# generated fixture\nDOMAIN-SUFFIX,example.test\nIP-CIDR6,2001:db8::/32\n")
	if err != nil || len(atoms) != 2 {
		t.Fatalf("rules: %v, %v", atoms, err)
	}
	if _, err := ParseRuleFile("IP-CIDR6,192.0.2.0/24"); err == nil {
		t.Fatal("accepted wrong address family")
	}
	set := RuleSet{ID: "set", Name: "Import", SourceKind: "file", Atoms: atoms}
	if code := ValidateRuleSet(set); code != "" {
		t.Fatal(code)
	}
	graph := RuleGraph{Sets: map[string]RuleSet{set.ID: set}}
	if result := graph.Expand(set.ID); result.Missing || result.Limited || result.Set.DNSApplicable() {
		t.Fatalf("resolved rules: %+v", result)
	}
	if !graph.Expand("unknown").Missing {
		t.Fatal("missing rule set was not reported")
	}
	if code := ValidateRuleSet(RuleSet{Name: "Unknown", SourceKind: "unknown"}); code != "INVALID_INPUT" {
		t.Fatal(code)
	}
}

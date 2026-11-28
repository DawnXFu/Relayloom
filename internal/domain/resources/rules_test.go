package resources

import "testing"

func TestRuleFileAndNestedDNSApplicability(t *testing.T) {
	atoms, err := ParseRuleFile("# generated fixture\nDOMAIN-SUFFIX,example.test\nIP-CIDR6,2001:db8::/32\n")
	if err != nil || len(atoms) != 2 {
		t.Fatalf("rules: %v, %v", atoms, err)
	}
	if _, err := ParseRuleFile("IP-CIDR6,192.0.2.0/24"); err == nil {
		t.Fatal("accepted wrong address family")
	}
	node := RuleNode{ID: "node", Name: "Import", SourceKind: "file", Atoms: atoms}
	if code := ValidateRuleNode(node); code != "" {
		t.Fatal(code)
	}
	graph := RuleGraph{
		Nodes: map[string]RuleNode{"node": node},
		Sets: map[string]RuleSet{
			"child": {ID: "child", Members: []Ref{{Kind: "rule_node", ID: "node"}}},
			"root":  {ID: "root", Members: []Ref{{Kind: "rule_set", ID: "child"}, {Kind: "rule_node", ID: "node"}}},
		},
	}
	if result := graph.Expand("root"); len(result.Nodes) != 1 || result.DNSApplicable || len(result.Missing) != 0 {
		t.Fatalf("expanded rules: %+v", result)
	}
	if code := ValidateRuleNode(RuleNode{Name: "Preset", SourceKind: "preset"}); code != "PRESET_LICENSE_REQUIRED" {
		t.Fatal(code)
	}
}

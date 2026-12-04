package resources

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRuleFileAndDNSApplicability(t *testing.T) {
	atoms, err := ParseRuleFile("# generated fixture\nDOMAIN-SUFFIX,example.test\nIP-CIDR6,2001:db8::/32\n")
	if err != nil || len(atoms) != 2 {
		t.Fatalf("rules: %v, %v", atoms, err)
	}
	if _, err := ParseRuleFile("IP-CIDR6,192.0.2.0/24"); err == nil {
		t.Fatal("accepted wrong address family")
	}
	set := RuleSet{ID: "set", Name: "Import", SourceKind: "file", Atoms: atoms}
	if result := ValidateRuleSet(set); !result.OK() {
		t.Fatal(result)
	}
	if set.DNSApplicable() {
		t.Fatal("expected IP-CIDR6 rule set not to be DNS applicable")
	}
	if result := ValidateRuleSet(RuleSet{Name: "Unknown", SourceKind: "unknown"}); result.Code() != "INVALID_INPUT" {
		t.Fatal(result)
	}
}

// TestPolicyNameTruncatesAtRuneBoundary pins the 160-byte policy name limit:
// truncation must never split a multi-byte rune, must keep the suffix intact,
// and must honor the exact-limit and over-limit boundaries.
func TestPolicyNameTruncatesAtRuneBoundary(t *testing.T) {
	const limit = 160
	tests := []struct {
		name       string
		base       string
		suffix     string
		wantPrefix int
		wantLen    int
	}{
		{
			name:       "cut inside three-byte rune",
			base:       strings.Repeat("a", 158) + "汉" + "tail",
			suffix:     "",
			wantPrefix: 158,
			wantLen:    158,
		},
		{
			name:       "cut inside three-byte rune with routing suffix",
			base:       strings.Repeat("a", 150) + "汉" + "tail",
			suffix:     " Routing",
			wantPrefix: 150,
			wantLen:    158,
		},
		{
			name:       "cut inside two-byte rune",
			base:       strings.Repeat("a", 159) + "é" + "tail",
			suffix:     "",
			wantPrefix: 159,
			wantLen:    159,
		},
		{
			name:       "cut inside four-byte rune",
			base:       strings.Repeat("a", 158) + "😀" + "tail",
			suffix:     "",
			wantPrefix: 158,
			wantLen:    158,
		},
		{
			name:       "all multibyte base cut mid rune",
			base:       strings.Repeat("测", 60),
			suffix:     "",
			wantPrefix: 159,
			wantLen:    159,
		},
		{
			name:       "rune boundary exactly at cut",
			base:       strings.Repeat("a", 157) + "汉" + "z",
			suffix:     "",
			wantPrefix: 160,
			wantLen:    160,
		},
		{
			name:       "base exactly at limit",
			base:       strings.Repeat("a", limit),
			suffix:     "",
			wantPrefix: limit,
			wantLen:    limit,
		},
		{
			name:       "base over limit",
			base:       strings.Repeat("a", limit+1),
			suffix:     "",
			wantPrefix: limit,
			wantLen:    limit,
		},
		{
			name:       "base and suffix exactly at limit",
			base:       strings.Repeat("a", limit-len(" Routing")),
			suffix:     " Routing",
			wantPrefix: limit - len(" Routing"),
			wantLen:    limit,
		},
		{
			name:       "ascii cut with routing suffix",
			base:       strings.Repeat("a", 170),
			suffix:     " Routing",
			wantPrefix: limit - len(" Routing"),
			wantLen:    limit,
		},
		{
			name:       "short base keeps suffix",
			base:       "cfg",
			suffix:     " Routing",
			wantPrefix: 3,
			wantLen:    3 + len(" Routing"),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := PolicyName(test.base, test.suffix)
			if !utf8.ValidString(got) {
				t.Fatalf("PolicyName(%q, %q) = %q is not valid UTF-8", test.base, test.suffix, got)
			}
			if len(got) != test.wantLen {
				t.Fatalf("PolicyName(%q, %q) = %q has %d bytes, want %d", test.base, test.suffix, got, len(got), test.wantLen)
			}
			if len(got) > limit {
				t.Fatalf("PolicyName(%q, %q) = %q exceeds %d bytes", test.base, test.suffix, got, limit)
			}
			if !strings.HasSuffix(got, test.suffix) {
				t.Fatalf("PolicyName(%q, %q) = %q lost the suffix", test.base, test.suffix, got)
			}
			prefix := got[:len(got)-len(test.suffix)]
			if prefix != test.base[:test.wantPrefix] {
				t.Fatalf("PolicyName(%q, %q) kept %q, want prefix %q", test.base, test.suffix, prefix, test.base[:test.wantPrefix])
			}
			if !utf8.ValidString(prefix) {
				t.Fatalf("PolicyName(%q, %q) left a partial rune in %q", test.base, test.suffix, prefix)
			}
		})
	}
}

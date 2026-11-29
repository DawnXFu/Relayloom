package sourceinput

import (
	"bytes"
	"testing"
)

const budgetFixtureURI = "ss://aes-128-gcm:synthetic-fixture@127.0.0.1:4347#fixture\n"

func TestInputAndRecordBudgets(t *testing.T) {
	n := bytes.Repeat([]byte(budgetFixtureURI), 10_000)
	if got := Parse(n); !got.Usable || len(got.Records) != 10_000 {
		t.Fatalf("exact record limit rejected: code=%q count=%d", got.Code, len(got.Records))
	}
	if got := Parse(append(n, budgetFixtureURI...)); got.Code != "RECORD_LIMIT" || got.Usable || len(got.Records) != 0 {
		t.Fatalf("over record limit returned a partial result: code=%q count=%d", got.Code, len(got.Records))
	}
	const max = 8 << 20
	input := bytes.Repeat([]byte(" "), max+1)
	copy(input, budgetFixtureURI)
	if got := Parse(input[:max]); !got.Usable || len(got.Records) != 1 {
		t.Fatalf("exact byte limit rejected: code=%q count=%d", got.Code, len(got.Records))
	}
	if got := Parse(input); got.Code != "INPUT_LIMIT" || got.Usable || len(got.Raw) != 0 {
		t.Fatalf("over byte limit returned an input snapshot: code=%q bytes=%d", got.Code, len(got.Raw))
	}
}

func BenchmarkParseBudget(b *testing.B) {
	input := bytes.Repeat([]byte(budgetFixtureURI), 10_000)
	b.SetBytes(int64(len(input)))
	for b.Loop() {
		if got := Parse(input); !got.Usable || len(got.Records) != 10_000 {
			b.Fatal("synthetic input did not parse")
		}
	}
}

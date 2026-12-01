package probe

import (
	"context"
	"testing"

	detectionapp "relayloom/internal/application/detection"
	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/source"
)

func TestProbeBatchReportsEveryInputWithoutKernel(t *testing.T) {
	targets := []detectionapp.ProbeTarget{
		{Connection: source.Connection{Protocol: "ss", Port: 8001}, Endpoint: detection.Endpoint{ID: "a", TCPURL: "https://example.invalid"}},
		{Connection: source.Connection{Protocol: "ss", Port: 8002}, Endpoint: detection.Endpoint{ID: "b", TCPURL: "https://example.invalid"}},
	}
	var streamed []int
	var streamedResults []detection.Result
	results := (Runner{}).ProbeBatch(context.Background(), targets, func(index int, result detection.Result) {
		streamed = append(streamed, index)
		streamedResults = append(streamedResults, result)
	})
	if len(results) != len(targets) {
		t.Fatalf("got %d results for %d targets", len(results), len(targets))
	}
	if len(streamed) != len(targets) {
		t.Fatalf("callback saw %d of %d results", len(streamed), len(targets))
	}
	for i, result := range results {
		if result.Reason != "KERNEL_NOT_CONFIGURED" || result.TCPState != detection.Indeterminate {
			t.Fatalf("target %d was not marked missing-kernel: %+v", i, result)
		}
		if streamed[i] != i || streamedResults[i].Reason != "KERNEL_NOT_CONFIGURED" {
			t.Fatalf("target %d was not streamed with its missing-kernel result: %+v", i, streamedResults[i])
		}
	}
	single := (Runner{}).Probe(context.Background(), targets[0].Connection, targets[0].Endpoint)
	if single.Reason != "KERNEL_NOT_CONFIGURED" {
		t.Fatalf("single probe changed behavior: %+v", single)
	}
	if empty := (Runner{}).ProbeBatch(context.Background(), nil, nil); len(empty) != 0 {
		t.Fatalf("empty batch returned %d results", len(empty))
	}
}

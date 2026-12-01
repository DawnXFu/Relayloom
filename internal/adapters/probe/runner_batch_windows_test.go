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
	var reported int
	issue := (Runner{}).ProbeBatch(context.Background(), targets, func(index int, result detection.Result) {
		if index != reported || result.Reason != "KERNEL_NOT_CONFIGURED" || result.TCPState != detection.Indeterminate {
			t.Errorf("unexpected result for target %d: %+v", index, result)
		}
		reported++
	})
	if issue != "KERNEL_NOT_CONFIGURED" || reported != len(targets) {
		t.Fatalf("issue %q, reported %d of %d targets", issue, reported, len(targets))
	}
	if issue := (Runner{}).ProbeBatch(context.Background(), nil, nil); issue != "" {
		t.Fatalf("empty batch reported %q", issue)
	}
}

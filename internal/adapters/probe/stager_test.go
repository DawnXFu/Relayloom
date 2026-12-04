package probe

import (
	"context"
	"errors"
	"time"
)

// stubStager stands in for the kernel-backed stager. The zero value reports a
// refused staging, which is the state a machine without an approved kernel is
// in; tests that need a started process supply their own start function.
type stubStager struct {
	judgment string
	start    func(ctx context.Context, home, executable string, args ...string) (Process, error)
}

func (s stubStager) WithApprovedBinary(_ context.Context, _ func(context.Context, string, string) error) []Judgment {
	if s.judgment == "" {
		return nil
	}
	return []Judgment{{Code: s.judgment}}
}

func (s stubStager) WithApprovedBinaryTimeout(ctx context.Context, _ time.Duration, operation func(context.Context, string, string) error) []Judgment {
	return s.WithApprovedBinary(ctx, operation)
}

func (s stubStager) StartIsolated(ctx context.Context, home, executable string, args ...string) (Process, error) {
	if s.start == nil {
		return nil, errors.New("probe: no kernel stager configured")
	}
	return s.start(ctx, home, executable, args...)
}

package probe

import (
	"context"
	"time"
)

// Stager is the narrow port to the checking kernel: it approves and stages one
// kernel copy per batch and starts that copy under process isolation. The
// assembly layer injects the implementation, so this adapter never imports the
// kernel infrastructure it drives.
type Stager interface {
	// WithApprovedBinary runs operation against a verified kernel copy.
	WithApprovedBinary(ctx context.Context, operation func(context.Context, string, string) error) []Judgment
	// WithApprovedBinaryTimeout is WithApprovedBinary with a wider staging
	// window for a long batch.
	WithApprovedBinaryTimeout(ctx context.Context, timeout time.Duration, operation func(context.Context, string, string) error) []Judgment
	// StartIsolated launches the staged executable inside home under a job
	// object so the batch can reap it.
	StartIsolated(ctx context.Context, home, executable string, args ...string) (Process, error)
}

// Judgment is the reason staging refused to hand over a kernel.
type Judgment struct{ Code string }

// Process is one started kernel process.
type Process interface {
	Wait() error
	Close() error
}

package desktop

import (
	"context"
	"time"

	"relayloom/internal/adapters/probe"
	"relayloom/internal/infrastructure/kernel"
)

// kernelStager binds the probe adapter's Stager port to the kernel validator.
// It is the assembly half of that port: the adapter declares the interface, the
// desktop service layer supplies the infrastructure implementation.
type kernelStager struct{ validator *kernel.Validator }

func newKernelStager(validator *kernel.Validator) kernelStager {
	return kernelStager{validator: validator}
}

func (k kernelStager) WithApprovedBinary(ctx context.Context, operation func(context.Context, string, string) error) []probe.Judgment {
	return judgments(k.validator.WithApprovedBinary(ctx, operation))
}

func (k kernelStager) WithApprovedBinaryTimeout(ctx context.Context, timeout time.Duration, operation func(context.Context, string, string) error) []probe.Judgment {
	return judgments(k.validator.WithApprovedBinaryTimeout(ctx, timeout, operation))
}

func (k kernelStager) StartIsolated(ctx context.Context, home, executable string, args ...string) (probe.Process, error) {
	job, err := kernel.StartIsolated(ctx, kernel.Command(ctx, home, executable, args...), 1)
	if err != nil {
		return nil, err
	}
	return job, nil
}

func judgments(diagnostics []kernel.Diagnostic) []probe.Judgment {
	if len(diagnostics) == 0 {
		return nil
	}
	out := make([]probe.Judgment, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		out = append(out, probe.Judgment{Code: diagnostic.Code})
	}
	return out
}

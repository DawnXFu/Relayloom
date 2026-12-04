package detection

import (
	"context"

	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/source"
)

// ProbeTarget is one connection/endpoint pair inside a detection task.
type ProbeTarget struct {
	Connection source.Connection
	Endpoint   detection.Endpoint
}

type ProbeRunner interface {
	// ProbeBatch reports each completed target synchronously, once, in input
	// order. Cancellation may leave targets unreported. A non-empty return
	// value describes a batch-level failure such as kernel validation.
	ProbeBatch(ctx context.Context, targets []ProbeTarget, report func(int, detection.Result)) string
}

type Task = detection.Task

type Request = detection.Request

type Inputs = detection.Inputs

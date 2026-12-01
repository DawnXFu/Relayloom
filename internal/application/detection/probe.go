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

type Task struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Scope       string   `json:"scope,omitempty"`
	SubjectID   string   `json:"subjectId,omitempty"`
	State       string   `json:"state"`
	Progress    int      `json:"progress"`
	Total       int      `json:"total"`
	StartedAt   string   `json:"startedAt,omitempty"`
	FinishedAt  string   `json:"finishedAt,omitempty"`
	Reason      string   `json:"reason,omitempty"`
	Diagnostics []string `json:"diagnostics"`
}

type Request struct {
	Scope       string   `json:"scope"`
	SubjectID   string   `json:"subjectId,omitempty"`
	EndpointIDs []string `json:"endpointIds,omitempty"`
	RequestID   string   `json:"requestId"`
}

type Inputs struct {
	Request     Request
	Definitions []detection.Definition
	Endpoints   []detection.Endpoint
}

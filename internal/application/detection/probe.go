package detection

import (
	"context"

	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/source"
)

type ProbeRunner interface {
	Probe(context.Context, source.Connection, detection.Endpoint) detection.Result
}

// ProbeTarget is one connection/endpoint pair inside a detection task.
type ProbeTarget struct {
	Connection source.Connection
	Endpoint   detection.Endpoint
}

// BatchProbeRunner is an optional extension. A runner that implements it can
// validate and stage the external kernel once for the whole task instead of
// copying and hashing it for every single probe.
type BatchProbeRunner interface {
	// ProbeBatch runs targets in order and calls each as soon as one probe
	// finishes (each may be nil), so callers can persist progress live.
	ProbeBatch(context.Context, []ProbeTarget, func(int, detection.Result)) []detection.Result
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

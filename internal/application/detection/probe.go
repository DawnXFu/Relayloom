package detection

import (
	"context"

	"relayloom/internal/domain/detection"
	"relayloom/internal/domain/source"
)

type ProbeRunner interface {
	Probe(context.Context, source.Connection, detection.Endpoint) detection.Result
}

type Task struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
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

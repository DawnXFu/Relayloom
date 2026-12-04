package detection

// Task is the persisted detection job record. It lives in the domain layer so
// storage code can read and write tasks without importing the application
// layer.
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

// Request identifies the endpoints a detection task should probe.
type Request struct {
	Scope       string   `json:"scope"`
	SubjectID   string   `json:"subjectId,omitempty"`
	EndpointIDs []string `json:"endpointIds,omitempty"`
	RequestID   string   `json:"requestId"`
}

// Inputs is the persisted snapshot a queued task probes against.
type Inputs struct {
	Request     Request
	Definitions []Definition
	Endpoints   []Endpoint
}

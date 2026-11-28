package desktop

type Result[T any] struct {
	OK    bool     `json:"ok"`
	Data  *T       `json:"data,omitempty"`
	Error *Problem `json:"error,omitempty"`
}

type Problem struct {
	Code            string       `json:"code"`
	Message         string       `json:"message"`
	FieldIssues     []FieldIssue `json:"fieldIssues"`
	DiagnosticIDs   []string     `json:"diagnosticIds"`
	Retryable       bool         `json:"retryable"`
	CurrentRevision string       `json:"currentRevision,omitempty"`
}

type FieldIssue struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ChangeEvent struct {
	Type        string `json:"type"`
	Seq         string `json:"seq"`
	SubjectKind string `json:"subjectKind"`
	SubjectID   string `json:"subjectId,omitempty"`
	Revision    string `json:"revision,omitempty"`
	TaskID      string `json:"taskId,omitempty"`
	TargetID    string `json:"targetId,omitempty"`
}

type Diagnostic struct {
	ID        string `json:"id"`
	Code      string `json:"code"`
	Severity  string `json:"severity"`
	Subject   string `json:"subject"`
	TargetID  string `json:"targetId,omitempty"`
	FieldPath string `json:"fieldPath,omitempty"`
	Reason    string `json:"reason"`
	Impact    string `json:"impact"`
	Action    string `json:"action,omitempty"`
	Time      string `json:"time"`
}

func success[T any](data T) Result[T] {
	return Result[T]{OK: true, Data: &data}
}

func problem[T any](code, message string) Result[T] {
	return Result[T]{Error: &Problem{Code: code, Message: message, FieldIssues: []FieldIssue{}, DiagnosticIDs: []string{}}}
}

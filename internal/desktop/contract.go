package desktop

import (
	"relayloom/internal/application/generation"
	"relayloom/locales"
)

type Result[T any] struct {
	OK    bool     `json:"ok"`
	Data  *T       `json:"data,omitempty"`
	Error *Problem `json:"error,omitempty"`
}

// Problem is the one error shape every desktop call returns.
// Message is always populated: it carries the text for the locale that was
// active when the call ran, so old clients and copied log lines still read
// naturally. MessageKey plus Params let the frontend re-render the same failure
// in another language without repeating the request.
type Problem struct {
	Code            string            `json:"code"`
	Message         string            `json:"message"`
	MessageKey      string            `json:"messageKey,omitempty"`
	Params          map[string]string `json:"params,omitempty"`
	FieldIssues     []FieldIssue      `json:"fieldIssues"`
	DiagnosticIDs   []string          `json:"diagnosticIds"`
	Retryable       bool              `json:"retryable"`
	CurrentRevision string            `json:"currentRevision,omitempty"`
}

// FieldIssue points at one invalid input. MessageKey mirrors Problem.MessageKey
// so a validation row can be translated on its own.
type FieldIssue struct {
	Path       string            `json:"path"`
	Code       string            `json:"code"`
	Message    string            `json:"message"`
	MessageKey string            `json:"messageKey,omitempty"`
	Params     map[string]string `json:"params,omitempty"`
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

type DiagnosticQuery struct {
	SubjectID string `json:"subjectId,omitempty"`
	TargetID  string `json:"targetId,omitempty"`
	Severity  string `json:"severity,omitempty"`
}

type GroupRequest struct {
	ID string `json:"id"`
}

type GroupEdit struct {
	ID               string `json:"id"`
	Owner            string `json:"owner,omitempty"`
	Name             string `json:"name,omitempty"`
	ExpectedRevision string `json:"expectedRevision"`
}

type GroupConfirmation struct {
	Token string `json:"token"`
}

type RuleImpactRequest struct {
	ID               string `json:"id"`
	ExpectedRevision string `json:"expectedRevision"`
}

func success[T any](data T) Result[T] {
	return Result[T]{OK: true, Data: &data}
}

// problemKey builds a failure from a dictionary key. The message is rendered
// for the active locale and the key plus parameters travel with it so the
// frontend can re-render the failure after a language switch.
func problemKey[T any](code, key string, params map[string]string) Result[T] {
	if params == nil {
		params = map[string]string{}
	}
	return Result[T]{Error: &Problem{
		Code: code, Message: locales.T(key, params), MessageKey: key, Params: params,
		FieldIssues: []FieldIssue{}, DiagnosticIDs: []string{},
	}}
}

// fieldIssue attaches one invalid input to a problem, keeping the translated
// text and the dictionary key in step.
func fieldIssue(path, code, key string, params map[string]string) FieldIssue {
	if params == nil {
		params = map[string]string{}
	}
	return FieldIssue{Path: path, Code: code, Message: locales.T(key, params), MessageKey: key, Params: params}
}

// geoErrorKey maps semantic Geo validation codes from the application layer to
// dictionary keys, so that layer never hardcodes frontend message keys.
func geoErrorKey(code string) string {
	switch code {
	case generation.GeoCodeIntervalOutOfRange:
		return "err.geo.interval"
	case generation.GeoCodeURLTooLong:
		return "err.geo.tooLong"
	case generation.GeoCodeURLWhitespace:
		return "err.geo.whitespace"
	case generation.GeoCodeURLInvalid:
		return "err.geo.invalidUrl"
	case generation.GeoCodeTemplatePlaceholder:
		return "err.geo.templatePlaceholder"
	}
	return "err.geo.invalidUrl"
}

// rekeyFieldIssue rebuilds a field issue from an existing problem so callers
// that already know the message key do not repeat it.
func rekeyFieldIssue(path, code string, source *Problem) FieldIssue {
	issue := FieldIssue{Path: path, Code: code, Message: source.Message, MessageKey: source.MessageKey}
	if len(source.Params) > 0 {
		issue.Params = source.Params
	}
	return issue
}

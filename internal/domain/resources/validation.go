package resources

import "fmt"

// ValidationIssue is one structured validation failure. Path is the
// dotted/indexed location of the offending field (for example
// "scope[2]" or "localDns.resolvers[0].address") so callers can attach the
// issue to the exact form field instead of showing a generic message.
type ValidationIssue struct {
	Code   string            `json:"code"`
	Path   string            `json:"path,omitempty"`
	Params map[string]string `json:"params,omitempty"`
}

// ValidationResult is the unified return contract of the domain validators.
// An empty Issues slice means the value is valid.
type ValidationResult struct {
	Issues []ValidationIssue `json:"issues,omitempty"`
}

// OK reports whether no issues were found.
func (r ValidationResult) OK() bool { return len(r.Issues) == 0 }

// Code returns the first issue code, or "" when the result is valid. It keeps
// the historical single-code call sites working while callers migrate to the
// structured issue list.
func (r ValidationResult) Code() string {
	if len(r.Issues) == 0 {
		return ""
	}
	return r.Issues[0].Code
}

// First returns the first issue and whether one exists.
func (r ValidationResult) First() (ValidationIssue, bool) {
	if len(r.Issues) == 0 {
		return ValidationIssue{}, false
	}
	return r.Issues[0], true
}

func invalidIssue(code, path string) ValidationResult {
	return ValidationResult{Issues: []ValidationIssue{{Code: code, Path: path}}}
}

func refIssue(code, path string, ref Ref) ValidationResult {
	return ValidationResult{Issues: []ValidationIssue{{
		Code:   code,
		Path:   path,
		Params: map[string]string{"kind": ref.Kind, "id": ref.ID},
	}}}
}

func indexedPath(base string, index int) string {
	return fmt.Sprintf("%s[%d]", base, index)
}

// withPath fills in the path of the first pathless issue. Parser helpers that
// do not know their location use it so the enclosing validator can name the
// field.
func withPath(result ValidationResult, path string) ValidationResult {
	if len(result.Issues) > 0 && result.Issues[0].Path == "" {
		result.Issues[0].Path = path
	}
	return result
}

// prefixResult prepends a container path to every issue returned by a nested
// validator, producing paths such as "ruleSets[0].remote.url".
func prefixResult(result ValidationResult, prefix string) ValidationResult {
	for index, issue := range result.Issues {
		if issue.Path == "" {
			result.Issues[index].Path = prefix
		} else {
			result.Issues[index].Path = prefix + "." + issue.Path
		}
	}
	return result
}

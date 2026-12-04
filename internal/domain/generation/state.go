// Package generation holds the persistence-facing types of a target's
// generated artifact. They live in the domain layer so storage code can read
// and write generation state without importing the application layer.
package generation

import "encoding/json"

// MaxArtifactBytes caps one encrypted artifact payload.
const MaxArtifactBytes = 64 << 20

// Diagnostic reports a non-fatal problem found while assembling a target.
type Diagnostic struct {
	Code      string `json:"code"`
	SubjectID string `json:"subjectId"`
	TargetID  string `json:"targetId"`
	Field     string `json:"field"`
}

// State is encrypted as a unit. A failed attempt advances Sequence while the
// previous successful bytes, digest and selection remain available together.
type State struct {
	Sequence    int64
	Digest      string
	LastSuccess string
	LastAttempt string
	Artifact    []byte
	Selected    map[string]string
	Diagnostics []Diagnostic
}

// DecodeState decodes an encrypted-state payload.
func DecodeState(encoded []byte) (State, error) {
	var state State
	err := json.Unmarshal(encoded, &state)
	return state, err
}

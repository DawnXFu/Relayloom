package generation

import (
	"encoding/json"
)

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

func DecodeState(encoded []byte) (State, error) {
	var state State
	err := json.Unmarshal(encoded, &state)
	return state, err
}

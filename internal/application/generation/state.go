package generation

import domaingen "relayloom/internal/domain/generation"

// State, Diagnostic and Plan describe persisted generation output and its
// publication schedule; they live in the domain layer so infrastructure can
// store them without importing application code. The aliases keep this
// package's public API unchanged.
type State = domaingen.State

// Plan is the durable publication plan of one target.
type Plan = domaingen.Plan

// DecodeState decodes an encrypted-state payload.
func DecodeState(encoded []byte) (State, error) {
	return domaingen.DecodeState(encoded)
}

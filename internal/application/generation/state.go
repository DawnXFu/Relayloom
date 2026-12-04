package generation

import domaingen "relayloom/internal/domain/generation"

// State and Diagnostic describe persisted generation output; they live in the
// domain layer so infrastructure can store them without importing application
// code. The aliases keep this package's public API unchanged.
type State = domaingen.State

// DecodeState decodes an encrypted-state payload.
func DecodeState(encoded []byte) (State, error) {
	return domaingen.DecodeState(encoded)
}

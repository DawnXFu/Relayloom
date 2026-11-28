package generation

import "context"

// TargetValidator checks a compiled artifact before it can be published.
type TargetValidator interface {
	Validate(ctx context.Context, format string, payload []byte) []Diagnostic
}

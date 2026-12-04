package generation

import (
	"relayloom/internal/domain/source"
)

// TargetCompiler is the single output-port every target format implements.
// The desktop layer resolves a compiler once by target format instead of
// switching over concrete adapter packages per call site.
type TargetCompiler interface {
	Format() string
	Compatible(conn source.Connection) bool
	Compile(full FullSnapshot) ([]byte, []Diagnostic, error)
}

// CompilerRegistry maps a target format to its compiler.
type CompilerRegistry struct {
	compilers map[string]TargetCompiler
}

// NewCompilerRegistry builds a registry keyed by each compiler's Format.
func NewCompilerRegistry(compilers ...TargetCompiler) *CompilerRegistry {
	registry := &CompilerRegistry{compilers: make(map[string]TargetCompiler, len(compilers))}
	for _, compiler := range compilers {
		registry.compilers[compiler.Format()] = compiler
	}
	return registry
}

// For returns the compiler registered for a format.
func (r *CompilerRegistry) For(format string) (TargetCompiler, bool) {
	compiler, ok := r.compilers[format]
	return compiler, ok
}

package uri

import (
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/source"
)

// Compiler adapts the URI functions to generation.TargetCompiler.
type Compiler struct{}

func (Compiler) Format() string { return "uri_base64" }

// OutputVersion changes whenever emitted structure changes so stored artifacts
// are republished. Version 1 dropped the always-on internal ID suffix; version
// 2 escapes a literal plus as %2B instead of rewriting it to a space.
func (Compiler) Version() int { return 2 }

func (Compiler) Compatible(conn source.Connection) bool { return Compatible(conn) }

func (Compiler) Compile(full generation.FullSnapshot) ([]byte, []generation.Diagnostic, error) {
	return Compile(full)
}

package singbox

import (
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/source"
)

// Compiler adapts the sing-box functions to generation.TargetCompiler.
type Compiler struct{}

func (Compiler) Format() string { return "singbox" }

// OutputVersion changes whenever emitted structure changes so stored artifacts
// are republished. Version 1 introduced readable tags.
func (Compiler) Version() int { return 1 }

func (Compiler) Compatible(conn source.Connection) bool { return Compatible(conn) }

func (Compiler) Compile(full generation.FullSnapshot) ([]byte, []generation.Diagnostic, error) {
	return Compile(full)
}

package singbox

import (
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/source"
)

// Compiler adapts the sing-box functions to generation.TargetCompiler.
type Compiler struct{}

func (Compiler) Format() string { return "singbox" }

// OutputVersion changes whenever emitted structure changes so stored artifacts
// are republished. Version 1 introduced readable tags; version 2 added the
// mandatory identity marker that keeps rule-set cache keys from being reused;
// version 3 encodes the saved cross-type rule-set order instead of regrouping.
func (Compiler) Version() int { return 3 }

func (Compiler) Compatible(conn source.Connection) bool { return Compatible(conn) }

func (Compiler) Compile(full generation.FullSnapshot) ([]byte, []generation.Diagnostic, error) {
	return Compile(full)
}

package mihomo

import (
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/source"
)

// Compiler adapts the Mihomo functions to generation.TargetCompiler.
type Compiler struct{}

func (Compiler) Format() string { return "mihomo" }

// OutputVersion changes whenever emitted structure changes so stored artifacts
// are republished. Version 1 introduced readable names; version 2 encodes the
// saved cross-type rule-set order instead of regrouping by source kind.
func (Compiler) Version() int { return 2 }

func (Compiler) Compatible(conn source.Connection) bool { return Compatible(conn) }

func (Compiler) Compile(full generation.FullSnapshot) ([]byte, []generation.Diagnostic, error) {
	return Compile(full)
}

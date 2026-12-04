package targetmihomo

import (
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/source"
)

// Compiler adapts the Mihomo functions to generation.TargetCompiler.
type Compiler struct{}

func (Compiler) Format() string { return "mihomo" }

func (Compiler) Compatible(conn source.Connection) bool { return Compatible(conn) }

func (Compiler) Compile(full generation.FullSnapshot) ([]byte, []generation.Diagnostic, error) {
	return Compile(full)
}

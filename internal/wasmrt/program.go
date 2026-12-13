package wasmrt

import (
	"context"
	"fmt"

	"github.com/qoqiflow/qoqi/internal/core"
	"github.com/qoqiflow/qoqi/internal/ir"
	"github.com/qoqiflow/qoqi/internal/wasmgen"
)

// Generate compiles the IR of a program to a module.
func Generate(prog *ir.Program, waits func(string) bool) (*wasmgen.Result, error) {
	base, err := HeapBase()
	if err != nil {
		return nil, err
	}
	if waits == nil {
		waits = Waits
	}
	return wasmgen.Generate(prog, wasmgen.Options{HeapBase: base, Waits: waits})
}

// RunMain runs the main of a compiled program.
func RunMain(ctx context.Context, mod *wasmgen.Result, cfg Config) (core.Value, error) {
	m, err := New(ctx, mod, cfg)
	if err != nil {
		return core.NewNull(), fmt.Errorf("wasm: %w", err)
	}
	defer m.Close()
	return m.Run("main")
}

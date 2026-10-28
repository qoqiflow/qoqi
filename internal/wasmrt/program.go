package wasmrt

import (
	"context"
	"fmt"

	"github.com/qoqiflow/qoqi/internal/compiler"
	"github.com/qoqiflow/qoqi/internal/errors"
	"github.com/qoqiflow/qoqi/internal/vm"
	"github.com/qoqiflow/qoqi/internal/wasmgen"
)

// Compile compiles a program's source to a module. Diagnostics go to errs,
// as for the VM; an error of the wasm backend is returned.
func Compile(src, file string, opts compiler.Options, errs *errors.Handler) (*wasmgen.Result, error) {
	res := compiler.CompileOptions(src, file, opts, errs)
	if errs.HasErrors() || res.IR == nil {
		return nil, nil
	}
	return Generate(res, nil)
}

// Generate compiles the IR of a compiled program to a module.
func Generate(res *compiler.Result, waits func(string) bool) (*wasmgen.Result, error) {
	base, err := HeapBase()
	if err != nil {
		return nil, err
	}
	if waits == nil {
		waits = Waits
	}
	return wasmgen.Generate(res.IR, wasmgen.Options{HeapBase: base, Waits: waits})
}

// RunMain runs the main of a compiled program.
func RunMain(ctx context.Context, mod *wasmgen.Result, cfg Config) (vm.Value, error) {
	m, err := New(ctx, mod, cfg)
	if err != nil {
		return vm.NewNull(), fmt.Errorf("wasm: %w", err)
	}
	defer m.Close()
	return m.Run("main")
}

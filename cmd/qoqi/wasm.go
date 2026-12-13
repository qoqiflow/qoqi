package main

import (
	"context"
	"fmt"
	"os"

	"github.com/qoqiflow/qoqi/internal/flowwasm"
	"github.com/qoqiflow/qoqi/internal/natives"
	"github.com/qoqiflow/qoqi/internal/runner"
	"github.com/qoqiflow/qoqi/internal/vm"
	"github.com/qoqiflow/qoqi/internal/wasmrt"
)

// useWasm runs programs on the WebAssembly backend (--wasm, or
// QOQI_BACKEND=wasm): see docs/internals/wasm.md.
var useWasm bool

// onWasm says whether programs run on the WebAssembly backend; flows
// then do too, those served and those deployed (internal/flowwasm).
func onWasm() bool {
	if useWasm || os.Getenv("QOQI_BACKEND") == "wasm" {
		flowwasm.Use()
		return true
	}
	return false
}

func cmdRunWasm(inputFile string) {
	result, errs := compileSourceWith(inputFile)
	mod, err := wasmrt.Generate(result, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: the wasm backend: %v\n", err)
		exit(1)
		return
	}
	nat := natives.NewContext()
	if len(os.Args) > 3 {
		nat.Args = os.Args[3:]
	}
	nat.Program = programFile
	runner.InterruptNatives(nat, exit)
	var limit uint64
	if heapMB > 0 {
		limit = uint64(heapMB) << 20
	}
	value, err := wasmrt.RunMain(context.Background(), mod, wasmrt.Config{
		Out: os.Stdout, Natives: nat, SourceLine: errs.SourceLine, HeapLimit: limit,
	})
	if err != nil {
		if _, ok := err.(*vm.RuntimeError); !ok && !vm.Leaving(err) && !natives.Leaving(err) {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			exit(1)
			return
		}
	}
	runner.Finish(value, err, exit)
}

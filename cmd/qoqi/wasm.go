package main

import (
	"fmt"
	"os"

	"github.com/qoqiflow/qoqi/internal/compiler"
	"github.com/qoqiflow/qoqi/internal/flowwasm"
	"github.com/qoqiflow/qoqi/internal/natives"
	"github.com/qoqiflow/qoqi/internal/runner"
	"github.com/qoqiflow/qoqi/internal/vm"
)

// useWasm runs programs on the WebAssembly backend (--wasm, or
// QOQI_BACKEND=wasm): see docs/internals/wasm.md.
var useWasm bool

// onWasm says whether programs run on the WebAssembly backend; flows
// then do too, those served and those deployed (internal/flowwasm).
func onWasm() bool {
	if useWasm || os.Getenv("QOQI_BACKEND") != "vm" {
		flowwasm.Use()
		return true
	}
	return false
}

func cmdRunWasm(inputFile string) {
	result, _ := compileSourceWith(inputFile)
	var args []string
	if len(os.Args) > 3 {
		args = os.Args[3:]
	}
	value, err := runner.Run(result.Program, runner.Limits{HeapMB: heapMB, MaxDepth: maxDepth}, args, programFile, exit)
	if err != nil {
		if _, ok := err.(*vm.RuntimeError); !ok && !vm.Leaving(err) && !natives.Leaving(err) {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			exit(1)
			return
		}
	}
	runner.Finish(value, err, exit)
}

// execute runs the main of a program compiled, with its arguments, on the
// backend programs run on: what it returned, or how it failed.
func execute(result *compiler.Result, args []string) (vm.Value, error) {
	if !onWasm() {
		machine := newVM()
		machine.SetArgs(args)
		return machine.Exec(result.Chunk)
	}
	return runner.Run(result.Program, runner.Limits{HeapMB: heapMB, MaxDepth: maxDepth}, args, programFile, exit)
}

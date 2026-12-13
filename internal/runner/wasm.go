package runner

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/qoqiflow/qoqi/internal/natives"
	"github.com/qoqiflow/qoqi/internal/program"
	"github.com/qoqiflow/qoqi/internal/vm"
	"github.com/qoqiflow/qoqi/internal/wasmrt"
)

// Run runs the main of a program on the WebAssembly backend, with the
// limits of the command line and the project file, its arguments and the
// file it is (std.os.program). Ctrl-C stops it, saying where it was.
func Run(prog *program.Program, limits Limits, args []string, file string, exit func(int)) (vm.Value, error) {
	mod, err := wasmrt.ModuleOf(prog)
	if err != nil {
		return vm.NewNull(), fmt.Errorf("the wasm backend: %w", err)
	}
	nat := natives.NewContext()
	nat.Args = args
	nat.Program = file
	cfg := wasmrt.Config{Out: os.Stdout, Natives: nat, SourceLine: prog.SourceLine, Program: prog, MaxDepth: limits.MaxDepth}
	if limits.HeapMB > 0 {
		cfg.HeapLimit = uint64(limits.HeapMB) << 20
	}
	m, err := wasmrt.New(context.Background(), mod, cfg)
	if err != nil {
		return vm.NewNull(), fmt.Errorf("the wasm backend: %w", err)
	}
	defer m.Close()
	stopWasmOnInterrupt(m, nat, exit)
	return m.Run("main")
}

// stopWasmOnInterrupt is stopOnInterrupt for a machine of the WebAssembly
// backend.
func stopWasmOnInterrupt(m *wasmrt.Machine, nat *natives.Context, exit func(int)) {
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt)
	go func() {
		<-signals
		if nat.Deliver("interrupt") {
			<-signals
		}
		m.Interrupt()
		select {
		case <-signals:
		case <-time.After(2 * time.Second):
		}
		exit(InterruptedStatus)
	}()
}

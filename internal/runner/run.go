package runner

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/qoqiflow/qoqi/internal/core"
	"github.com/qoqiflow/qoqi/internal/natives"
	"github.com/qoqiflow/qoqi/internal/program"
	"github.com/qoqiflow/qoqi/internal/wasmrt"
)

// Run runs the main of a program, with the limits of the command line and
// the project file, its arguments and the file it is (std.os.program).
// Ctrl-C stops it, saying where it was.
func Run(prog *program.Program, limits Limits, args []string, file string, exit func(int)) (core.Value, error) {
	mod, err := wasmrt.ModuleOf(prog)
	if err != nil {
		return core.NewNull(), fmt.Errorf("the machine: %w", err)
	}
	nat := natives.NewContext()
	nat.Args = args
	nat.Program = file
	cfg := wasmrt.Config{Out: os.Stdout, Natives: nat, SourceLine: prog.SourceLine, Program: prog, MaxDepth: limits.MaxDepth, HeapLimit: core.DefaultHeapSize}
	if limits.HeapMB > 0 {
		cfg.HeapLimit = uint64(limits.HeapMB) << 20
	}
	m, err := wasmrt.New(context.Background(), mod, cfg)
	if err != nil {
		return core.NewNull(), fmt.Errorf("the machine: %w", err)
	}
	defer m.Close()
	defer stopOnInterrupt(m, nat, exit)()
	return m.Run("main")
}

// stopOnInterrupt makes Ctrl-C stop the program rather than the process,
// until the function it gives is called (the machine is done): the
// program ends with an error that says where it was, which is what one
// wants to know of a program that would not end. One that does not get
// to it is ended the plain way a moment later, or at a second Ctrl-C. A
// program that listens for signals gets the first Ctrl-C as a signal
// instead, and the second stops it.
func stopOnInterrupt(m *wasmrt.Machine, nat *natives.Context, exit func(int)) func() {
	signals := make(chan os.Signal, 2)
	done := make(chan struct{})
	signal.Notify(signals, os.Interrupt)
	go func() {
		select {
		case <-signals:
		case <-done:
			return
		}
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
	return func() {
		signal.Stop(signals)
		close(done)
	}
}

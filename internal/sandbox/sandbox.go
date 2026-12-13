// Package sandbox runs a program that is not trusted: one written by
// someone else, or made by a machine to see what breaks.
//
// Such a program gets a small heap, a bound on how deep it calls and on
// how long it runs, and only the native functions that compute: it cannot
// touch files, the network, other programs, the clock or the process. It
// ends, one way or another, and what it wrote is handed back.
package sandbox

import (
	"bufio"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/qoqiflow/qoqi/internal/core"
	"github.com/qoqiflow/qoqi/internal/natives"
	"github.com/qoqiflow/qoqi/internal/program"
	"github.com/qoqiflow/qoqi/internal/wasmrt"
)

// Limits bounds a run. The zero value of a field means its default.
type Limits struct {
	HeapBytes uint64        // What the program may hold (default 16 MB)
	Steps     uint64        // Calls and turns of loops it may make (default 2 million)
	Depth     int           // How deep its calls may nest (default 500)
	Output    int           // Bytes of output kept; the rest is dropped (default 64 KB)
	Time      time.Duration // The longest it may take, whatever it does (default 10 s)
}

func (l Limits) withDefaults() Limits {
	if l.HeapBytes == 0 {
		l.HeapBytes = 16 << 20
	}
	if l.Steps == 0 {
		l.Steps = 2_000_000
	}
	if l.Depth == 0 {
		l.Depth = 500
	}
	if l.Output == 0 {
		l.Output = 64 << 10
	}
	if l.Time == 0 {
		l.Time = 10 * time.Second
	}
	return l
}

// pure lists the modules of the standard library whose native functions
// only compute. The others reach outside the program: std.fs, std.io and
// std.path (files), std.http (the network), std.os (the process, other
// programs), std.time (the clock; sleeping), std.compiler (files again).
var pure = []string{
	"std.arrays.", "std.csv.", "std.encoding.", "std.format.", "std.hash.",
	"std.json.", "std.math.", "std.random.", "std.regex.",
	"std.result.", "std.strings.", "std.task.", "std.url.",
}

// Permitted reports whether a sandboxed program may use a native function:
// the builtins (print, toString, the casts) and those of the pure modules.
func Permitted(name string) bool {
	if !strings.HasPrefix(name, "std.") {
		return true
	}
	for _, prefix := range pure {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// output keeps the start of what a program writes.
type output struct {
	text strings.Builder
	room int
}

func (o *output) Write(p []byte) (int, error) {
	if keep := len(p); o.room > 0 {
		if keep > o.room {
			keep = o.room
		}
		o.text.Write(p[:keep])
		o.room -= keep
	}
	return len(p), nil
}

// Run runs the main of a program within limits, and returns what it
// wrote and how it ended.
func Run(prog *program.Program, limits Limits) (string, error) {
	limits = limits.withDefaults()
	mod, err := wasmrt.ModuleOf(prog)
	if err != nil {
		return "", &core.RuntimeError{Kind: core.KindInternal, Message: fmt.Sprintf("the program cannot be made a module: %v", err)}
	}

	// Steps bound what the program computes; the clock is for what they
	// do not count, a native function that takes long
	ctx, cancel := context.WithTimeout(context.Background(), limits.Time)
	defer cancel()
	out := &output{room: limits.Output}
	nat := natives.NewContext()
	nat.Out = out
	nat.In = bufio.NewReader(strings.NewReader(""))
	machine, err := wasmrt.New(ctx, mod, wasmrt.Config{
		Out: out, Natives: nat, SourceLine: prog.SourceLine, Program: prog,
		HeapLimit: limits.HeapBytes, MaxDepth: limits.Depth, Steps: limits.Steps, Permit: Permitted,
	})
	if err != nil {
		return "", &core.RuntimeError{Kind: core.KindInternal, Message: err.Error()}
	}
	defer machine.Close()
	_, err = machine.Run("main")
	return out.text.String(), err
}

// Broke reports whether a run ended in a way that is a defect of Qoqi
// rather than of the program: the machine or a native function failed.
func Broke(err error) bool {
	failure, ok := err.(*core.RuntimeError)
	return ok && failure.Kind == core.KindInternal
}

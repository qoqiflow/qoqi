// Package runtest runs compiled programs in tests: the machine a program
// runs on, set as a test asks.
package runtest

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qoqiflow/qoqi/internal/core"
	"github.com/qoqiflow/qoqi/internal/natives"
	"github.com/qoqiflow/qoqi/internal/program"
	"github.com/qoqiflow/qoqi/internal/wasmrt"
)

// Options are how the machine is set. Their zero value is a machine that
// prints nowhere, reads nothing and holds what it needs.
type Options struct {
	Out       io.Writer
	In        io.Reader
	Args      []string
	HeapLimit uint64 // 0 for no limit
	MaxDepth  int
	Steps     uint64
	// OnIdle is called each time no task of the program can go on: it
	// waits for the world
	OnIdle func(m *wasmrt.Machine) error
}

// Machine makes the machine a program runs on, closed when the test ends.
func Machine(t testing.TB, prog *program.Program, opts Options) *wasmrt.Machine {
	t.Helper()
	m, err := New(prog, opts)
	if err != nil {
		t.Fatalf("the machine cannot run the program: %v", err)
	}
	t.Cleanup(m.Close)
	return m
}

// New makes the machine a program runs on; the caller closes it.
func New(prog *program.Program, opts Options) (*wasmrt.Machine, error) {
	mod, err := wasmrt.ModuleOf(prog)
	if err != nil {
		return nil, err
	}
	return wasmrt.New(context.Background(), mod, config(prog, opts))
}

func config(prog *program.Program, opts Options) wasmrt.Config {
	out := opts.Out
	if out == nil {
		out = io.Discard
	}
	nat := natives.NewContext()
	nat.Out = out
	nat.Args = opts.Args
	in := opts.In
	if in == nil {
		in = strings.NewReader("")
	}
	nat.In = bufio.NewReader(in)
	return wasmrt.Config{
		Out: out, Natives: nat, Program: prog, SourceLine: prog.SourceLine,
		HeapLimit: opts.HeapLimit, MaxDepth: opts.MaxDepth, Steps: opts.Steps, OnIdle: opts.OnIdle,
	}
}

// Thaw takes up a program frozen by wasmrt.Machine.Freeze, in a new
// machine; the caller resumes it, and closes it.
func Thaw(prog *program.Program, opts Options, state []byte) (*wasmrt.Machine, error) {
	mod, err := wasmrt.ModuleOf(prog)
	if err != nil {
		return nil, err
	}
	return wasmrt.Thaw(context.Background(), mod, config(prog, opts), state)
}

// Run runs the main of a program: what it returned, or how it failed.
func Run(t testing.TB, prog *program.Program, opts Options) (core.Value, error) {
	t.Helper()
	return Machine(t, prog, opts).Run("main")
}

// Runner is a machine set before it runs, as a test sets one up: what it
// prints to, reads and is given, then the program it runs (Exec). It can
// be interrupted from another goroutine, before or while it runs.
type Runner struct {
	t       testing.TB
	opts    Options
	mu      sync.Mutex
	machine *wasmrt.Machine
	stopped bool
	onStage func(r *Runner, name string) error
}

// NewRunner is a runner with no limit on its heap.
func NewRunner(t testing.TB) *Runner { return &Runner{t: t} }

// NewRunnerWithHeap is a runner whose program holds heap bytes at most.
func NewRunnerWithHeap(t testing.TB, heap uint64) *Runner {
	return &Runner{t: t, opts: Options{HeapLimit: heap}}
}

func (r *Runner) SetOutput(w io.Writer) { r.opts.Out = w }
func (r *Runner) SetInput(in io.Reader) { r.opts.In = in }
func (r *Runner) SetArgs(args []string) { r.opts.Args = args }
func (r *Runner) SetMaxDepth(depth int) { r.opts.MaxDepth = depth }
func (r *Runner) SetStepLimit(n uint64) { r.opts.Steps = n }

// Machine is the machine the program runs on, made by Prepare or Exec.
func (r *Runner) Machine() *wasmrt.Machine {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.machine
}

// Prepare makes the machine for a program without running it.
func (r *Runner) Prepare(prog *program.Program) *wasmrt.Machine {
	r.t.Helper()
	m := Machine(r.t, prog, r.opts)
	r.mu.Lock()
	r.machine = m
	stopped := r.stopped
	r.mu.Unlock()
	if stopped {
		m.Interrupt()
	}
	return m
}

// Exec runs the main of a program.
func (r *Runner) Exec(prog *program.Program) (core.Value, error) {
	r.t.Helper()
	return r.Prepare(prog).Run("main")
}

// Interrupt stops the program, as a person does with Ctrl-C.
func (r *Runner) Interrupt() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = true
	if r.machine != nil {
		r.machine.Interrupt()
	}
}

// Collections is how many times the program's memory was collected.
func (r *Runner) Collections() uint64 {
	if m := r.Machine(); m != nil {
		return m.Collections()
	}
	return 0
}

// SetOnStage sets what is called each time a flow passes a stage.
func (r *Runner) SetOnStage(hook func(r *Runner, name string) error) {
	r.onStage = hook
}

// StageData is what a flow keeps at the stage it passes.
func (r *Runner) StageData() (map[string]json.RawMessage, error) { return r.Machine().StageData() }

func (r *Runner) prepareFlow(prog *program.Program) *wasmrt.Machine {
	r.t.Helper()
	m := r.Prepare(prog)
	if r.onStage != nil {
		m.SetOnStage(func(name string) error { return r.onStage(r, name) })
	}
	return m
}

// Start runs a function of the program, its arguments given as JSON.
func (r *Runner) Start(prog *program.Program, function string, args ...[]byte) (core.Value, error) {
	r.t.Helper()
	return r.prepareFlow(prog).Start(function, args...)
}

// StartAtStage takes a flow up at a stage, from its variables there.
func (r *Runner) StartAtStage(prog *program.Program, function, stage string, vars map[string]json.RawMessage) (core.Value, error) {
	r.t.Helper()
	return r.prepareFlow(prog).StartAtStage(function, stage, vars)
}

// SetOnWait sets what is called each time the program waits for the
// world, no task of it able to go on. name is empty: the machine does not
// say what it waits for.
func (r *Runner) SetOnWait(hook func(r *Runner, name string) error) {
	r.opts.OnIdle = func(m *wasmrt.Machine) error {
		r.mu.Lock()
		r.machine = m
		r.mu.Unlock()
		if err := hook(r, ""); err != nil {
			return err
		}
		// Not frozen: the program waits for the clock, as it would have
		if wake := m.NextWake(); wake >= 0 {
			if d := time.Until(time.UnixMilli(wake)); d > 0 {
				time.Sleep(d)
			}
		}
		return nil
	}
}

// Freeze writes down the program while it waits (wasmrt.Machine.Freeze).
func (r *Runner) Freeze() ([]byte, error) { return r.Machine().Freeze() }

// Thaw takes up a frozen program, and runs it on.
func (r *Runner) Thaw(prog *program.Program, state []byte) (core.Value, error) {
	r.t.Helper()
	m, err := Thaw(prog, r.opts, state)
	if err != nil {
		return nil, err
	}
	r.t.Cleanup(m.Close)
	r.mu.Lock()
	r.machine = m
	r.mu.Unlock()
	return m.Resume()
}

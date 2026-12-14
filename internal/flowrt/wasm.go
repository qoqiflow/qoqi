package flowrt

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/qoqiflow/qoqi/internal/core"
	"github.com/qoqiflow/qoqi/internal/natives"
	"github.com/qoqiflow/qoqi/internal/program"
	"github.com/qoqiflow/qoqi/internal/sqldb"
	"github.com/qoqiflow/qoqi/internal/wasmrt"
)

// The machines of the runtime run the program on the WebAssembly backend
// (internal/wasmrt). A version is its IR (internal/program): its module is
// made of it, once, and kept with it (wasmrt.ModuleOf).

// NewMachine makes the machine an instance runs on: a test may put
// another in its place.
var NewMachine = func() Machine { return &wasmMachine{} }

// Prepare makes what the machines run of a program, as a version is
// deployed: a program they cannot run is refused then.
func Prepare(prog *program.Program) error {
	_, err := wasmrt.ModuleOf(prog)
	return err
}

// Where reads where the tasks of a frozen instance are, in its program.
func Where(prog *program.Program, state []byte) ([]core.Place, error) {
	mod, err := wasmrt.ModuleOf(prog)
	if err != nil {
		return nil, err
	}
	return wasmrt.Where(mod, state)
}

// wasmMachine is a Machine: the wasm machine of a run.
type wasmMachine struct {
	clock   func() int64
	open    func() (*sql.DB, sqldb.Kind, error)
	served  string
	out     io.Writer
	host    core.FlowHost
	info    *core.FlowContext
	queues  core.Queues
	onStage func(m Machine, name string) error
	onDraw  func(m Machine, fresh core.Drawn) core.Drawn
	onStep  func(m Machine, call Step) (core.Value, bool, error)
	onIdle  func(m Machine) error

	w *wasmrt.Machine
}

func (a *wasmMachine) SetClock(clock func() int64)                        { a.clock = clock }
func (a *wasmMachine) SetStore(open func() (*sql.DB, sqldb.Kind, error))  { a.open = open }
func (a *wasmMachine) SetServed(name string)                              { a.served = name }
func (a *wasmMachine) SetOutput(w io.Writer)                              { a.out = w }
func (a *wasmMachine) SetFlowHost(host core.FlowHost)                     { a.host = host }
func (a *wasmMachine) SetFlowContext(info *core.FlowContext)              { a.info = info }
func (a *wasmMachine) SetQueues(queues core.Queues)                       { a.queues = queues }
func (a *wasmMachine) SetOnStage(hook func(m Machine, name string) error) { a.onStage = hook }
func (a *wasmMachine) SetOnDraw(hook func(m Machine, fresh core.Drawn) core.Drawn) {
	a.onDraw = hook
}
func (a *wasmMachine) SetOnStep(hook func(m Machine, call Step) (core.Value, bool, error)) {
	a.onStep = hook
}
func (a *wasmMachine) SetOnIdle(hook func(m Machine) error) { a.onIdle = hook }

// set gives a wasm machine what the machine was given.
func (a *wasmMachine) set(w *wasmrt.Machine) {
	a.w = w
	if a.clock != nil {
		w.SetClock(a.clock)
	}
	if a.open != nil {
		w.SetStore(a.open)
	}
	w.SetServed(a.served)
	if a.out != nil {
		w.SetOutput(a.out)
	}
	if a.host != nil {
		w.SetFlowHost(a.host)
	}
	if a.queues != nil {
		w.SetQueues(a.queues)
	}
	if a.onStage != nil {
		w.SetOnStage(func(name string) error { return a.onStage(a, name) })
	}
	if a.onDraw != nil {
		w.SetOnDraw(func(fresh core.Drawn) core.Drawn { return a.onDraw(a, fresh) })
	}
	if a.onStep != nil {
		w.SetOnStep(func(call *wasmrt.StepCall) (core.Value, bool, error) { return a.onStep(a, call) })
	}
	if a.onIdle != nil {
		w.SetOnIdle(func() error { return a.onIdle(a) })
	}
}

func (a *wasmMachine) config(prog *program.Program) wasmrt.Config {
	out := a.out
	if out == nil {
		out = os.Stdout
	}
	return wasmrt.Config{Out: out, SourceLine: prog.SourceLine, Program: prog, Flow: a.info}
}

// run runs a program on a wasm machine.
func (a *wasmMachine) run(prog *program.Program, start func(w *wasmrt.Machine) (core.Value, error)) (core.Value, error) {
	if prog == nil {
		return core.NewNull(), fmt.Errorf("no program to run")
	}
	mod, err := wasmrt.ModuleOf(prog)
	if err != nil {
		return core.NewNull(), fmt.Errorf("wasm: %w", err)
	}
	w, err := wasmrt.New(context.Background(), mod, a.config(prog))
	if err != nil {
		return core.NewNull(), fmt.Errorf("wasm: %w", err)
	}
	return a.ran(w, start)
}

func (a *wasmMachine) ran(w *wasmrt.Machine, start func(w *wasmrt.Machine) (core.Value, error)) (core.Value, error) {
	defer w.Close()
	a.set(w)
	return start(w)
}

func (a *wasmMachine) Start(prog *program.Program, function string, args ...[]byte) (core.Value, error) {
	return a.run(prog, func(w *wasmrt.Machine) (core.Value, error) { return w.Start(function, args...) })
}

func (a *wasmMachine) StartAtStage(prog *program.Program, function, stage string, vars map[string]json.RawMessage) (core.Value, error) {
	return a.run(prog, func(w *wasmrt.Machine) (core.Value, error) { return w.StartAtStage(function, stage, vars) })
}

func (a *wasmMachine) StartStep(prog *program.Program, step, key string, attempt int, args ...[]byte) (core.Value, error) {
	return a.run(prog, func(w *wasmrt.Machine) (core.Value, error) { return w.StartStep(step, key, attempt, args...) })
}

// thawable says whether an instance frozen as state can be thawed on the
// module of prog: not when another qoqi froze it.
func thawable(prog *program.Program, state []byte) bool {
	mod, err := wasmrt.ModuleOf(prog)
	if err != nil {
		return true // Thaw says why
	}
	return wasmrt.FrozenOn(mod, state)
}

func (a *wasmMachine) Thaw(prog *program.Program, state []byte) (core.Value, error) {
	mod, err := wasmrt.ModuleOf(prog)
	if err != nil {
		return core.NewNull(), fmt.Errorf("wasm: %w", err)
	}
	w, err := wasmrt.Thaw(context.Background(), mod, a.config(prog), state)
	if err != nil {
		return core.NewNull(), err
	}
	return a.ran(w, func(w *wasmrt.Machine) (core.Value, error) { return w.Resume() })
}

func (a *wasmMachine) Freeze() ([]byte, error) { return a.w.Freeze() }

// ---- Values, and what the hooks ask ----

func (a *wasmMachine) DataOf(v core.Value) ([]byte, error)         { return natives.DataOf(v) }
func (a *wasmMachine) ValueOfData(data []byte) (core.Value, error) { return natives.ValueOfData(data) }

func (a *wasmMachine) TakeUndos(from string) []core.Undo {
	if a.w != nil {
		return a.w.TakeUndos(from)
	}
	return nil
}

func (a *wasmMachine) Awaited() []string                              { return a.w.Awaited() }
func (a *wasmMachine) Arrived(name string)                            { a.w.Arrived(name) }
func (a *wasmMachine) NextWake() int64                                { return a.w.NextWake() }
func (a *wasmMachine) Alone() bool                                    { return a.w.Alone() }
func (a *wasmMachine) StageData() (map[string]json.RawMessage, error) { return a.w.StageData() }
func (a *wasmMachine) TaskName() string                               { return a.w.TaskName() }
func (a *wasmMachine) InStep() bool                                   { return a.w.InStep() }
func (a *wasmMachine) SleepUntil(moment int64) error                  { return a.w.SleepUntil(moment) }
func (a *wasmMachine) AwaitUntil(name string, until int64) error      { return a.w.AwaitUntil(name, until) }
func (a *wasmMachine) TakeStoreTx(key string) (*sql.Tx, bool)         { return a.w.TakeStoreTx(key) }

func (a *wasmMachine) RunStep(call Step, key string, attempt int, done func(m Machine, result core.Value, err error) error) {
	a.w.RunStep(call.(*wasmrt.StepCall), key, attempt, func(v core.Value, err error) error { return done(a, v, err) })
}

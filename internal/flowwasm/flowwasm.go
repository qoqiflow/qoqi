// Package flowwasm runs the instances of flows on the WebAssembly backend
// (internal/wasmrt), as flowrt.Machine: QOQI_BACKEND=wasm, or Use.
//
// A version of the program is its IR (internal/program): its module is
// made of it here, once, and kept with it (wasmrt.ModuleOf). An instance
// the VM froze is taken up on the VM.
package flowwasm

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/qoqiflow/qoqi/internal/flowrt"
	"github.com/qoqiflow/qoqi/internal/program"
	"github.com/qoqiflow/qoqi/internal/sqldb"
	"github.com/qoqiflow/qoqi/internal/vm"
	"github.com/qoqiflow/qoqi/internal/wasmrt"
)

func init() {
	if os.Getenv("QOQI_BACKEND") == "wasm" {
		Use()
	}
}

var (
	useOnce sync.Once
	onVM    func() flowrt.Machine // the VM's machines, for what the VM froze
)

// Use has the runtime of flows run instances on the WebAssembly backend.
func Use() {
	useOnce.Do(func() {
		onVM = flowrt.NewMachine
		flowrt.NewMachine = func() flowrt.Machine { return &machine{} }
		flowrt.Prepare = func(prog *program.Program) error {
			_, err := wasmrt.ModuleOf(prog)
			return err
		}
		flowrt.WhereIn[wasmrt.FreezeFormat] = func(prog *program.Program, state []byte) ([]vm.Place, error) {
			mod, err := wasmrt.ModuleOf(prog)
			if err != nil {
				return nil, err
			}
			return wasmrt.Where(mod, state)
		}
	})
}

// machine is a flowrt.Machine: the wasm machine of the run, or the VM's
// for an instance the VM froze.
type machine struct {
	clock   func() int64
	open    func() (*sql.DB, sqldb.Kind, error)
	out     io.Writer
	host    vm.FlowHost
	queues  vm.Queues
	onStage func(m flowrt.Machine, name string) error
	onDraw  func(m flowrt.Machine, fresh vm.Drawn) vm.Drawn
	onStep  func(m flowrt.Machine, call flowrt.Step) (vm.Value, bool, error)
	onIdle  func(m flowrt.Machine) error

	w    *wasmrt.Machine
	vm   flowrt.Machine
	held *vm.VM
}

func (a *machine) SetClock(clock func() int64)                               { a.clock = clock }
func (a *machine) SetStore(open func() (*sql.DB, sqldb.Kind, error))         { a.open = open }
func (a *machine) SetOutput(w io.Writer)                                     { a.out = w }
func (a *machine) SetFlowHost(host vm.FlowHost)                              { a.host = host }
func (a *machine) SetQueues(queues vm.Queues)                                { a.queues = queues }
func (a *machine) SetOnStage(hook func(m flowrt.Machine, name string) error) { a.onStage = hook }
func (a *machine) SetOnDraw(hook func(m flowrt.Machine, fresh vm.Drawn) vm.Drawn) {
	a.onDraw = hook
}
func (a *machine) SetOnStep(hook func(m flowrt.Machine, call flowrt.Step) (vm.Value, bool, error)) {
	a.onStep = hook
}
func (a *machine) SetOnIdle(hook func(m flowrt.Machine) error) { a.onIdle = hook }

// onTheVM runs the program on the VM, with what the machine was given.
func (a *machine) onTheVM() flowrt.Machine {
	v := onVM()
	if a.clock != nil {
		v.SetClock(a.clock)
	}
	if a.open != nil {
		v.SetStore(a.open)
	}
	if a.out != nil {
		v.SetOutput(a.out)
	}
	if a.host != nil {
		v.SetFlowHost(a.host)
	}
	if a.queues != nil {
		v.SetQueues(a.queues)
	}
	if a.onStage != nil {
		v.SetOnStage(func(_ flowrt.Machine, name string) error { return a.onStage(a, name) })
	}
	if a.onDraw != nil {
		v.SetOnDraw(func(_ flowrt.Machine, fresh vm.Drawn) vm.Drawn { return a.onDraw(a, fresh) })
	}
	if a.onStep != nil {
		v.SetOnStep(func(_ flowrt.Machine, call flowrt.Step) (vm.Value, bool, error) { return a.onStep(a, call) })
	}
	if a.onIdle != nil {
		v.SetOnIdle(func(_ flowrt.Machine) error { return a.onIdle(a) })
	}
	a.vm = v
	return v
}

// set gives a wasm machine what the machine was given.
func (a *machine) set(w *wasmrt.Machine) {
	a.w = w
	w.KeepValuesOn(a.values())
	if a.clock != nil {
		w.SetClock(a.clock)
	}
	if a.open != nil {
		w.SetStore(a.open)
	}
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
		w.SetOnDraw(func(fresh vm.Drawn) vm.Drawn { return a.onDraw(a, fresh) })
	}
	if a.onStep != nil {
		w.SetOnStep(func(call *wasmrt.StepCall) (vm.Value, bool, error) { return a.onStep(a, call) })
	}
	if a.onIdle != nil {
		w.SetOnIdle(func() error { return a.onIdle(a) })
	}
}

func (a *machine) config(prog *program.Program) wasmrt.Config {
	out := a.out
	if out == nil {
		out = os.Stdout
	}
	return wasmrt.Config{Out: out, SourceLine: prog.SourceLine}
}

// run runs a program on a wasm machine.
func (a *machine) run(prog *program.Program, start func(w *wasmrt.Machine) (vm.Value, error)) (vm.Value, error) {
	if prog == nil {
		return vm.NewNull(), fmt.Errorf("no program to run")
	}
	mod, err := wasmrt.ModuleOf(prog)
	if err != nil {
		return vm.NewNull(), fmt.Errorf("wasm: %w", err)
	}
	w, err := wasmrt.New(context.Background(), mod, a.config(prog))
	if err != nil {
		return vm.NewNull(), fmt.Errorf("wasm: %w", err)
	}
	return a.ran(w, start)
}

func (a *machine) ran(w *wasmrt.Machine, start func(w *wasmrt.Machine) (vm.Value, error)) (vm.Value, error) {
	defer w.Close()
	a.set(w)
	result, err := start(w)
	if err != nil {
		return vm.NewNull(), err
	}
	return w.Out(result)
}

func (a *machine) Start(prog *program.Program, function string, args ...[]byte) (vm.Value, error) {
	return a.run(prog, func(w *wasmrt.Machine) (vm.Value, error) { return w.Start(function, args...) })
}

func (a *machine) StartAtStage(prog *program.Program, function, stage string, vars map[string]json.RawMessage) (vm.Value, error) {
	return a.run(prog, func(w *wasmrt.Machine) (vm.Value, error) { return w.StartAtStage(function, stage, vars) })
}

func (a *machine) StartStep(prog *program.Program, step, key string, attempt int, args ...[]byte) (vm.Value, error) {
	return a.run(prog, func(w *wasmrt.Machine) (vm.Value, error) { return w.StartStep(step, key, attempt, args...) })
}

func (a *machine) Thaw(prog *program.Program, state []byte) (vm.Value, error) {
	var format struct {
		Format string `json:"format"`
	}
	json.Unmarshal(state, &format)
	if format.Format != wasmrt.FreezeFormat {
		return a.onTheVM().Thaw(prog, state)
	}
	mod, err := wasmrt.ModuleOf(prog)
	if err != nil {
		return vm.NewNull(), fmt.Errorf("wasm: %w", err)
	}
	w, err := wasmrt.Thaw(context.Background(), mod, a.config(prog), state)
	if err != nil {
		return vm.NewNull(), err
	}
	return a.ran(w, func(w *wasmrt.Machine) (vm.Value, error) { return w.Resume() })
}

func (a *machine) Freeze() ([]byte, error) {
	if a.vm != nil {
		return a.vm.Freeze()
	}
	return a.w.Freeze()
}

// ---- Values, and what the hooks ask ----

func (a *machine) DataOf(v vm.Value) ([]byte, error) {
	if a.vm != nil {
		return a.vm.DataOf(v)
	}
	return a.values().DataOf(v)
}

func (a *machine) ValueOfData(data []byte) (vm.Value, error) {
	if a.vm != nil {
		return a.vm.ValueOfData(data)
	}
	return a.values().ValueOfData(data)
}

func (a *machine) Pin(v vm.Value) vm.Value {
	if a.vm != nil {
		return a.vm.Pin(v)
	}
	return a.values().Pin(v)
}

// values is the VM the values the runtime is given are kept on, for as
// long as the machine: its wasm machines' too.
func (a *machine) values() *vm.VM {
	if a.held == nil {
		a.held = vm.NewVM()
	}
	return a.held
}

func (a *machine) TakeUndos(from string) []vm.Undo {
	switch {
	case a.vm != nil:
		return a.vm.TakeUndos(from)
	case a.w != nil:
		return a.w.TakeUndos(from)
	}
	return nil
}

func (a *machine) Awaited() []string {
	if a.vm != nil {
		return a.vm.Awaited()
	}
	return a.w.Awaited()
}

func (a *machine) Arrived(name string) {
	if a.vm != nil {
		a.vm.Arrived(name)
		return
	}
	a.w.Arrived(name)
}

func (a *machine) NextWake() int64 {
	if a.vm != nil {
		return a.vm.NextWake()
	}
	return a.w.NextWake()
}

func (a *machine) Alone() bool {
	if a.vm != nil {
		return a.vm.Alone()
	}
	return a.w.Alone()
}

func (a *machine) StageData() (map[string]json.RawMessage, error) {
	if a.vm != nil {
		return a.vm.StageData()
	}
	return a.w.StageData()
}

func (a *machine) TaskName() string {
	if a.vm != nil {
		return a.vm.TaskName()
	}
	return a.w.TaskName()
}

func (a *machine) InStep() bool {
	if a.vm != nil {
		return a.vm.InStep()
	}
	return a.w.InStep()
}

func (a *machine) RunStep(call flowrt.Step, key string, attempt int, done func(m flowrt.Machine, result vm.Value, err error) error) {
	if a.vm != nil {
		a.vm.RunStep(call, key, attempt, func(_ flowrt.Machine, v vm.Value, err error) error { return done(a, v, err) })
		return
	}
	a.w.RunStep(call.(*wasmrt.StepCall), key, attempt, func(v vm.Value, err error) error { return done(a, v, err) })
}

func (a *machine) SleepUntil(moment int64) error {
	if a.vm != nil {
		return a.vm.SleepUntil(moment)
	}
	return a.w.SleepUntil(moment)
}

func (a *machine) AwaitUntil(name string, until int64) error {
	if a.vm != nil {
		return a.vm.AwaitUntil(name, until)
	}
	return a.w.AwaitUntil(name, until)
}

func (a *machine) TakeStoreTx(key string) (*sql.Tx, bool) {
	if a.vm != nil {
		return a.vm.TakeStoreTx(key)
	}
	return a.w.TakeStoreTx(key)
}

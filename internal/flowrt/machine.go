package flowrt

import (
	"database/sql"
	"encoding/json"
	"io"

	"github.com/qoqiflow/qoqi/internal/codegen"

	"github.com/qoqiflow/qoqi/internal/program"
	"github.com/qoqiflow/qoqi/internal/sqldb"
	"github.com/qoqiflow/qoqi/internal/vm"
)

// Machine is what runs the program of an instance for the runtime: the
// virtual machine, or the WebAssembly backend (internal/wasmrt). The
// runtime only ever talks to it through this: values are its own, handed
// back to it (DataOf, Give), and a program is named by its bytecode, the
// version deployed, whatever runs it.
type Machine interface {
	SetClock(clock func() int64)
	SetStore(open func() (*sql.DB, sqldb.Kind, error))
	SetOutput(w io.Writer)
	SetFlowHost(host vm.FlowHost)
	SetQueues(queues vm.Queues)

	// The hooks: a stage passed, a value drawn, a step called, no task
	// able to go on
	SetOnStage(hook func(m Machine, name string) error)
	SetOnDraw(hook func(m Machine, fresh vm.Drawn) vm.Drawn)
	SetOnStep(hook func(m Machine, call Step) (vm.Value, bool, error))
	SetOnIdle(hook func(m Machine) error)

	// Running a program: from the start of a function, from one of its
	// stages, a step on its own, or where it was frozen
	Start(prog *program.Program, function string, args ...[]byte) (vm.Value, error)
	StartAtStage(prog *program.Program, function, stage string, vars map[string]json.RawMessage) (vm.Value, error)
	StartStep(prog *program.Program, step, key string, attempt int, args ...[]byte) (vm.Value, error)
	Thaw(prog *program.Program, state []byte) (vm.Value, error)
	Freeze() ([]byte, error)

	// Values and data
	DataOf(v vm.Value) ([]byte, error)
	ValueOfData(data []byte) (vm.Value, error)
	Pin(v vm.Value) vm.Value

	// From the hooks: where the program is, and what it waits for
	TakeUndos(from string) []vm.Undo
	Awaited() []string
	Arrived(name string)
	NextWake() int64
	Alone() bool
	StageData() (map[string]json.RawMessage, error)
	TaskName() string
	InStep() bool
	RunStep(call Step, key string, attempt int, done func(m Machine, result vm.Value, err error) error)
	SleepUntil(moment int64) error
	AwaitUntil(name string, until int64) error
	TakeStoreTx(key string) (tx *sql.Tx, ended bool)
}

// Step is a call of a step, as the OnStep hook is asked about it.
type Step interface {
	Name() string
	Args() []vm.Value
	Once() bool
	ByQueue() bool
	// Wait lets the task that calls the step wait until Give says what it
	// gave; frozen meanwhile, the task is at the call
	Wait() (vm.Value, error)
	Give(result vm.Value, err error)
	// RunIn has the step run in another version, if it has the step as it
	// is here
	RunIn(prog *program.Program) bool
}

// Backends make machines: the VM's is the default (NewMachine).
var NewMachine = func() Machine { return &vmMachine{vm.NewVM()} }

// vmMachine is the virtual machine, as a Machine.
type vmMachine struct{ *vm.VM }

// The program runs as the bytecode made of it (codegen.ChunkOf).

func (m *vmMachine) Start(prog *program.Program, function string, args ...[]byte) (vm.Value, error) {
	chunk, err := codegen.ChunkOf(prog)
	if err != nil {
		return vm.NewNull(), err
	}
	return m.VM.Start(chunk, function, args...)
}

func (m *vmMachine) StartAtStage(prog *program.Program, function, stage string, vars map[string]json.RawMessage) (vm.Value, error) {
	chunk, err := codegen.ChunkOf(prog)
	if err != nil {
		return vm.NewNull(), err
	}
	return m.VM.StartAtStage(chunk, function, stage, vars)
}

func (m *vmMachine) StartStep(prog *program.Program, step, key string, attempt int, args ...[]byte) (vm.Value, error) {
	chunk, err := codegen.ChunkOf(prog)
	if err != nil {
		return vm.NewNull(), err
	}
	return m.VM.StartStep(chunk, step, key, attempt, args...)
}

func (m *vmMachine) Thaw(prog *program.Program, state []byte) (vm.Value, error) {
	chunk, err := codegen.ChunkOf(prog)
	if err != nil {
		return vm.NewNull(), err
	}
	return m.VM.Thaw(chunk, state)
}

type vmStep struct{ *vm.StepCall }

func (s vmStep) RunIn(prog *program.Program) bool {
	chunk, err := codegen.ChunkOf(prog)
	return err == nil && s.StepCall.RunIn(chunk)
}

func (s vmStep) Name() string     { return s.StepCall.Name }
func (s vmStep) Args() []vm.Value { return s.StepCall.Args }
func (s vmStep) Once() bool       { return s.StepCall.Once }
func (s vmStep) ByQueue() bool    { return s.StepCall.ByQueue }

func (m *vmMachine) SetOnStage(hook func(m Machine, name string) error) {
	m.VM.SetOnStage(func(_ *vm.VM, name string) error { return hook(m, name) })
}

func (m *vmMachine) SetOnDraw(hook func(m Machine, fresh vm.Drawn) vm.Drawn) {
	m.VM.SetOnDraw(func(_ *vm.VM, fresh vm.Drawn) vm.Drawn { return hook(m, fresh) })
}

func (m *vmMachine) SetOnStep(hook func(m Machine, call Step) (vm.Value, bool, error)) {
	m.VM.SetOnStep(func(_ *vm.VM, call *vm.StepCall) (vm.Value, bool, error) { return hook(m, vmStep{call}) })
}

func (m *vmMachine) SetOnIdle(hook func(m Machine) error) {
	m.VM.SetOnIdle(func(_ *vm.VM) error { return hook(m) })
}

func (m *vmMachine) RunStep(call Step, key string, attempt int, done func(m Machine, result vm.Value, err error) error) {
	m.VM.RunStep(call.(vmStep).StepCall, key, attempt, func(_ *vm.VM, v vm.Value, err error) error { return done(m, v, err) })
}

// Prepare, when set, makes what the machines run of a program, as a
// version is deployed: a program they cannot run is refused then.
var Prepare func(prog *program.Program) error

// WhereIn reads where the tasks of an instance are, by the format of its
// frozen state, for a machine other than the VM (internal/flowwasm).
var WhereIn = map[string]func(prog *program.Program, state []byte) ([]vm.Place, error){}

// Where reads where the tasks of a frozen instance are, in its program.
func Where(prog *program.Program, state []byte) ([]vm.Place, error) {
	var format struct {
		Format string `json:"format"`
	}
	json.Unmarshal(state, &format)
	if where := WhereIn[format.Format]; where != nil {
		return where(prog, state)
	}
	chunk, err := codegen.ChunkOf(prog)
	if err != nil {
		return nil, err
	}
	return vm.Where(chunk, state)
}

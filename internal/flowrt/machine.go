package flowrt

import (
	"database/sql"
	"encoding/json"
	"io"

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
	Start(chunk *vm.Chunk, function string, args ...[]byte) (vm.Value, error)
	StartAtStage(chunk *vm.Chunk, function, stage string, vars map[string]json.RawMessage) (vm.Value, error)
	StartStep(chunk *vm.Chunk, step, key string, attempt int, args ...[]byte) (vm.Value, error)
	Thaw(chunk *vm.Chunk, state []byte) (vm.Value, error)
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
	RunIn(chunk *vm.Chunk) bool
}

// Backends make machines: the VM's is the default (NewMachine).
var NewMachine = func() Machine { return &vmMachine{vm.NewVM()} }

// vmMachine is the virtual machine, as a Machine.
type vmMachine struct{ *vm.VM }

type vmStep struct{ *vm.StepCall }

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

// Shipped, when set, is given the module a version deployed came with, its
// program compiled where it was written for a machine other than the VM
// (internal/flowwasm).
var Shipped func(chunk *vm.Chunk, module []byte)

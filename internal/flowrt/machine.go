package flowrt

import (
	"database/sql"
	"encoding/json"
	"io"

	"github.com/qoqiflow/qoqi/internal/core"
	"github.com/qoqiflow/qoqi/internal/program"
	"github.com/qoqiflow/qoqi/internal/sqldb"
)

// Machine is what runs the program of an instance for the runtime: a
// machine of the WebAssembly backend (internal/wasmrt, wasm.go), or what a
// test puts in its place. The runtime only ever talks to it through this:
// values are copied out of the program (core.Value), and a program is named
// by the version deployed (program.Program), whatever runs it.
type Machine interface {
	SetClock(clock func() int64)
	SetStore(open func() (*sql.DB, sqldb.Kind, error))
	// SetServed gives the name the program is served under
	SetServed(name string)
	SetOutput(w io.Writer)
	SetFlowHost(host core.FlowHost)
	SetFlowContext(info *core.FlowContext)
	SetQueues(queues core.Queues)

	// The hooks: a stage passed, a value drawn, a step called, no task
	// able to go on
	SetOnStage(hook func(m Machine, name string) error)
	SetOnDraw(hook func(m Machine, fresh core.Drawn) core.Drawn)
	SetOnStep(hook func(m Machine, call Step) (core.Value, bool, error))
	SetOnIdle(hook func(m Machine) error)

	// Running a program: from the start of a function, from one of its
	// stages, a step on its own, or where it was frozen
	Start(prog *program.Program, function string, args ...[]byte) (core.Value, error)
	StartAtStage(prog *program.Program, function, stage string, vars map[string]json.RawMessage) (core.Value, error)
	StartStep(prog *program.Program, step, key string, attempt int, args ...[]byte) (core.Value, error)
	Thaw(prog *program.Program, state []byte) (core.Value, error)
	Freeze() ([]byte, error)

	// Values and data
	DataOf(v core.Value) ([]byte, error)
	ValueOfData(data []byte) (core.Value, error)

	// From the hooks: where the program is, and what it waits for
	TakeUndos(from string) []core.Undo
	Awaited() []string
	Arrived(name string)
	NextWake() int64
	Alone() bool
	StageData() (map[string]json.RawMessage, error)
	TaskName() string
	InStep() bool
	RunStep(call Step, key string, attempt int, done func(m Machine, result core.Value, err error) error)
	SleepUntil(moment int64) error
	AwaitUntil(name string, until int64) error
	TakeStoreTx(key string) (tx *sql.Tx, ended bool)
}

// Step is a call of a step, as the OnStep hook is asked about it.
type Step interface {
	Name() string
	Args() []core.Value
	Once() bool
	ByQueue() bool
	// Wait lets the task that calls the step wait until Give says what it
	// gave; frozen meanwhile, the task is at the call
	Wait() (core.Value, error)
	Give(result core.Value, err error)
	// RunIn has the step run in another version, if it has the step as it
	// is here
	RunIn(prog *program.Program) bool
}

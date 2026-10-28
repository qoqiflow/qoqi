package wasmrt

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"

	"github.com/qoqiflow/qoqi/internal/vm"
	"github.com/qoqiflow/qoqi/internal/wasmgen"
)

// Fixed places in memory (runtime/rt.h).
const (
	addrMode   = 16
	addrReason = 20

	modeRun    = 0
	modeUnwind = 1
	modeRewind = 2

	reasonThrow = 1
	reasonExit  = 2
	reasonGC    = 8
	reasonWait  = 9
	reasonYield = 10
	reasonTrace = 11
)

// Kinds of failure the runtime says (runtime/rt.h).
const (
	kindPanic   = 1
	kindMemory  = 6
	kindLibrary = 7
	kindOther   = 8
)

// Config is what a machine is given besides the program.
type Config struct {
	// Out is where print writes. Default: os.Stdout.
	Out io.Writer

	// Natives is the VM the natives of the standard library run on: its
	// arguments, output and limits are the program's. Default: a new one.
	Natives *vm.VM

	// SourceLine gives the text of a line, for the place of a failure.
	SourceLine func(file string, line int) (string, bool)

	// HeapLimit, in bytes; 0 for none.
	HeapLimit uint64

	// OnIdle is asked when no task can go on, with every task unwound:
	// it may wake one, freeze the program (return a *FrozenError made of
	// Freeze), or end it with an error. Without it, the machine waits for
	// the clock when a task does, and a deadlock is a failure.
	OnIdle func(m *Machine) error
}

// All machines of the process share one wazero runtime, where every
// module is compiled once: the runtime, each program, and the host module
// of each program, whose functions find their machine in the context of
// the call (machineOf). Each machine instantiates the three under names of
// its own, the program's imports resolved to its own instances.
var (
	shared     wazero.Runtime
	sharedOnce sync.Once
	rtCompiled wazero.CompiledModule
	rtErr      error
	programs   sync.Map // *wasmgen.Result -> *compiledProgram
	instances  atomic.Int64
)

type compiledProgram struct {
	program, host wazero.CompiledModule
}

type machineKey struct{}

func machineOf(ctx context.Context) *Machine { return ctx.Value(machineKey{}).(*Machine) }

func compiledOf(ctx context.Context, res *wasmgen.Result) (*compiledProgram, error) {
	sharedOnce.Do(func() {
		shared = wazero.NewRuntime(context.Background())
		rtCompiled, rtErr = shared.CompileModule(context.Background(), runtimeWasm)
	})
	if rtErr != nil {
		return nil, fmt.Errorf("the runtime: %w", rtErr)
	}
	if c, ok := programs.Load(res); ok {
		return c.(*compiledProgram), nil
	}
	host, err := hostModule(res).Compile(ctx)
	if err != nil {
		return nil, fmt.Errorf("the host module: %w", err)
	}
	program, err := shared.CompileModule(ctx, res.Wasm)
	if err != nil {
		return nil, fmt.Errorf("the program: %w", err)
	}
	c, _ := programs.LoadOrStore(res, &compiledProgram{program: program, host: host})
	return c.(*compiledProgram), nil
}

// Machine is a program instantiated, ready to run.
type Machine struct {
	ctx     context.Context
	runtime api.Module
	program api.Module
	host    api.Module
	mem     api.Memory
	res     *wasmgen.Result
	cfg     Config
	natives *vm.VM
	exports map[string]api.Function

	hostFns []func(args []uint64) uint64 // what each host import does, for this machine
	exit    error                        // the program asked to end
	failed  error                        // a host function failed for a reason of its own
	callers []int                        // the places of the calls in progress, once unwound to see them
	sched   *scheduler

	clock   func() int64
	wakes   chan *task    // tasks the world is done with (hooks.go)
	done    chan struct{} // closed with the machine
	pending int           // natives under way on goroutines of their own
	flow    flowState     // what the runtime of flows gave (flow.go)
}

// New instantiates a compiled program.
func New(ctx context.Context, res *wasmgen.Result, cfg Config) (*Machine, error) {
	if cfg.Out == nil {
		cfg.Out = os.Stdout
	}
	m := &Machine{res: res, cfg: cfg, natives: cfg.Natives, exports: map[string]api.Function{},
		wakes: make(chan *task, 256), done: make(chan struct{})}
	if m.natives == nil {
		m.natives = vm.NewVM()
	}
	m.natives.SetOutput(cfg.Out)
	m.natives.SetBlocking(m.blocking)

	c, err := compiledOf(ctx, res)
	if err != nil {
		return nil, err
	}
	n := instances.Add(1)
	var rtMod, hostMod api.Module
	m.ctx = experimental.WithImportResolver(context.WithValue(ctx, machineKey{}, m), func(name string) api.Module {
		switch name {
		case "rt":
			return rtMod
		case "host":
			return hostMod
		}
		return nil
	})
	m.hostFns = make([]func(args []uint64) uint64, len(res.Hosts))
	for i, h := range res.Hosts {
		m.hostFns[i] = m.hostFunction(h.Name)
	}
	if hostMod, err = shared.InstantiateModule(m.ctx, c.host, wazero.NewModuleConfig().WithName(fmt.Sprintf("host#%d", n))); err != nil {
		return nil, fmt.Errorf("the host module: %w", err)
	}
	m.host = hostMod
	if rtMod, err = shared.InstantiateModule(m.ctx, rtCompiled, wazero.NewModuleConfig().WithName(fmt.Sprintf("rt#%d", n))); err != nil {
		m.Close()
		return nil, fmt.Errorf("the runtime: %w", err)
	}
	m.runtime = rtMod
	m.mem = rtMod.Memory()

	// Room for the statics, which the program's data puts there
	if need := (res.StaticsEnd + 65535) / 65536; m.mem.Size()/65536 < need {
		if _, ok := m.mem.Grow(need - m.mem.Size()/65536); !ok {
			m.Close()
			return nil, errors.New("the memory cannot hold the program")
		}
	}
	prog, err := shared.InstantiateModule(m.ctx, c.program, wazero.NewModuleConfig().WithName(fmt.Sprintf("program#%d", n)))
	if err != nil {
		m.Close()
		return nil, fmt.Errorf("the program: %w", err)
	}
	m.program = prog

	m.rtCall("rt_inhibit", 1)
	m.rtCall("rt_init", uint64(res.StaticsEnd))
	m.rtCall("rt_init_funcs", uint64(len(res.Funcs)))
	for i, f := range res.Funcs {
		m.rtCall("rt_def_func", uint64(i), uint64(i), uint64(f.Arity), f.NameValue)
	}
	m.rtCall("rt_init_selectors", uint64(res.Selectors))
	for _, method := range res.Methods {
		m.rtCall("rt_def_method", method.Type, method.Name, uint64(method.Func), uint64(uint32(int32(method.Selector))))
	}
	m.rtCall("rt_init_once", uint64(res.Onces))
	m.rtCall("rt_init_chars")
	if cfg.HeapLimit > 0 {
		m.rtCall("rt_set_limit", cfg.HeapLimit)
	}
	m.rtCall("rt_inhibit", 0)
	return m, nil
}

// Close lets go of everything the machine holds.
//
// The modules are closed one by one, not the wazero runtime: closing it
// would take the compiled code out of the cache every machine shares.
func (m *Machine) Close() {
	if m.done != nil {
		select {
		case <-m.done:
		default:
			close(m.done)
		}
	}
	m.stopHooks()
	if m.natives != nil {
		// What the natives' VM holds of the machine: the VM may outlive it
		m.natives.SetBlocking(nil)
		m.natives.SetOnDraw(nil)
	}
	for _, mod := range []api.Module{m.program, m.runtime, m.host} {
		if mod != nil {
			mod.Close(m.ctx)
		}
	}
	m.program, m.runtime, m.host = nil, nil, nil
}

func (m *Machine) rtFunc(name string) api.Function {
	if f, ok := m.exports[name]; ok {
		return f
	}
	f := m.runtime.ExportedFunction(name)
	if f == nil {
		panic("the runtime has no function " + name)
	}
	m.exports[name] = f
	return f
}

// rtCall calls a function of the runtime from the host.
func (m *Machine) rtCall(name string, args ...uint64) uint64 {
	res, err := m.rtFunc(name).Call(m.ctx, args...)
	if err != nil {
		panic(fmt.Sprintf("%s: %v", name, err))
	}
	if len(res) > 0 {
		return res[0]
	}
	return 0
}

func (m *Machine) u32(at uint32) uint32 {
	v, _ := m.mem.ReadUint32Le(at)
	return v
}

func (m *Machine) setU32(at, v uint32) { m.mem.WriteUint32Le(at, v) }

// Run calls a function of the program, and runs the tasks it starts, to
// the end; it gives what the function returned. A failure of the program
// is a *vm.RuntimeError, as the VM's.
func (m *Machine) Run(entry string, args ...uint64) (vm.Value, error) {
	if m.program.ExportedFunction(entry) == nil {
		return vm.NewNull(), fmt.Errorf("the program has no function %s", entry)
	}
	return m.schedule(entry, args)
}

const nullBits = 0x7FF4000000000000

func (m *Machine) trap(err error) error {
	msg := err.Error()
	if strings.Contains(msg, "stack overflow") || strings.Contains(msg, "call stack exhausted") {
		return &vm.RuntimeError{Kind: vm.KindDepth, Message: "stack overflow: calls nested too deep"}
	}
	if m.failed != nil {
		return m.failed
	}
	return &vm.RuntimeError{Kind: vm.KindInternal, Message: "the program trapped: " + msg}
}

// failure makes the runtime's failure into the VM's.
func (m *Machine) failure() error {
	n := uint32(m.rtCall("rt_fail_ntrace"))
	trace := make([]int, n)
	for i := range trace {
		trace[i] = int(m.rtCall("rt_fail_trace", uint64(i)))
	}
	e := m.makeError(m.rtCall("rt_fail_kind"), m.text(uint32(m.rtCall("rt_fail_msg")), uint32(m.rtCall("rt_fail_msg_len"))), trace)
	m.rtCall("rt_clear")
	return e
}

func (m *Machine) text(at, n uint32) string {
	if n == 0 {
		return ""
	}
	b, _ := m.mem.Read(at, n)
	return string(b)
}

// makeError is a failure as the VM says it: its kind, its message, and
// the calls it went through, innermost first.
func (m *Machine) makeError(kind uint64, msg string, trace []int) *vm.RuntimeError {
	e := &vm.RuntimeError{Message: msg}
	switch kind {
	case kindPanic:
		e.Kind = vm.KindPanic
	case kindMemory:
		e.Kind = vm.KindMemory
	default:
		e.Kind = vm.KindOf(msg)
	}
	e.Stack = m.frames(trace, true)
	e.AtTheCall()
	return e
}

// frames are the places of a trace, as the VM lists its calls.
func (m *Machine) frames(trace []int, failing bool) []vm.StackFrame {
	var stack []vm.StackFrame
	for i, at := range trace {
		if at >= len(m.res.Places) {
			continue
		}
		place := m.res.Places[at]
		if strings.HasPrefix(place.Func, "$") {
			continue // the machinery
		}
		if i > 0 && strings.HasSuffix(place.Func, "."+vm.ShowMethod) {
			continue
		}
		frame := vm.StackFrame{Function: place.Func, File: place.Pos.File, Line: place.Pos.Line, Column: place.Pos.Col}
		if m.cfg.SourceLine != nil {
			frame.SourceLine, _ = m.cfg.SourceLine(place.Pos.File, place.Pos.Line)
		}
		stack = append(stack, frame)
	}
	return stack
}

// stringArray makes an array of texts in the program's heap.
func (m *Machine) stringArray(items []string) uint64 {
	m.rtCall("rt_inhibit", 1)
	defer m.rtCall("rt_inhibit", 0)
	arr := m.rtCall("rt_new_array", uint64(len(items)))
	for _, item := range items {
		m.rtCall("rt_push", arr, m.newString(item))
	}
	return arr
}

func frameParts(stack []vm.StackFrame) []string {
	var parts []string
	for _, f := range stack {
		parts = append(parts, f.Function, f.File, strconv.Itoa(f.Line), strconv.Itoa(f.Column))
	}
	return parts
}

// ---- Host functions ----

// hostModule is the host module of a program: each function calls what
// its machine made of it (hostFns).
func hostModule(res *wasmgen.Result) wazero.HostModuleBuilder {
	b := shared.NewHostModuleBuilder("host")
	b.NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, mod api.Module, stack []uint64) {
		m := machineOf(ctx)
		f := api.DecodeF64(stack[0])
		text := strconv.FormatFloat(f, 'g', -1, 64)
		m.mem.Write(uint32(stack[1]), []byte(text))
		stack[0] = uint64(len(text))
	}), []api.ValueType{api.ValueTypeF64, api.ValueTypeI32}, []api.ValueType{api.ValueTypeI32}).Export("format_float")

	b.NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, mod api.Module, stack []uint64) {
		m := machineOf(ctx)
		src, n, dst, room := uint32(stack[0]), uint32(stack[1]), uint32(stack[2]), uint32(stack[3])
		data, _ := m.mem.Read(src, n)
		q := strconv.Quote(string(data))
		if uint32(len(q)) <= room {
			m.mem.Write(dst, []byte(q))
		}
		stack[0] = uint64(len(q))
	}), []api.ValueType{api.ValueTypeI32, api.ValueTypeI32, api.ValueTypeI32, api.ValueTypeI32}, []api.ValueType{api.ValueTypeI32}).Export("quote")

	b.NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, mod api.Module, stack []uint64) {
		stack[0] = api.EncodeF64(math.Mod(api.DecodeF64(stack[0]), api.DecodeF64(stack[1])))
	}), []api.ValueType{api.ValueTypeF64, api.ValueTypeF64}, []api.ValueType{api.ValueTypeF64}).Export("fmod")

	for i, h := range res.Hosts {
		i, arity := i, h.Arity
		params := make([]api.ValueType, arity)
		for j := range params {
			params[j] = api.ValueTypeI64
		}
		b.NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(func(ctx context.Context, mod api.Module, stack []uint64) {
			args := append([]uint64(nil), stack[:arity]...)
			r := machineOf(ctx).hostFns[i](args)
			if len(stack) > 0 {
				stack[0] = r
			}
		}), params, []api.ValueType{api.ValueTypeI64}).Export(h.Name)
	}
	return b
}

// hostFunction is what a host import does.
func (m *Machine) hostFunction(name string) func(args []uint64) uint64 {
	if i := strings.LastIndexByte(name, '/'); i > 0 {
		name = name[:i] // print/3: print with three arguments
	}
	if fn := m.taskNative(name); fn != nil {
		return fn
	}
	if fn := m.flowFunction(name); fn != nil {
		return fn
	}
	if waitingNatives[name] {
		return m.waitingNative(name)
	}
	switch name {
	case "print", "print_line":
		end := ""
		if name == "print_line" {
			end = "\n"
		}
		return func(args []uint64) uint64 {
			parts := make([]string, len(args))
			for i, a := range args {
				parts[i] = m.stringAt(a)
			}
			fmt.Fprint(m.cfg.Out, strings.Join(parts, " ")+end)
			return nullBits
		}
	case "panic":
		return func(args []uint64) uint64 {
			parts := make([]string, len(args))
			for i, a := range args {
				parts[i] = m.stringAt(a)
			}
			m.fail(kindPanic, strings.Join(parts, " "))
			return 0
		}
	case "std.result.callers":
		return func(args []uint64) uint64 {
			if m.callers == nil {
				m.rtCall("rt_start_trace")
				return 0
			}
			stack := m.frames(m.callers, false)
			m.callers = nil
			return m.stringArray(frameParts(stack))
		}
	case "std.result.failure":
		return func(args []uint64) uint64 {
			kind := m.rtCall("rt_prot_kind")
			if kind == 0 {
				return m.stringArray(nil)
			}
			n := uint32(m.rtCall("rt_prot_ntrace"))
			trace := make([]int, n)
			for i := range trace {
				trace[i] = int(m.rtCall("rt_prot_trace", uint64(i)))
			}
			e := m.makeError(kind, m.text(uint32(m.rtCall("rt_prot_msg")), uint32(m.rtCall("rt_prot_msg_len"))), trace)
			m.rtCall("rt_prot_clear")
			return m.stringArray(append([]string{string(e.Kind), e.Message}, frameParts(e.Stack)...))
		}
	case "__cast":
		return func(args []uint64) uint64 {
			if _, ok := m.native("__cast", args); !ok {
				return 0
			}
			return args[0] // the value itself
		}
	}
	return func(args []uint64) uint64 {
		r, ok := m.native(name, args)
		if !ok {
			return 0
		}
		return r
	}
}

// fail fails the program from a host function.
func (m *Machine) fail(kind uint32, msg string) {
	at := uint32(m.rtCall("rt_scratch", uint64(len(msg)+1)))
	m.mem.Write(at, []byte(msg))
	m.rtCall("rt_fail", uint64(kind), uint64(at), uint64(len(msg)))
}

// native calls a native of the standard library on the VM, its arguments
// copied there and its result copied back.
func (m *Machine) native(name string, args []uint64) (uint64, bool) {
	defer m.release()
	vals, ok := m.nativeArgs(name, args)
	if !ok {
		return 0, false
	}
	m.stepContext(m.sched.running)
	result, err := m.natives.CallNative(name, vals)
	if err != nil {
		m.raise(err)
		return 0, false
	}
	return m.nativeResult(result, nil), true
}

// nativeArgs are the arguments of a native, copied to the VM it runs on.
func (m *Machine) nativeArgs(name string, args []uint64) ([]vm.Value, bool) {
	vals := make([]vm.Value, len(args))
	for i, a := range args {
		v, err := m.toVM(a, 0)
		if err != nil {
			m.fail(kindOther, fmt.Sprintf("%s: %v", name, err))
			return nil, false
		}
		vals[i] = m.natives.Pin(v)
	}
	return vals, true
}

// nativeResult is what a native gave, copied into the program's memory,
// or 0 once its error is raised.
func (m *Machine) nativeResult(result vm.Value, err error) uint64 {
	if err != nil {
		m.raise(err)
		return 0
	}
	m.rtCall("rt_inhibit", 1)
	defer m.rtCall("rt_inhibit", 0)
	return m.fromVM(result, 0)
}

// release lets go of what the natives made, unless one is under way on a
// goroutine of its own, which still holds its arguments.
func (m *Machine) release() {
	if m.pending == 0 {
		m.natives.Release()
	}
}

// raise makes an error of Go the program's: a failure, or the program
// ending (std.os.exit, a step that asks to be run again).
func (m *Machine) raise(err error) {
	if vm.Leaving(err) {
		m.exit = err
		m.rtCall("rt_exit")
		return
	}
	kind, msg := vm.FailureKind(err)
	code := uint32(kindOther)
	switch kind {
	case vm.KindPanic:
		code = kindPanic
	case vm.KindMemory:
		code = kindMemory
	case vm.KindLibrary:
		code = kindLibrary
	}
	m.fail(code, msg)
}

// stringAt is the text of a text value of the program.
func (m *Machine) stringAt(v uint64) string {
	if v&kindMask != kindHeap {
		return ""
	}
	at := uint32(v & payloadMask)
	if b, _ := m.mem.ReadByte(at); b != tString {
		return ""
	}
	n := m.u32(at + 8)
	data, _ := m.mem.Read(at+16, n)
	return string(data)
}

var errNoBridge = errors.New("this value cannot be handed to the standard library yet")

func le32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

package wasmrt

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"weak"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"

	"github.com/qoqiflow/qoqi/internal/core"
	"github.com/qoqiflow/qoqi/internal/ir"
	"github.com/qoqiflow/qoqi/internal/natives"
	"github.com/qoqiflow/qoqi/internal/program"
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

	// Natives is what the natives of the standard library keep, and are
	// given: the program's arguments, its input. Default: a new one.
	Natives *natives.Context

	// SourceLine gives the text of a line, for the place of a failure.
	SourceLine func(file string, line int) (string, bool)

	// Program is the program the machine runs, for what extends it
	// (Host.Program): a trial of flow.test runs it again.
	Program *program.Program

	// Flow describes the current instance when the runtime runs one.
	Flow *core.FlowContext

	// HeapLimit, in bytes; 0 for none.
	HeapLimit uint64

	// MaxDepth is how deep calls may nest (default DefaultMaxDepth);
	// deeper fails, as a stack overflow. Steps is how many calls and turns
	// of loops the program may make, 0 for no end: past it, it stops.
	MaxDepth int
	Steps    uint64

	// Permit, when set, says which natives the program may call: one it
	// may not fails when called.
	Permit func(name string) bool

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
	modules    sync.Map // weak.Pointer[wasmgen.Result] -> *ofModule
	instances  atomic.Int64
)

type compiledProgram struct {
	program, host wazero.CompiledModule
}

type machineKey struct{}

func machineOf(ctx context.Context) *Machine { return ctx.Value(machineKey{}).(*Machine) }

func compiledOf(ctx context.Context, res *wasmgen.Result) (*compiledProgram, error) {
	sharedOnce.Do(func() {
		shared = wazero.NewRuntimeWithConfig(context.Background(), wazero.NewRuntimeConfig().WithCompilationCache(diskCache()))
		rtCompiled, rtErr = shared.CompileModule(countingCtx(context.Background()), runtimeWasm)
	})
	if rtErr != nil {
		return nil, fmt.Errorf("the runtime: %w", rtErr)
	}
	of := ofModuleOf(res)
	of.mu.Lock()
	defer of.mu.Unlock()
	if of.compiled != nil {
		return of.compiled, nil
	}
	host, err := hostModule(res).Compile(ctx)
	if err != nil {
		return nil, fmt.Errorf("the host module: %w", err)
	}
	program, err := shared.CompileModule(countingCtx(ctx), res.Wasm)
	if err != nil {
		return nil, fmt.Errorf("the program: %w", err)
	}
	of.compiled = &compiledProgram{program: program, host: host}
	return of.compiled, nil
}

// ofModule is what the machines of a module keep for the next: the module
// compiled, and the instances left. It goes with the module: once nothing
// holds the module, it is closed, and its instances are.
type ofModule struct {
	idOnce   sync.Once
	id       string
	mu       sync.Mutex
	compiled *compiledProgram
	pool     pool
}

func ofModuleOf(res *wasmgen.Result) *ofModule {
	key := weak.Make(res)
	if of, ok := modules.Load(key); ok {
		return of.(*ofModule)
	}
	of, loaded := modules.LoadOrStore(key, &ofModule{})
	if !loaded {
		runtime.AddCleanup(res, func(key weak.Pointer[wasmgen.Result]) {
			if of, ok := modules.LoadAndDelete(key); ok {
				of.(*ofModule).close()
			}
		}, key)
	}
	return of.(*ofModule)
}

func (of *ofModule) close() {
	ctx := context.Background()
	of.pool.mu.Lock()
	idle := of.pool.idle
	of.pool.idle = nil
	of.pool.mu.Unlock()
	for _, inst := range idle {
		inst.close(ctx)
	}
	of.mu.Lock()
	defer of.mu.Unlock()
	if of.compiled != nil {
		of.compiled.program.Close(ctx)
		of.compiled.host.Close(ctx)
		of.compiled = nil
	}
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
	natives *natives.Context
	exports map[string]api.Function

	hostFns   []func(args []uint64) uint64 // what each host import does, for this machine
	inst      *instance
	broken    bool  // it trapped: its instance is not taken again
	exit      error // the program asked to end
	failed    error // a host function failed for a reason of its own
	callers   []int // the places of the calls in progress, once unwound to see them
	protected []int // those where attempt took the failure it keeps
	sched     *scheduler

	watchDone chan struct{} // the context observer must release memory before reuse
	stop      chan struct{} // closed once interrupted
	stopped   atomic.Bool
	fuelLeft  int64 // the steps the program may still take, past its slice of fuel

	clock     func() int64
	wakes     chan *task     // tasks the world is done with (hooks.go)
	done      chan struct{}  // closed with the machine
	flow      flowState      // what the runtime of flows gave (flow.go)
	casts     *caster        // the descriptors and codes read (cast.go)
	funcIndex map[string]int // the functions of the program by name (reflect.go)
}

// New instantiates a compiled program.
func New(ctx context.Context, res *wasmgen.Result, cfg Config) (*Machine, error) {
	if cfg.Out == nil {
		cfg.Out = os.Stdout
	}
	m := &Machine{res: res, cfg: cfg, natives: cfg.Natives,
		wakes: make(chan *task, 256), done: make(chan struct{}), stop: make(chan struct{})}
	if m.natives == nil {
		m.natives = natives.NewContext()
	}
	m.natives.Out = cfg.Out
	m.natives.Blocking = m.blocking
	m.natives.Background = m.background
	m.natives.Done = m.done

	m.ctx = context.WithValue(ctx, machineKey{}, m)
	m.hostFns = make([]func(args []uint64) uint64, len(res.Hosts))
	for i, h := range res.Hosts {
		m.hostFns[i] = m.hostFunction(h.Name)
	}
	inst, fresh, err := takeInstance(ctx, m, res)
	if err != nil {
		return nil, err
	}
	m.use(inst)
	if !fresh {
		// What the machine before left: the memory is as the program's
		// starts, and the runtime is told how much there is
		mem, _ := m.mem.Read(0, inst.dirty)
		clear(mem)
		inst.pool.restore(m.mem)
		m.rtCall("rt_memory_grown")
	}
	m.rtCall("rt_set_limit", cfg.HeapLimit)
	m.setGuards()
	// A context done interrupts the program
	if ctx.Done() != nil {
		m.watchDone = make(chan struct{})
		go func() {
			defer close(m.watchDone)
			select {
			case <-ctx.Done():
				m.Interrupt()
			case <-m.done:
			}
		}()
	}
	return m, nil
}

// instance is the three modules of a machine: kept once it is closed, for
// the next machine of the same program (pool).
type instance struct {
	pool                   *pool
	host, runtime, program api.Module
	exports                map[string]api.Function // of the runtime
	entries                map[string]api.Function // of the program
	dirty                  uint32                  // the memory used, which the next machine clears
}

// pool keeps the instances of a program that no machine uses, and the
// memory a new one starts with.
type pool struct {
	mu       sync.Mutex
	idle     []*instance
	pristine []byte   // the blocks of the memory that are not zeros, once initialized
	blocks   []uint32 // which they are
	top      uint32
	offsets  []int32 // of each block in pristine, -1 for zeros
}

const poolSize = 8

func poolOf(res *wasmgen.Result) *pool {
	return &ofModuleOf(res).pool
}

// takeInstance is an instance the program had left, or a new one, made and
// initialized; fresh says which.
func takeInstance(ctx context.Context, m *Machine, res *wasmgen.Result) (*instance, bool, error) {
	p := poolOf(res)
	p.mu.Lock()
	if n := len(p.idle); n > 0 {
		inst := p.idle[n-1]
		p.idle = p.idle[:n-1]
		p.mu.Unlock()
		return inst, false, nil
	}
	p.mu.Unlock()

	c, err := compiledOf(ctx, res)
	if err != nil {
		return nil, false, err
	}
	n := instances.Add(1)
	inst := &instance{pool: p, exports: map[string]api.Function{}, entries: map[string]api.Function{}}
	link := experimental.WithImportResolver(m.ctx, func(name string) api.Module {
		switch name {
		case "rt":
			return inst.runtime
		case "host":
			return inst.host
		}
		return nil
	})
	fail := func(what string, err error) (*instance, bool, error) {
		inst.close(m.ctx)
		return nil, false, fmt.Errorf("%s: %w", what, err)
	}
	if inst.host, err = shared.InstantiateModule(link, c.host, wazero.NewModuleConfig().WithName(fmt.Sprintf("host#%d", n))); err != nil {
		return fail("the host module", err)
	}
	if inst.runtime, err = shared.InstantiateModule(link, rtCompiled, wazero.NewModuleConfig().WithName(fmt.Sprintf("rt#%d", n))); err != nil {
		return fail("the runtime", err)
	}
	mem := inst.runtime.Memory()
	// Room for the statics, which the program's data puts there
	if need := (res.StaticsEnd + 65535) / 65536; mem.Size()/65536 < need {
		if _, ok := mem.Grow(need - mem.Size()/65536); !ok {
			return fail("the memory", errors.New("it cannot hold the program"))
		}
	}
	if inst.program, err = shared.InstantiateModule(link, c.program, wazero.NewModuleConfig().WithName(fmt.Sprintf("program#%d", n))); err != nil {
		return fail("the program", err)
	}
	m.use(inst)
	m.rtCall("rt_inhibit", 1)
	m.rtCall("rt_init", uint64(res.StaticsEnd))
	m.rtCall("rt_init_funcs", uint64(len(res.Funcs)))
	for i, f := range res.Funcs {
		m.rtCall("rt_def_func", uint64(i), uint64(i), uint64(f.Arity), f.NameValue)
	}
	m.rtCall("rt_init_selectors", uint64(res.Selectors))
	for _, method := range res.Methods {
		m.rtCall("rt_def_method", method.Type, method.Name, uint64(method.Func), uint64(uint32(int32(method.Selector))), method.For)
	}
	m.rtCall("rt_init_once", uint64(res.Onces))
	m.rtCall("rt_init_chars")
	m.rtCall("rt_inhibit", 0)
	inst.dirty = uint32(m.rtCall("rt_heap_top"))
	p.keepPristine(m.mem, inst.dirty)
	return inst, true, nil
}

// keepPristine keeps the memory of a program just initialized, once.
func (p *pool) keepPristine(mem api.Memory, top uint32) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.top != 0 {
		return
	}
	data, _ := mem.Read(0, top)
	for at := uint32(0); at < top; at += blockSize {
		block := data[at:min(at+blockSize, top)]
		if zeros(block) {
			p.offsets = append(p.offsets, -1)
		} else {
			p.offsets = append(p.offsets, int32(len(p.pristine)))
			p.blocks = append(p.blocks, at/blockSize)
			p.pristine = append(p.pristine, block...)
		}
	}
	p.top = top
}

// same says whether a block of memory is what it is as the program
// starts.
func (p *pool) same(at uint32, block []byte) bool {
	i := int(at / blockSize)
	if at >= p.top || i >= len(p.offsets) || p.offsets[i] < 0 {
		return zeros(block)
	}
	start := int(p.offsets[i])
	// The initial heap may end partway through this block. As the
	// program allocates, the rest of the block grows out of zeros.
	n := min(len(block), int(p.top-at))
	return bytes.Equal(block[:n], p.pristine[start:start+n]) && zeros(block[n:])
}

// restore writes the memory a program starts with over zeros.
func (p *pool) restore(mem api.Memory) {
	data, _ := mem.Read(0, p.top)
	from := p.pristine
	for _, b := range p.blocks {
		at := b * blockSize
		from = from[copy(data[at:min(at+blockSize, p.top)], from):]
	}
}

// use has the machine run on an instance.
func (m *Machine) use(inst *instance) {
	m.inst = inst
	m.host, m.runtime, m.program = inst.host, inst.runtime, inst.program
	m.mem = inst.runtime.Memory()
	m.exports = inst.exports
}

func (inst *instance) close(ctx context.Context) {
	for _, mod := range []api.Module{inst.program, inst.runtime, inst.host} {
		if mod != nil {
			mod.Close(ctx)
		}
	}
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
	// Join the context observer even if both channels are ready so it
	// cannot outlive this machine.
	if m.watchDone != nil {
		<-m.watchDone
	}
	m.stopHooks()
	// A failed turn may have left other steps mid-transaction. A standalone
	// StartStep (undo or a newer version) still hands its result to the
	// parent after Close, so only the machine owning the turn cleans up.
	if m.flow.onStep != nil {
		m.natives.AbortStoreTxs()
		for _, remote := range m.flow.remote {
			remote.AbortStoreTxs()
		}
	}
	printCounts()
	if m.natives != nil {
		// What the natives hold of the machine: they may outlive it
		m.natives.Blocking, m.natives.Background, m.natives.Draw = nil, nil, nil
	}
	if inst := m.inst; inst != nil {
		m.inst = nil
		p := inst.pool
		kept := false
		if !m.broken {
			// Taken by the next machine of the program
			inst.dirty = max(inst.dirty, uint32(m.rtCall("rt_heap_top")))
			p.mu.Lock()
			if len(p.idle) < poolSize {
				p.idle = append(p.idle, inst)
				kept = true
			}
			p.mu.Unlock()
		}
		if !kept {
			inst.close(m.ctx)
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
// is a *core.RuntimeError, as the VM's.
func (m *Machine) Run(entry string, args ...uint64) (core.Value, error) {
	if m.entry(entry) == nil {
		return core.NewNull(), fmt.Errorf("the program has no function %s", entry)
	}
	return m.schedule(entry, args)
}

const nullBits = 0x7FF4000000000000

func (m *Machine) trap(err error) error {
	m.broken = true
	msg := err.Error()
	if strings.Contains(msg, "stack overflow") || strings.Contains(msg, "call stack exhausted") {
		return &core.RuntimeError{Kind: core.KindDepth, Message: "stack overflow: calls nested too deep"}
	}
	if m.failed != nil {
		return m.failed
	}
	return &core.RuntimeError{Kind: core.KindInternal, Message: "the program trapped: " + msg}
}

// failure makes the runtime's failure into the VM's.
func (m *Machine) failure() error {
	trace := m.traceOf("rt_fail")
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
func (m *Machine) makeError(kind uint64, msg string, trace []int) *core.RuntimeError {
	e := &core.RuntimeError{Message: msg}
	switch kind {
	case kindInterrupted, kindBudget:
		e.Kind, e.Message = m.stopMessage(kind, msg)
		e.Stack = m.frames(trace, true)
		return e
	case kindPanic:
		e.Kind = core.KindPanic
	case kindMemory:
		e.Kind = core.KindMemory
	default:
		e.Kind = core.KindOf(msg)
	}
	e.Stack = m.frames(trace, true)
	e.AtTheCall()
	return e
}

// frames are the places of a trace, as the VM lists its calls.
func (m *Machine) frames(trace []int, failing bool) []core.StackFrame {
	var stack []core.StackFrame
	for i, at := range trace {
		if at >= len(m.res.Places) {
			continue
		}
		place := m.res.Places[at]
		if strings.HasPrefix(place.Func, "$") {
			continue // the machinery
		}
		if i > 0 && strings.HasSuffix(place.Func, "."+ir.ShowMethod) {
			continue
		}
		frame := core.StackFrame{Function: place.Written, File: place.Pos.File, Line: place.Pos.Line, Column: place.Pos.Col}
		if m.cfg.SourceLine != nil {
			frame.SourceLine, _ = m.cfg.SourceLine(place.Pos.File, place.Pos.Line)
		}
		stack = append(stack, frame)
	}
	return stack
}

// copyArrays detaches nested array storage too, preserving shared children
// and cycles. The work list keeps deeply nested input off the Go stack.
// Until we return, the newly allocated arrays have no roots in Wasm.
func (m *Machine) copyArrays(root uint64) uint64 {
	if kind, _ := m.heapKind(root); kind != tArray {
		return root
	} // optional null
	m.rtCall("rt_inhibit", 1)
	defer m.rtCall("rt_inhibit", 0)
	seen := map[uint64]uint64{}
	var pending []uint64
	copyOf := func(v uint64) uint64 {
		if kind, _ := m.heapKind(v); kind != tArray {
			return v
		}
		if copy, ok := seen[v]; ok {
			return copy
		}
		n := m.u32(uint32(v&payloadMask) + 8)
		seen[v] = m.rtCall("rt_new_array", uint64(n))
		pending = append(pending, v)
		return seen[v]
	}
	result := copyOf(root)
	for len(pending) > 0 {
		v := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for _, item := range m.arrayItems(v) {
			m.rtCall("rt_push", seen[v], copyOf(item))
		}
	}
	return result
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

func frameParts(stack []core.StackFrame) []string {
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
		stack[0] = uint64(machineOf(ctx).refuel())
	}), nil, []api.ValueType{api.ValueTypeI64}).Export("refuel")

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
	if !m.permitted(name) {
		return func(args []uint64) uint64 {
			m.fail(kindLibrary, name+": this program is not permitted to use it")
			return 0
		}
	}
	if fn := m.taskNative(name); fn != nil {
		return fn
	}
	if fn := m.flowFunction(name); fn != nil {
		return fn
	}
	if fn := extensions[name]; fn != nil {
		return m.extension(name, fn)
	}
	if waitingNatives[name] {
		return m.waitingNative(name)
	}
	if fn := m.reflectNative(name); fn != nil {
		return fn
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
	case "$protect_failed":
		// attempt took a failure: what it went through ends there, the
		// calls in progress are the rest of it
		return func(args []uint64) uint64 {
			if m.callers == nil {
				m.rtCall("rt_start_trace")
				return 0
			}
			m.protected = m.callers
			m.callers = nil
			m.rtCall("rt_protect_failed")
			return nullBits
		}
	case "std.trace.publish":
		return m.publishTrace
	case "std.trace.totalSince":
		return m.traceTotal
	case "std.runtime.snapshot":
		return m.snapshot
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
			trace := append(m.traceOf("rt_prot"), m.protected...)
			m.protected = nil
			e := m.makeError(kind, m.text(uint32(m.rtCall("rt_prot_msg")), uint32(m.rtCall("rt_prot_msg_len"))), trace)
			m.rtCall("rt_prot_clear")
			return m.stringArray(append([]string{string(e.Kind), e.Message}, frameParts(e.Stack)...))
		}
	case "__cast", "__is":
		// What the runtime leaves: a function's type, a generic type, and
		// the messages. A third argument is the value whose type
		// arguments the type is read from
		return func(args []uint64) uint64 {
			c := m.caster()
			descriptor := m.stringAt(args[1])
			var typ *castType
			var err error
			if len(args) == 3 {
				typ, err = c.selfType(descriptor, args[2])
			} else {
				typ, err = c.typeFor(descriptor)
			}
			if err != nil {
				m.raiseNative(name, err)
				return 0
			}
			if name == "__is" {
				if typ.matches(args[0]) {
					return trueBits
				}
				return falseBits
			}
			if err := c.castTo(args[0], typ); err != nil {
				m.fail(kindCode(core.KindCast), err.Error())
				return 0
			}
			return args[0] // the value itself
		}
	case "__array_ref":
		return func(args []uint64) uint64 {
			if kind, _ := m.heapKind(args[0]); kind != tArray {
				m.fail(kindCode(core.KindCast), "expected an array")
				return 0
			}
			return args[0]
		}
	case "__array_copy":
		return func(args []uint64) uint64 { return m.copyArrays(args[0]) }
	case "__carry":
		return func(args []uint64) uint64 {
			if err := m.caster().carry(args[0], m.stringAt(args[1]), args[2]); err != nil {
				m.raiseNative(name, err)
				return 0
			}
			return args[0]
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

// native calls a native of the standard library, its arguments copied
// out of the program's memory and its result copied back.
func (m *Machine) native(name string, args []uint64) (uint64, bool) {
	vals, ok := m.nativeArgs(name, args)
	if !ok {
		return 0, false
	}
	m.stepContext(m.sched.running)
	result, err := natives.Call(m.natives, name, vals)
	if err != nil {
		m.raiseNative(name, err)
		return 0, false
	}
	return m.nativeResult(name, result, nil), true
}

// nativeArgs are the arguments of a native, as Go has them.
func (m *Machine) nativeArgs(name string, args []uint64) ([]natives.Value, bool) {
	vals := make([]natives.Value, len(args))
	for i, a := range args {
		v, err := m.toGo(a, 0)
		if err != nil {
			m.fail(kindOther, fmt.Sprintf("%s: %v", name, err))
			return nil, false
		}
		vals[i] = v
	}
	return vals, true
}

// nativeResult is what a native gave, copied into the program's memory,
// or 0 once its error is raised.
func (m *Machine) nativeResult(name string, result natives.Value, err error) uint64 {
	if err != nil {
		m.raiseNative(name, err)
		return 0
	}
	m.rtCall("rt_inhibit", 1)
	defer m.rtCall("rt_inhibit", 0)
	return m.fromGo(result)
}

// raiseNative makes the error of a native the program's, as the VM says
// it: named as the program calls the native, std.math.sqrt: ..., but for
// running out of memory, and for what the compiler calls (__cast), which
// the program wrote as an operator.
func (m *Machine) raiseNative(name string, err error) {
	if natives.Leaving(err) || core.Leaving(err) {
		m.raise(err)
		return
	}
	if p, ok := err.(*natives.PanicError); ok {
		m.fail(kindPanic, p.Message)
		return
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, "out of memory") && !strings.HasPrefix(name, "__") {
		msg = name + ": " + msg
	}
	m.fail(kindCode(core.KindOf(msg)), msg)
}

func kindCode(kind core.ErrorKind) uint32 {
	switch kind {
	case core.KindPanic:
		return kindPanic
	case core.KindBounds:
		return 2
	case core.KindCast:
		return 3
	case core.KindArithmetic:
		return 4
	case core.KindDepth:
		return 5
	case core.KindMemory:
		return kindMemory
	case core.KindLibrary:
		return kindLibrary
	}
	return kindOther
}

// raise makes an error of Go the program's: a failure, or the program
// ending (std.os.exit, a step that asks to be run again).
func (m *Machine) raise(err error) {
	if core.Leaving(err) || natives.Leaving(err) {
		m.exit = err
		m.rtCall("rt_exit")
		return
	}
	kind, msg := core.FailureKind(err)
	m.fail(kindCode(kind), msg)
}

// stringAt is the text of a text value of the program.
func (m *Machine) stringAt(v uint64) string {
	if v&kindMask != kindHeap {
		return ""
	}
	at := uint32(v & payloadMask)
	switch b, _ := m.mem.ReadByte(at); b {
	case tString:
	case tRope:
		at = uint32(m.rtCall("rt_flat", v)) // written out, once
	default:
		return ""
	}
	n := m.u32(at + 8)
	data, _ := m.mem.Read(at+16, n)
	return string(data)
}

var errNoBridge = errors.New("this value cannot be handed to the standard library yet")

func le32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

// entry is a function of the program, to start a task at.
func (m *Machine) entry(name string) api.Function {
	if f, ok := m.inst.entries[name]; ok {
		return f
	}
	f := m.program.ExportedFunction(name)
	m.inst.entries[name] = f
	return f
}

// diskCache keeps what wazero compiled across processes, in the user's
// cache: qoqi run compiles the runtime once, and a program again only
// when it changed. In memory only when there is no such folder.
func diskCache() wazero.CompilationCache {
	if dir, err := os.UserCacheDir(); err == nil {
		if cache, err := wazero.NewCompilationCacheWithDir(filepath.Join(dir, "qoqi", "wasm")); err == nil {
			return cache
		}
	}
	return wazero.NewCompilationCache()
}

// Collections is how many times the collector ran in the program's
// memory.
func (m *Machine) Collections() uint64 { return m.rtCall("rt_collections") }

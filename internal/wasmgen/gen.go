// Package wasmgen compiles the IR of a program to a WebAssembly module
// that runs against the runtime of internal/wasmrt (see
// docs/internals/wasm.md).
//
// # Unwinding
//
// One mechanism serves everything that interrupts the program: a failure,
// a collection, a wait, a task giving the turn. The runtime or the host
// sets MODE (a word of memory) to unwinding, with a REASON, and returns.
// After every call that can lead there, the code checks MODE:
//
//   - for a failure, a function with a handler there (a defer) goes on at
//     it; the others tell the runtime where they were and return;
//   - for anything else, the function writes its registers and where it
//     was into a frame, on a stack in memory, and returns. The host does
//     what was asked (collects, with every register in the frames; keeps
//     the memory while the program waits) and calls the entry again with
//     MODE set to rewinding: every function takes its frame back and
//     makes the call it was in again.
//
// So a function is a state machine: its blocks, and a new case at every
// call that can suspend it, are the cases of a loop that a br_table
// dispatches. What it pays depends on what it can do (its class): a
// function that can neither fail nor be suspended is plain code; one that
// can only fail checks MODE after its calls; only one that can be
// suspended has frames.
package wasmgen

import (
	"fmt"
	"sort"

	"github.com/qoqiflow/qoqi/internal/ir"
	"github.com/qoqiflow/qoqi/internal/token"
)

// Fixed places in memory the generated code reads (runtime/rt.h).
const (
	addrMode   = 16
	addrReason = 20

	modeUnwind    = 1
	modeRewind    = 2
	reasonThrow   = 1
	reasonSuspend = 8
)

// Options says where the statics go and what the host provides.
type Options struct {
	// HeapBase is where the statics start: the runtime's __heap_base.
	HeapBase uint32

	// Waits says which of the host's functions can wait.
	Waits func(name string) bool
}

// FuncInfo is a function of the module: index i in Funcs is its number in
// the table, and what rt_func_value(i) gives.
type FuncInfo struct {
	Name      string
	Arity     int
	NameValue uint64 // the static text of its name
	Helper    bool
	Step      bool // a step of a flow
	Once      bool // a step that returns a std.flow.Settled
	ByQueue   bool // a step the application carries out
	Signature string
}

// StageInfo is where a stage of a flow is in the function that passes it:
// the case of the call that passes it, and where each variable alive
// there is in a frame of the function. An instance is taken up from the
// stage by a frame made so, rewound (wasmrt's StartAtStage).
type StageInfo struct {
	Case       int
	FrameSize  int             // bytes: the i64 locals, then the state
	Vars       []string        // in the order the host is given them
	Locals     map[string]int  // a variable: its local, a word of the frame
	Cells      map[string]bool // a variable closures capture: its local holds a cell
	CellLocals []int           // every local that holds a cell, a variable of the stage or not
}

// MethodInfo is a method of a type, for rt_def_method.
type MethodInfo struct {
	Type, Name uint64 // static texts
	Func       int
	Selector   int    // its name's number, -1 if no instruction asks for it
	For        uint64 // of a method made for some type arguments, their code (ir.Method.For); null otherwise
}

// HostImport is a function of the host the module calls.
type HostImport struct {
	Name  string
	Arity int
}

// Place is where a call is, for the stack of a failure.
type Place struct {
	Func    string
	Pos     token.Position
	Written string // the function as a person reads its name (ir.Function.WrittenName)
}

// Result is a compiled module and what the host needs to run it.
type Result struct {
	Wasm       []byte
	StaticsEnd uint32
	Funcs      []FuncInfo
	Methods    []MethodInfo
	Onces      int
	Selectors  int
	Stages     map[string]map[string]StageInfo // by function, then by stage
	Places     []Place
	Hosts      []HostImport

	// Waiting are the functions of the program that can be suspended,
	// and so are compiled with frames.
	Waiting []string

	// What the program tells the runtime of its types (ir.Program)
	Types  map[string]*ir.TypeDecl
	Held   map[string]*ir.HeldDecl
	Traits map[string]string
	// Private: the priv fields of each struct, hidden from reflection
	Private map[string][]string
}

type gen struct {
	prog      *ir.Program
	opts      Options
	statics   *statics
	defined   map[string]*ir.Function
	funcIndex map[string]int
	onceIndex map[string]int
	fns       []*lfn
	classOf   map[string]class
	hosts     map[string]int // arity
	rtUsed    map[string]bool
	index     map[string]uint32 // function index space: imports, then defined
	places    []Place
	placeOf   map[Place]int
	selectors map[string]int // the names of methods asked for on values, numbered
	stages    map[string]map[string]StageInfo
	mod       module
}

// selector is the number of a method's name, for the tables of methods
// the shapes of each type hold.
func (g *gen) selector(name string) int {
	if n, ok := g.selectors[name]; ok {
		return n
	}
	n := len(g.selectors)
	g.selectors[name] = n
	return n
}

// Generate compiles prog.
func Generate(prog *ir.Program, opts Options) (*Result, error) {
	g := &gen{
		prog:      prog,
		opts:      opts,
		statics:   &statics{base: opts.HeapBase, index: map[string]uint32{}},
		defined:   map[string]*ir.Function{},
		funcIndex: map[string]int{},
		onceIndex: map[string]int{},
		classOf:   map[string]class{},
		hosts:     map[string]int{},
		rtUsed:    map[string]bool{},
		index:     map[string]uint32{},
		placeOf:   map[Place]int{},
		selectors: map[string]int{},
		stages:    map[string]map[string]StageInfo{},
	}
	if g.statics.base == 0 {
		g.statics.base = 1 << 16
	}
	return g.run()
}

// reachable keeps the functions the program can come to run, as codegen
// does: main and the entries, what they name, the methods of every name
// asked for on a value, and the shows and equalities the runtime calls.
func reachable(prog *ir.Program) []*ir.Function {
	byName := map[string]*ir.Function{}
	for _, fn := range prog.Functions {
		byName[fn.Name] = fn
	}
	if _, ok := byName["main"]; !ok {
		return prog.Functions
	}
	methods := map[string][]*ir.Function{}
	for _, m := range prog.Methods {
		if fn, ok := byName[m.Func]; ok {
			methods[m.Name] = append(methods[m.Name], fn)
		}
	}
	seen := map[*ir.Function]bool{}
	var work []*ir.Function
	reach := func(fn *ir.Function) {
		if fn != nil && !seen[fn] {
			seen[fn] = true
			work = append(work, fn)
		}
	}
	reach(byName["main"])
	for _, fn := range prog.Functions {
		if fn.Entry {
			reach(fn)
		}
	}
	for _, fn := range methods["__shown"] {
		reach(fn)
	}
	for _, fn := range methods["__equal"] {
		reach(fn)
	}
	for len(work) > 0 {
		fn := work[len(work)-1]
		work = work[:len(work)-1]
		for _, b := range fn.Blocks {
			for _, in := range b.Instructions {
				for _, op := range in.Operands {
					if c, ok := op.(ir.Constant); ok {
						if s, ok := c.Val.(string); ok {
							reach(byName[s])
						}
					}
				}
				if in.Op == ir.OpGetMethod && len(in.Operands) == 2 {
					if c, ok := in.Operands[1].(ir.Constant); ok {
						name, _ := c.Val.(string)
						for _, m := range methods[name] {
							reach(m)
						}
					}
				}
			}
		}
	}
	var kept []*ir.Function
	for _, fn := range prog.Functions {
		if seen[fn] {
			kept = append(kept, fn)
		}
	}
	return kept
}

func (g *gen) run() (*Result, error) {
	g.prog = &ir.Program{Functions: reachable(g.prog), Methods: g.prog.Methods, Private: g.prog.Private, Types: g.prog.Types, Held: g.prog.Held, Traits: g.prog.Traits}
	for i, fn := range g.prog.Functions {
		g.defined[fn.Name] = fn
		g.funcIndex[fn.Name] = i
	}
	helpers := g.helpers()
	for i, h := range helpers {
		g.funcIndex[h.name] = len(g.prog.Functions) + i
	}
	// toString as a value is the helper it is made of
	if i, ok := g.funcIndex[helperText]; ok {
		g.funcIndex["toString"] = i
	}
	for _, fn := range g.prog.Functions {
		l, err := g.lower(fn)
		if err != nil {
			return nil, err
		}
		g.joinTexts(l)
		g.fns = append(g.fns, l)
	}
	g.fns = append(g.fns, helpers...)
	for _, f := range g.fns {
		if err := handlers(f); err != nil {
			return nil, fmt.Errorf("%s: %w", f.name, err)
		}
	}
	g.classify()

	// What the module imports: the runtime's functions, then the host's
	for _, f := range g.fns {
		for _, b := range f.blocks {
			for _, in := range b.insts {
				g.noteImports(f, in)
			}
		}
	}
	// Every function with frames pushes and pops them; every check traces
	for _, name := range []string{"rt_frame_push", "rt_frame_pop", "rt_trace", "rt_catch", "rt_callee", "rt_overflow", "rt_div_zero", "rt_init_field", "rt_site_done", "rt_equal"} {
		g.rtUsed[name] = true
	}
	var rtNames []string
	for name := range g.rtUsed {
		rtNames = append(rtNames, name)
	}
	sort.Strings(rtNames)
	for _, name := range rtNames {
		in := intrinsics[name]
		g.index[name] = uint32(len(g.mod.imports))
		g.mod.imports = append(g.mod.imports, importFunc{module: "rt", name: name, typ: g.mod.typeIndex(funcType{in.params, in.result})})
	}
	var hostNames []string
	for name := range g.hosts {
		hostNames = append(hostNames, name)
	}
	sort.Strings(hostNames)
	res := &Result{}
	for _, name := range hostNames {
		key := "host:" + name
		n := g.hosts[name]
		g.index[key] = uint32(len(g.mod.imports))
		g.mod.imports = append(g.mod.imports, importFunc{module: "host", name: name, typ: g.mod.typeIndex(funcType{repeat('l', n), "l"})})
		res.Hosts = append(res.Hosts, HostImport{Name: name, Arity: n})
	}
	for i, f := range g.fns {
		g.index[f.name] = uint32(len(g.mod.imports) + i)
	}

	for _, f := range g.fns {
		body, locals, err := g.emit(f)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.name, err)
		}
		g.mod.funcs = append(g.mod.funcs, defFunc{
			name:   f.name,
			typ:    g.mod.typeIndex(funcType{repeat('l', len(f.params)+1), "l"}),
			locals: locals,
			body:   body,
			export: true,
		})
	}

	// What the host makes when the program starts: function values,
	// methods. Their names are statics too, so they are written last.
	for i, f := range g.fns {
		info := FuncInfo{Name: f.name, Arity: len(f.params), NameValue: g.statics.str(f.name), Helper: i >= len(g.prog.Functions)}
		if !info.Helper {
			fn := g.prog.Functions[i]
			info.Step, info.Once, info.ByQueue, info.Signature = fn.Step, fn.Once, fn.ByQueue, fn.Signature
		}
		res.Funcs = append(res.Funcs, info)
	}
	for _, m := range g.prog.Methods {
		if i, ok := g.funcIndex[m.Func]; ok {
			sel, asked := g.selectors[m.Name]
			if !asked {
				sel = -1
			}
			info := MethodInfo{Type: g.statics.str(m.Type), Name: g.statics.str(m.Name), Func: i, Selector: sel, For: valueNull}
			if m.For != "" {
				info.For = g.statics.str(m.For)
			}
			res.Methods = append(res.Methods, info)
		}
	}
	res.Selectors = len(g.selectors)
	res.Types, res.Held, res.Traits, res.Private = g.prog.Types, g.prog.Held, g.prog.Traits, g.prog.Private
	res.Stages = g.stages

	g.mod.table = true
	end := g.statics.end()
	g.mod.memPages = (end + 65535) / 65536
	g.mod.data = []dataSegment{{offset: g.statics.base, data: g.statics.data}}

	res.Wasm = g.mod.encode()
	res.StaticsEnd = end
	res.Onces = len(g.onceIndex)
	res.Places = g.places
	for _, f := range g.fns[:len(g.prog.Functions)] {
		if g.classOf[f.name] == cSuspend {
			res.Waiting = append(res.Waiting, f.name)
		}
	}
	return res, nil
}

func repeat(c byte, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = c
	}
	return string(b)
}

// ---- Classes ----

func (g *gen) waits(name string) bool { return g.opts.Waits != nil && g.opts.Waits(name) }

// callClass is what a call can do; -1 for an instruction that calls
// nothing.
func (g *gen) callClass(f *lfn, in *inst) class {
	switch in.k {
	case kCall:
		return g.classOf[in.name]
	case kRT:
		if in.overridden {
			return in.class
		}
		return intrinsics[in.name].class
	case kHost:
		if g.waits(in.name) {
			return cSuspend
		}
		return hostClass(in.name)
	case kDyn, kCellNew:
		return cSuspend
	case kFast:
		return intrinsics[fastOps[in.name]].class
	case kBin, kUn:
		return g.plan(f, in).class
	}
	return cPure
}

// classify works out the class of every function: the most any of its
// calls can do, to a fixed point.
func (g *gen) classify() {
	for _, f := range g.fns {
		g.classOf[f.name] = cPure
	}
	for changed := true; changed; {
		changed = false
		for _, f := range g.fns {
			c := g.classOf[f.name]
			for _, b := range f.blocks {
				for _, in := range b.insts {
					if k := g.callClass(f, in); k > c {
						c = k
					}
				}
			}
			if c != g.classOf[f.name] {
				g.classOf[f.name] = c
				changed = true
			}
		}
	}
}

func (g *gen) noteImports(f *lfn, in *inst) {
	switch in.k {
	case kRT:
		g.rtUsed[in.name] = true
	case kHost:
		g.hosts[hostKey(in)] = len(in.args)
	case kCellNew:
		g.rtUsed["rt_new_cell"] = true
	case kFast:
		g.rtUsed[fastOps[in.name]] = true
	case kBin, kUn:
		if p := g.plan(f, in); p.rt != "" {
			g.rtUsed[p.rt] = true
		}
	}
}

// ---- Handlers ----

// handlers works out, for every instruction, which handler a failure
// there goes to: a kTry holds until its kEndTry, along every way out of
// it. The handler of a defer is a block, so this is known from the code.
func handlers(f *lfn) error {
	entry := map[int][]int{}
	seen := map[int]bool{}
	var walk func(b *block, stack []int) error
	walk = func(b *block, stack []int) error {
		if seen[b.id] {
			if !equalInts(entry[b.id], stack) {
				return fmt.Errorf("block %d is reached with different handlers", b.id)
			}
			return nil
		}
		seen[b.id] = true
		entry[b.id] = append([]int(nil), stack...)
		cur := append([]int(nil), stack...)
		for _, in := range b.insts {
			in.handler = -1
			if len(cur) > 0 {
				in.handler = cur[len(cur)-1]
			}
			var next []struct {
				id    int
				stack []int
			}
			switch in.k {
			case kTry:
				next = append(next,
					struct {
						id    int
						stack []int
					}{in.t2, append(append([]int(nil), cur...), in.t1)},
					struct {
						id    int
						stack []int
					}{in.t1, append([]int(nil), cur...)})
			case kEndTry:
				if len(cur) > 0 {
					cur = cur[:len(cur)-1]
				}
			case kJmp:
				next = append(next, struct {
					id    int
					stack []int
				}{in.t1, cur})
			case kBr, kBrZero:
				next = append(next, struct {
					id    int
					stack []int
				}{in.t1, cur}, struct {
					id    int
					stack []int
				}{in.t2, cur})
			}
			for _, n := range next {
				target := f.byID[n.id]
				if target == nil {
					return fmt.Errorf("a jump to block %d, which does not exist", n.id)
				}
				if err := walk(target, n.stack); err != nil {
					return err
				}
			}
			if in.k == kTry || in.k == kJmp || in.k == kBr || in.k == kBrZero || in.k == kRet {
				break
			}
		}
		return nil
	}
	if len(f.blocks) == 0 {
		return nil
	}
	if err := walk(f.blocks[0], nil); err != nil {
		return err
	}
	// Blocks no way reaches have no handler
	for _, b := range f.blocks {
		if !seen[b.id] {
			for _, in := range b.insts {
				in.handler = -1
			}
		}
	}
	return nil
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ---- Places ----

func (g *gen) place(f *lfn, pos token.Position) int32 {
	p := Place{Func: f.name, Pos: pos, Written: f.name}
	if f.ir != nil {
		p.Written = f.ir.WrittenName()
	}
	if i, ok := g.placeOf[p]; ok {
		return int32(i)
	}
	g.places = append(g.places, p)
	g.placeOf[p] = len(g.places) - 1
	return int32(len(g.places) - 1)
}

// hostKey names the import a call of the host uses: the function, and for
// those that take any number of arguments, how many.
func hostKey(in *inst) string {
	switch in.name {
	case "print", "print_line", "panic", "$step_ask", "$stage", "__is", "__cast":
		return fmt.Sprintf("%s/%d", in.name, len(in.args))
	}
	return in.name
}

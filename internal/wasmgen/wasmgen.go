// Package wasmgen compiles the IR of a program to a WebAssembly module
// whose functions can stop in the middle of a wait and be taken up again,
// in another instance, from what the memory held.
//
// PROOF OF CONCEPT. It compiles a small part of the language (Int and
// Bool values, functions, calls, the host's extern functions, every
// branch and loop) to show the mechanism that would replace vm.Freeze and
// vm.Thaw: see docs/internals/wasm-poc.md.
//
// # The mechanism
//
// A function is a state machine: its IR blocks, and a new state after
// every call that can wait, are the cases of one loop:
//
//	loop
//	  block ... block
//	    br_table state      ;; jump to the case the state names
//	  end  <case 0>
//	  ...
//	end  <case n-1>
//
// Only the functions that can reach a wait, through the calls they make,
// are written this way with frames (Result.Waiting); the others are
// ordinary code that pays nothing.
//
// To wait, the host sets the global qoqi_mode to unwinding and returns.
// Every function on the way, seeing it after its call, writes its
// registers and its state into a frame on a stack in the linear memory,
// and returns. The host then keeps the memory: that is what the program
// is while it waits.
//
// To take it up again, the host writes the memory back into a new
// instance, sets qoqi_mode to rewinding and calls the entry. Every
// function, seeing it on entry, takes its frame back and jumps to the
// state of the call it was in; the call reaches the host, which sets
// qoqi_mode back to running and returns the value of the wait.
package wasmgen

import (
	"fmt"
	"sort"

	"github.com/qoqiflow/qoqi/internal/ir"
)

// Modes, in the global qoqi_mode.
const (
	ModeRunning   = 0
	ModeUnwinding = 1
	ModeRewinding = 2
)

// Names of what the module exports besides its functions.
const (
	ExportMode   = "qoqi_mode"
	ExportSP     = "qoqi_sp"
	ImportModule = "qoqi"

	// StackBase is where the stack of frames starts in the memory
	StackBase = 16
)

const (
	globalMode = 0
	globalSP   = 1
)

// Options says what the host provides.
type Options struct {
	// Waits says which of the host's functions can wait (freeze the
	// program). The others return at once.
	Waits func(name string) bool
}

// Result is a compiled module.
type Result struct {
	Wasm []byte

	// Waiting are the functions of the program that can reach a wait,
	// and so are compiled with frames; the others are not.
	Waiting []string

	// Imports are the host functions the module calls, by name.
	Imports []string
}

// Generate compiles prog.
func Generate(prog *ir.Program, opts Options) (*Result, error) {
	g := &gen{
		prog:    prog,
		opts:    opts,
		defined: map[string]*ir.Function{},
		index:   map[string]int{},
		waits:   map[string]bool{},
		targets: map[*ir.Function]map[int]string{},
		arity:   map[string]int{},
	}
	return g.run()
}

type gen struct {
	prog    *ir.Program
	opts    Options
	mod     module
	defined map[string]*ir.Function
	index   map[string]int // function index space: imports first
	waits   map[string]bool
	targets map[*ir.Function]map[int]string // register -> function it names
	arity   map[string]int                  // of the host's functions
	imports []string
}

func (g *gen) run() (*Result, error) {
	for _, fn := range g.prog.Functions {
		g.defined[fn.Name] = fn
	}

	// What each call names, and the host functions called
	for _, fn := range g.prog.Functions {
		t, err := callTargets(fn)
		if err != nil {
			return nil, err
		}
		g.targets[fn] = t
		for _, b := range fn.Blocks {
			for _, in := range b.Instructions {
				if in.Op != ir.OpCall {
					continue
				}
				name, err := g.callee(fn, in)
				if err != nil {
					return nil, err
				}
				if _, ok := g.defined[name]; ok {
					continue
				}
				n := len(in.Operands) - 1
				if have, seen := g.arity[name]; seen && have != n {
					return nil, fmt.Errorf("%s: host function %s called with %d and %d arguments", fn.Name, name, have, n)
				} else if !seen {
					g.arity[name] = n
					g.imports = append(g.imports, name)
				}
			}
		}
	}
	sort.Strings(g.imports)

	// Which functions can wait: the host's that say so, and every
	// function that calls one that can
	for _, name := range g.imports {
		if g.opts.Waits != nil && g.opts.Waits(name) {
			g.waits[name] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for _, fn := range g.prog.Functions {
			if g.waits[fn.Name] {
				continue
			}
			for _, b := range fn.Blocks {
				for _, in := range b.Instructions {
					if in.Op == ir.OpCall {
						if name, _ := g.callee(fn, in); g.waits[name] {
							g.waits[fn.Name] = true
							changed = true
						}
					}
				}
			}
		}
	}

	g.mod.pages = 1
	g.mod.globals = []global{
		{typ: i32, mutable: true, init: ModeRunning, export: ExportMode},
		{typ: i32, mutable: true, init: StackBase, export: ExportSP},
	}
	for i, name := range g.imports {
		g.index[name] = i
		g.mod.imports = append(g.mod.imports, importFunc{
			module: ImportModule, name: name,
			typ: g.mod.typeIndex(funcType{params: g.arity[name], results: 1}),
		})
	}
	for i, fn := range g.prog.Functions {
		g.index[fn.Name] = len(g.imports) + i
	}
	for _, fn := range g.prog.Functions {
		f, err := g.function(fn)
		if err != nil {
			return nil, err
		}
		g.mod.funcs = append(g.mod.funcs, f)
	}

	res := &Result{Wasm: g.mod.encode(), Imports: g.imports}
	for _, fn := range g.prog.Functions {
		if g.waits[fn.Name] {
			res.Waiting = append(res.Waiting, fn.Name)
		}
	}
	return res, nil
}

// callTargets finds the registers that hold the name of a function: the
// IR calls a function by a register a constant string was moved into.
func callTargets(fn *ir.Function) (map[int]string, error) {
	names := map[int]string{}
	other := map[int]bool{}
	for _, b := range fn.Blocks {
		for _, in := range b.Instructions {
			if in.Dest == nil {
				continue
			}
			id := in.Dest.ID
			if in.Op == ir.OpMov && len(in.Operands) == 1 {
				if c, ok := in.Operands[0].(ir.Constant); ok {
					if s, ok := c.Val.(string); ok {
						if have, seen := names[id]; !seen || have == s {
							names[id] = s
							continue
						}
					}
				}
			}
			other[id] = true
		}
	}
	for id := range other {
		delete(names, id)
	}
	return names, nil
}

func (g *gen) callee(fn *ir.Function, in *ir.Instruction) (string, error) {
	if len(in.Operands) == 0 {
		return "", fmt.Errorf("%s: a call without a function", fn.Name)
	}
	r, ok := in.Operands[0].(ir.Register)
	if !ok {
		if p, isPtr := in.Operands[0].(*ir.Register); isPtr {
			r, ok = *p, true
		}
	}
	if ok {
		if name, known := g.targets[fn][r.ID]; known {
			return name, nil
		}
	}
	return "", fmt.Errorf("%s: unsupported by the wasm proof of concept: a call to a value (closure, method) at %v", fn.Name, in.Pos)
}

// fnGen writes one function.
type fnGen struct {
	*gen
	fn       *ir.Function
	waiting  bool
	locals   map[int]uint32 // register -> local
	order    []int          // registers, in the order of their locals
	state    uint32         // local holding the state
	segments []buf          // the cases of the state machine, written so far
	cases    int            // how many cases there are
	blockSeg map[int]int    // IR block -> its first case
	cur      buf
}

func (g *gen) function(fn *ir.Function) (defFunc, error) {
	f := &fnGen{gen: g, fn: fn, waiting: g.waits[fn.Name], locals: map[int]uint32{}, blockSeg: map[int]int{}}

	// Locals: the parameters, then every other register, then the state
	for _, p := range fn.Params {
		f.local(p.ID)
	}
	var extra []byte
	for _, b := range fn.Blocks {
		for _, in := range b.Instructions {
			if in.Dest != nil && f.isValue(in.Dest.ID) {
				if f.local(in.Dest.ID) {
					extra = append(extra, i64)
				}
			}
			for _, op := range in.Operands {
				if r, ok := reg(op); ok && f.isValue(r.ID) {
					if f.local(r.ID) {
						extra = append(extra, i64)
					}
				}
			}
		}
	}
	f.state = uint32(len(f.order))
	extra = append(extra, i32)

	// Number the cases: each IR block starts one, and so does every call
	// that can wait
	n := 0
	for _, b := range fn.Blocks {
		f.blockSeg[b.ID] = n
		n++
		if f.waiting {
			for _, in := range b.Instructions {
				if in.Op == ir.OpCall {
					if name, _ := f.callee(fn, in); f.waits[name] {
						n++
					}
				}
			}
		}
	}
	f.cases = n

	for _, b := range fn.Blocks {
		for _, in := range b.Instructions {
			if err := f.instr(in); err != nil {
				return defFunc{}, fmt.Errorf("%s: %w", fn.Name, err)
			}
		}
		f.endSegment()
	}
	if len(f.segments) != n {
		return defFunc{}, fmt.Errorf("%s: %d cases written for %d counted", fn.Name, len(f.segments), n)
	}

	var body buf
	if f.waiting {
		f.prologue(&body)
	}
	// loop { block^n { br_table } case0 } case1 } ... }
	body.byte(opLoop)
	body.byte(blockVoid)
	for i := 0; i < n; i++ {
		body.byte(opBlock)
		body.byte(blockVoid)
	}
	body.byte(opLocalGet)
	body.u32(f.state)
	body.byte(opBrTable)
	body.vec(n)
	for i := 0; i < n; i++ {
		body.u32(uint32(i))
	}
	body.u32(uint32(n - 1))
	for i := 0; i < n; i++ {
		body.byte(opEnd)
		body.bytes(f.segments[i])
	}
	body.byte(opEnd) // loop
	body.byte(opI64Const)
	body.s64(0)

	return defFunc{
		name:   fn.Name,
		typ:    g.mod.typeIndex(funcType{params: len(fn.Params), results: 1}),
		locals: extra,
		body:   body,
		export: true,
	}, nil
}

// isValue says whether a register holds a value of the program, rather
// than the name of a function it calls.
func (f *fnGen) isValue(id int) bool {
	_, isName := f.targets[f.fn][id]
	return !isName
}

func (f *fnGen) local(id int) bool {
	if _, ok := f.locals[id]; ok {
		return false
	}
	f.locals[id] = uint32(len(f.order))
	f.order = append(f.order, id)
	return true
}

func reg(v ir.Value) (ir.Register, bool) {
	switch r := v.(type) {
	case ir.Register:
		return r, true
	case *ir.Register:
		return *r, true
	}
	return ir.Register{}, false
}

func (f *fnGen) endSegment() {
	f.segments = append(f.segments, f.cur)
	f.cur = nil
}

// depth is how many labels lie between the current case and the loop.
// Case i is written after the end of its block, inside the blocks of the
// cases after it and the loop.
func (f *fnGen) depth() uint32 {
	return uint32(f.cases - 1 - len(f.segments))
}

// goTo jumps to a case: extra is how many labels the jump is nested in
// within the case.
func (f *fnGen) goTo(c *buf, target int, extra uint32) {
	c.byte(opI32Const)
	c.s32(int32(target))
	c.byte(opLocalSet)
	c.u32(f.state)
	c.byte(opBr)
	c.u32(f.depth() + extra)
}

func (f *fnGen) get(v ir.Value) error {
	if r, ok := reg(v); ok {
		l, known := f.locals[r.ID]
		if !known || !f.isValue(r.ID) {
			return fmt.Errorf("register %v is the name of a function, used as a value", r)
		}
		f.cur.byte(opLocalGet)
		f.cur.u32(l)
		return nil
	}
	c, ok := v.(ir.Constant)
	if !ok {
		return fmt.Errorf("unsupported operand %T", v)
	}
	var n int64
	switch x := c.Val.(type) {
	case int:
		n = int64(x)
	case int64:
		n = x
	case bool:
		if x {
			n = 1
		}
	case nil:
		n = 0
	default:
		return fmt.Errorf("unsupported by the wasm proof of concept: a constant of type %T (%v)", c.Val, c.Val)
	}
	f.cur.byte(opI64Const)
	f.cur.s64(n)
	return nil
}

func (f *fnGen) set(dest *ir.Register) {
	if dest == nil || !f.isValue(dest.ID) {
		f.cur.byte(opDrop)
		return
	}
	f.cur.byte(opLocalSet)
	f.cur.u32(f.locals[dest.ID])
}

var binops = map[ir.OpType][]byte{
	ir.OpAdd:    {opI64Add},
	ir.OpSub:    {opI64Sub},
	ir.OpMul:    {opI64Mul},
	ir.OpDiv:    {opI64DivS},
	ir.OpMod:    {opI64RemS},
	ir.OpBitAnd: {opI64And},
	ir.OpBitOr:  {opI64Or},
	ir.OpBitXor: {opI64Xor},
	ir.OpShl:    {opI64Shl},
	ir.OpShr:    {opI64ShrS},
	ir.OpAnd:    {opI64And},
	ir.OpOr:     {opI64Or},
	ir.OpEq:     {opI64Eq, opI64ExtendU},
	ir.OpNeq:    {opI64Ne, opI64ExtendU},
	ir.OpLt:     {opI64LtS, opI64ExtendU},
	ir.OpLte:    {opI64LeS, opI64ExtendU},
	ir.OpGt:     {opI64GtS, opI64ExtendU},
	ir.OpGte:    {opI64GeS, opI64ExtendU},
}

func (f *fnGen) instr(in *ir.Instruction) error {
	if ops, ok := binops[in.Op]; ok {
		if len(in.Operands) != 2 {
			return fmt.Errorf("%v with %d operands", in.Op, len(in.Operands))
		}
		for _, op := range in.Operands {
			if err := f.get(op); err != nil {
				return err
			}
		}
		f.cur.bytes(ops)
		f.set(in.Dest)
		return nil
	}

	switch in.Op {
	case ir.OpNop:
		return nil

	case ir.OpMov:
		if in.Dest != nil && !f.isValue(in.Dest.ID) {
			return nil // the name of a function
		}
		if err := f.get(in.Operands[0]); err != nil {
			return err
		}
		f.set(in.Dest)

	case ir.OpNeg:
		f.cur.byte(opI64Const)
		f.cur.s64(0)
		if err := f.get(in.Operands[0]); err != nil {
			return err
		}
		f.cur.byte(opI64Sub)
		f.set(in.Dest)

	case ir.OpNot:
		if err := f.get(in.Operands[0]); err != nil {
			return err
		}
		f.cur.byte(opI64Eqz)
		f.cur.byte(opI64ExtendU)
		f.set(in.Dest)

	case ir.OpJmp:
		b, err := f.blockOperand(in.Operands[0])
		if err != nil {
			return err
		}
		f.goTo(&f.cur, b, 0)

	case ir.OpBr:
		if len(in.Operands) != 3 {
			return fmt.Errorf("BR with %d operands", len(in.Operands))
		}
		yes, err := f.blockOperand(in.Operands[1])
		if err != nil {
			return err
		}
		no, err := f.blockOperand(in.Operands[2])
		if err != nil {
			return err
		}
		if err := f.get(in.Operands[0]); err != nil {
			return err
		}
		f.cur.byte(opI32WrapI64)
		f.cur.byte(opIf)
		f.cur.byte(blockVoid)
		f.goTo(&f.cur, yes, 1)
		f.cur.byte(opElse)
		f.goTo(&f.cur, no, 1)
		f.cur.byte(opEnd)

	case ir.OpRet:
		if len(in.Operands) > 0 && in.Operands[0] != nil {
			if err := f.get(in.Operands[0]); err != nil {
				return err
			}
		} else {
			f.cur.byte(opI64Const)
			f.cur.s64(0)
		}
		f.cur.byte(opReturn)

	case ir.OpCall:
		return f.call(in)

	default:
		return fmt.Errorf("unsupported by the wasm proof of concept: %v at %v", in.Op, in.Pos)
	}
	return nil
}

func (f *fnGen) blockOperand(v ir.Value) (int, error) {
	switch b := v.(type) {
	case *ir.BasicBlock:
		return f.blockSeg[b.ID], nil
	}
	return 0, fmt.Errorf("a jump to %T", v)
}

func (f *fnGen) call(in *ir.Instruction) error {
	name, err := f.callee(f.fn, in)
	if err != nil {
		return err
	}
	if _, defined := f.defined[name]; defined {
		if want := len(f.defined[name].Params); want != len(in.Operands)-1 {
			return fmt.Errorf("call of %s with %d arguments, it takes %d", name, len(in.Operands)-1, want)
		}
	}
	waits := f.waiting && f.waits[name]
	if waits {
		// A new case starts at the call: rewinding jumps back to it
		next := len(f.segments) + 1
		f.cur.byte(opI32Const)
		f.cur.s32(int32(next))
		f.cur.byte(opLocalSet)
		f.cur.u32(f.state)
		f.endSegment()
	}
	for _, a := range in.Operands[1:] {
		if err := f.get(a); err != nil {
			return err
		}
	}
	f.cur.byte(opCall)
	f.cur.u32(uint32(f.index[name]))
	f.set(in.Dest)
	if waits {
		// Unwinding: keep this frame, and return. What the call gave
		// back means nothing then; rewinding makes the call again.
		f.cur.byte(opGlobalGet)
		f.cur.u32(globalMode)
		f.cur.byte(opI32Const)
		f.cur.s32(ModeUnwinding)
		f.cur.byte(opI32Eq)
		f.cur.byte(opIf)
		f.cur.byte(blockVoid)
		f.saveFrame(&f.cur, len(f.segments))
		f.cur.byte(opI64Const)
		f.cur.s64(0)
		f.cur.byte(opReturn)
		f.cur.byte(opEnd)
	}
	return nil
}

// A frame: the registers, then the state, 8 bytes each.
func (f *fnGen) frameSize() int32 { return int32(8 * (len(f.order) + 1)) }

func (f *fnGen) saveFrame(c *buf, state int) {
	for i := range f.order {
		c.byte(opGlobalGet)
		c.u32(globalSP)
		c.byte(opLocalGet)
		c.u32(uint32(i))
		c.byte(opI64Store)
		c.memarg(3, uint32(8*i))
	}
	c.byte(opGlobalGet)
	c.u32(globalSP)
	c.byte(opI64Const)
	c.s64(int64(state))
	c.byte(opI64Store)
	c.memarg(3, uint32(8*len(f.order)))
	c.byte(opGlobalGet)
	c.u32(globalSP)
	c.byte(opI32Const)
	c.s32(f.frameSize())
	c.byte(opI32Add)
	c.byte(opGlobalSet)
	c.u32(globalSP)
}

// prologue takes the frame back when rewinding.
func (f *fnGen) prologue(c *buf) {
	c.byte(opGlobalGet)
	c.u32(globalMode)
	c.byte(opI32Const)
	c.s32(ModeRewinding)
	c.byte(opI32Eq)
	c.byte(opIf)
	c.byte(blockVoid)
	c.byte(opGlobalGet)
	c.u32(globalSP)
	c.byte(opI32Const)
	c.s32(f.frameSize())
	c.byte(opI32Sub)
	c.byte(opGlobalSet)
	c.u32(globalSP)
	for i := range f.order {
		c.byte(opGlobalGet)
		c.u32(globalSP)
		c.byte(opI64Load)
		c.memarg(3, uint32(8*i))
		c.byte(opLocalSet)
		c.u32(uint32(i))
	}
	c.byte(opGlobalGet)
	c.u32(globalSP)
	c.byte(opI64Load)
	c.memarg(3, uint32(8*len(f.order)))
	c.byte(opI32WrapI64)
	c.byte(opLocalSet)
	c.u32(f.state)
	c.byte(opEnd)
}

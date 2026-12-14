package wasmgen

import (
	"fmt"
	"sort"

	"github.com/qoqiflow/qoqi/internal/ir"
)

// ---- What an operation is compiled to ----

// A plan says how a kBin or kUn is done: by the code itself (how), or by
// a call of the runtime (rt, with op as its last argument when op >= 0),
// or of a helper.
type plan struct {
	how    string // "int", "float", "bool", "eqstr" or ""
	rt     string
	op     int
	helper string
	invert bool // NEQ: the opposite of what is asked
	class  class
}

var compareOps = map[ir.OpType]int{ir.OpLt: 0, ir.OpLte: 1, ir.OpGt: 2, ir.OpGte: 3}
var bitOps = map[ir.OpType]int{ir.OpBitAnd: 0, ir.OpBitOr: 1, ir.OpBitXor: 2, ir.OpShl: 3, ir.OpShr: 4}

func (g *gen) typeOf(f *lfn, a arg) string {
	if a.isConst() {
		switch {
		case a.raw:
			return ""
		case a.val&0xFFFF000000000000 == kindInt:
			return "Int"
		case a.val&0xFFFF000000000000 == kindBool:
			return "Bool"
		case a.val&0x7FF0000000000000 != 0x7FF0000000000000:
			return "Float"
		case a.val&0xFFFF000000000000 == kindHeap:
			return "String" // the only heap constants are texts
		}
		return ""
	}
	return f.types[a.reg]
}

func (g *gen) plan(f *lfn, in *inst) plan {
	if in.k == kUn {
		t := g.typeOf(f, in.args[0])
		switch {
		case in.op == ir.OpNeg && t == "Int":
			return plan{how: "int", class: cThrow}
		case in.op == ir.OpNeg && t == "Float":
			return plan{how: "float", class: cPure}
		case in.op == ir.OpNot && t == "Bool":
			return plan{how: "bool", class: cPure}
		case in.op == ir.OpNeg:
			return plan{rt: "rt_neg", op: -1, class: cThrow}
		}
		return plan{rt: "rt_not", op: -1, class: cThrow}
	}

	a, b := g.typeOf(f, in.args[0]), g.typeOf(f, in.args[1])
	same := a == b && a != ""
	numeric := func(t string) bool { return t == "Int" || t == "Float" }
	switch in.op {
	case ir.OpEq, ir.OpNeq:
		invert := in.op == ir.OpNeq
		switch {
		case same && (a == "Int" || a == "Bool"):
			return plan{how: "bool", invert: invert, class: cPure} // the same bits
		case same && a == "Float":
			return plan{how: "float", invert: invert, class: cPure}
		case same && a == "String":
			return plan{how: "eqstr", invert: invert, class: cPure}
		case a != "" || b != "":
			// A scalar on one side: no method to call
			return plan{rt: "rt_equal", op: -1, invert: invert, class: cPure}
		}
		return plan{helper: helperEq, invert: invert, class: cSuspend}
	case ir.OpLt, ir.OpLte, ir.OpGt, ir.OpGte:
		if same && (a == "Int" || a == "Float") {
			return plan{how: a2how(a), class: cPure}
		}
		return plan{rt: "rt_compare", op: compareOps[in.op], class: cThrow}
	case ir.OpBitAnd, ir.OpBitOr, ir.OpBitXor:
		if same && a == "Int" {
			return plan{how: "int", class: cPure}
		}
		return plan{rt: "rt_bits", op: bitOps[in.op], class: cThrow}
	case ir.OpShl, ir.OpShr:
		return plan{rt: "rt_bits", op: bitOps[in.op], class: cThrow}
	case ir.OpAdd, ir.OpSub, ir.OpMul, ir.OpDiv:
		if same && a == "Int" {
			return plan{how: "int", class: cThrow}
		}
		if same && a == "Float" {
			return plan{how: "float", class: cPure}
		}
	case ir.OpMod:
		if same && a == "Int" {
			return plan{how: "int", class: cThrow}
		}
	}
	names := map[ir.OpType]string{ir.OpAdd: "rt_add", ir.OpSub: "rt_sub", ir.OpMul: "rt_mul", ir.OpDiv: "rt_div", ir.OpMod: "rt_mod"}
	c := cThrow
	if in.op == ir.OpAdd && !numeric(a) && !numeric(b) {
		c = cSuspend // two texts are joined into a new one
	}
	return plan{rt: names[in.op], op: -1, class: c}
}

func a2how(t string) string {
	if t == "Int" {
		return "int"
	}
	return "float"
}

// ---- Emitting a function ----

type emitter struct {
	g      *gen
	f      *lfn
	cls    class
	locals map[int]uint32
	nI64   uint32             // the i64 locals, parameters included: what a frame keeps
	live   map[*inst][]uint32 // by call that can suspend, the locals its frame keeps (liveAtCalls)
	state  uint32
	tmp    uint32
	s1, s2 uint32 // i64 scratch
	fd     uint32 // f64 scratch
	cur    buf
	err    error

	ecases    []*ecase    // structure.go
	blockCase map[int]int // the first case of each block
	entries   []int
	labels    []label
	region    int // the region being written
	curCase   int // the case being written

	guarded bool // guard.go
}

func (g *gen) emit(f *lfn) (buf, []byte, error) {
	e := &emitter{g: g, f: f, cls: g.classOf[f.name], locals: map[int]uint32{}}

	// Locals: env, the parameters, every register, two scratch; then the
	// state and a scratch i32; then a scratch f64
	next := uint32(1)
	for _, p := range f.params {
		e.locals[p] = next
		next++
	}
	var types []byte
	addReg := func(id int) {
		if id == 0 {
			return
		}
		if _, ok := e.locals[id]; !ok {
			e.locals[id] = next
			next++
			types = append(types, i64)
		}
	}
	for _, b := range f.blocks {
		for _, in := range b.insts {
			addReg(in.dest)
			for _, a := range in.args {
				addReg(a.reg)
			}
		}
	}
	for id := range f.captured {
		addReg(id)
	}
	e.s1, e.s2 = next, next+1
	next += 2
	types = append(types, i64, i64)
	e.nI64 = next
	e.state, e.tmp = next, next+1
	e.fd = next + 2
	types = append(types, i32, i32, f64)

	e.cutCases()
	if err := e.makeRegions(); err != nil {
		return nil, nil, err
	}
	e.guarded = g.guarded[f.name]
	if e.guarded {
		e.enter()
	}
	if e.cls != cSuspend {
		e.writeRegions()
		e.cur.i64c(valueNull)
	} else {
		// A call that suspends keeps the locals alive there (liveAtCalls)
		// and goes to the end of one block, which leaves the function
		e.live = e.liveAtCalls()
		if observeLive != nil {
			observeLive(f.name, e.live)
		}
		e.prologue(&e.cur)
		e.cur.byte(opBlock)
		e.cur.byte(blockVoid)
		e.push(lSuspend, -1)
		e.writeRegions()
		e.cur.end()
		e.pop()
		e.cur.get(e.s1) // where it is, when the calls in progress are asked for
		e.cur.byte(opI32WrapI64)
		e.cur.call(e.g.index["rt_trace"])
		e.leave()
		e.cur.i64c(0)
	}
	if e.err != nil {
		return nil, nil, e.err
	}
	return e.cur, types, nil
}

func terminates(b *block) bool {
	if len(b.insts) == 0 {
		return false
	}
	switch b.insts[len(b.insts)-1].k {
	case kJmp, kBr, kBrZero, kRet, kTry:
		return true
	}
	return false
}

// startsCase says whether a call starts a case of its own: one that can
// suspend, in a function that has frames, so that rewinding makes it
// again.
func (e *emitter) startsCase(in *inst) bool {
	return e.cls == cSuspend && e.g.callClass(e.f, in) == cSuspend
}

func (e *emitter) fail(format string, args ...interface{}) {
	if e.err == nil {
		e.err = fmt.Errorf(format, args...)
	}
}

// get pushes the value of an argument.
func (e *emitter) get(a arg) {
	if a.isConst() {
		if a.raw {
			e.cur.i32c(int32(uint32(a.val)))
		} else {
			e.cur.i64c(a.val)
		}
		return
	}
	l, ok := e.locals[a.reg]
	if !ok {
		e.fail("register %d has no local", a.reg)
		return
	}
	e.cur.get(l)
	if e.f.captured[a.reg] && !a.local {
		// What its cell holds
		e.cur.byte(opI32WrapI64)
		e.cur.loadI64(8)
	}
}

// put stores the value on the stack into a register.
func (e *emitter) put(dest int) {
	if dest == 0 {
		e.cur.byte(opDrop)
		return
	}
	l := e.locals[dest]
	if !e.f.captured[dest] {
		e.cur.set(l)
		return
	}
	e.cur.set(e.s1)
	e.cur.get(l)
	e.cur.byte(opI32WrapI64)
	e.cur.get(e.s1)
	e.cur.storeI64(8)
}

// putLocal stores into the local itself, captured or not.
func (e *emitter) putLocal(dest int) {
	e.cur.set(e.locals[dest])
}

func (e *emitter) instr(in *inst) {
	switch in.k {
	case kMov:
		e.get(in.args[0])
		e.put(in.dest)

	case kBin:
		e.binary(in)

	case kUn:
		e.unary(in)

	case kJmp, kTry, kBr, kBrZero:
		// The control flow is structure.go's
		e.fail("a %d left in the middle of a case", in.k)

	case kEndTry:

	case kRet:
		if len(in.args) > 0 {
			e.get(in.args[0])
		} else {
			e.cur.i64c(valueNull)
		}
		e.leave()
		e.cur.byte(opReturn)

	case kCall, kRT, kHost, kDyn, kCellNew:
		e.call(in)

	case kFast:
		e.fast(in)

	case kInitSlot:
		// Made with its final shape, it has the slot: the field is set
		// there; made the first time, its shape grows (rt_init_field)
		e.get(in.args[0])
		e.cur.byte(opI32WrapI64)
		e.cur.set(e.tmp)
		e.cur.get(e.tmp)
		e.loadAt(12) // len
		e.cur.i32c(int32(in.n))
		e.cur.byte(opI32GtU)
		e.cur.ifVoid()
		e.cur.get(e.tmp)
		e.loadAt(20) // slots
		e.get(in.args[2])
		e.cur.storeI64(uint32(8 + 8*in.n))
		e.cur.byte(opElse)
		e.get(in.args[0])
		e.get(in.args[1])
		e.get(in.args[2])
		e.cur.call(e.g.index["rt_init_field"])
		e.cur.end()

	case kSiteDone:
		e.cur.i32c(int32(in.n))
		e.loadAt(0)
		e.cur.byte(opI32Eqz)
		e.cur.ifVoid()
		e.cur.i32c(int32(in.n))
		e.get(in.args[0])
		e.cur.i32c(int32(in.t1))
		e.cur.call(e.g.index["rt_site_done"])
		e.cur.end()

	case kCellRaw:
		e.get(in.args[0])
		e.put(in.dest)

	case kUpCell:
		e.cur.get(0)
		e.cur.byte(opI32WrapI64)
		e.cur.loadI64(uint32(24 + 8*in.n))
		e.put(in.dest)

	case kLoadUp:
		e.cur.get(0)
		e.cur.byte(opI32WrapI64)
		e.cur.loadI64(uint32(24 + 8*in.n))
		e.cur.byte(opI32WrapI64)
		e.cur.loadI64(8)
		e.put(in.dest)

	case kStoreUp:
		e.cur.get(0)
		e.cur.byte(opI32WrapI64)
		e.cur.loadI64(uint32(24 + 8*in.n))
		e.cur.byte(opI32WrapI64)
		e.get(in.args[0])
		e.cur.storeI64(8)

	case kSetUp:
		e.get(in.args[0])
		e.cur.byte(opI32WrapI64)
		e.get(in.args[1])
		e.cur.storeI64(uint32(24 + 8*in.n))

	default:
		e.fail("instruction %d not written", in.k)
	}
}

// call writes a call and what checks MODE after it.
func (e *emitter) call(in *inst) {
	c := e.g.callClass(e.f, in)
	switch in.k {
	case kCall:
		e.cur.i64c(valueNull) // no closure
		for _, a := range in.args {
			e.get(a)
		}
		e.cur.call(e.g.index[in.name])
		e.put(in.dest)

	case kRT:
		spec := intrinsics[in.name]
		if len(spec.params) != len(in.args) {
			e.fail("%s takes %d arguments, given %d", in.name, len(spec.params), len(in.args))
			return
		}
		for i, a := range in.args {
			e.get(a)
			if spec.params[i] == 'i' && !a.raw {
				e.cur.byte(opI32WrapI64)
			}
		}
		e.cur.call(e.g.index[in.name])
		switch spec.result {
		case "i":
			if in.dest != 0 {
				e.cur.byte(opI64ExtendU)
				e.put(in.dest)
			} else {
				e.cur.byte(opDrop)
			}
		case "l":
			e.put(in.dest)
		default:
			if in.dest != 0 {
				e.cur.i64c(valueNull)
				e.put(in.dest)
			}
		}

	case kHost:
		if in.stage != nil {
			e.noteStage(in.stage)
		}
		for _, a := range in.args {
			e.get(a)
		}
		e.cur.call(e.g.index["host:"+hostKey(in)])
		e.put(in.dest)

	case kDyn:
		e.get(in.args[0])
		e.cur.i32c(int32(len(in.args) - 1))
		e.cur.call(e.g.index["rt_callee"])
		e.cur.set(e.tmp)
		e.check(in, cThrow, 0)
		e.get(in.args[0]) // the closure, as env
		for _, a := range in.args[1:] {
			e.get(a)
		}
		e.cur.get(e.tmp)
		e.cur.byte(opCallIndirect)
		e.cur.u32(uint32(e.g.mod.typeIndex(funcType{repeat('l', len(in.args)), "l"})))
		e.cur.byte(0)
		e.put(in.dest)

	case kCellNew:
		e.get(in.args[0])
		e.cur.call(e.g.index["rt_new_cell"])
		// A captured parameter starts in the same local as its future
		// cell. On GC the allocation returns zero and is retried. Save
		// the original parameter in the frame until allocation succeeds.
		e.cur.set(e.s2)
		e.check(in, c, 0)
		e.cur.get(e.s2)
		e.putLocal(in.dest)
		return
	}
	e.check(in, c, 0)
}

// check writes what follows a call of class c: if MODE says to unwind,
// keep the frame (for a suspension), go to the handler (for a failure
// with one), or note where it was and return.
func (e *emitter) check(in *inst, c class, nest uint32) {
	if c == cPure {
		return
	}
	pos := e.g.place(e.f, in.pos)
	// Unwinding, not rewinding: a call made on the way back to where the
	// function was (the callee of a call of a value) finds MODE rewinding
	e.cur.loadI32(addrMode)
	e.cur.i32c(modeUnwind)
	e.cur.byte(opI32Eq)
	e.cur.ifVoid()
	if c == cSuspend && e.cls == cSuspend {
		e.cur.loadI32(addrReason)
		e.cur.i32c(reasonSuspend)
		e.cur.byte(opI32GeU)
		e.cur.ifVoid()
		e.saveFrame(e.stateOf(), e.live[in])
		e.cur.i64c(uint64(uint32(pos)))
		e.cur.set(e.s1)
		e.cur.br(e.depthOf(func(l label) bool { return l.kind == lSuspend }, nest+2))
		e.cur.end()
	}
	if in.handler >= 0 {
		e.cur.loadI32(addrReason)
		e.cur.i32c(reasonThrow)
		e.cur.byte(opI32Eq)
		e.cur.ifVoid()
		e.cur.i32c(pos)
		e.cur.call(e.g.index["rt_catch"])
		e.toEntry(e.blockCase[in.handler], nest+2)
		e.cur.end()
	}
	e.cur.i32c(pos)
	e.cur.call(e.g.index["rt_trace"])
	e.leave()
	e.cur.i64c(0)
	e.cur.byte(opReturn)
	e.cur.end()
}

func (e *emitter) frameSize() int32 { return int32(8 * (e.nI64 + 1)) }

// saveFrame keeps the frame of a suspension: the i64 locals given, each
// in its word (every one when none are given), then the state it is
// taken up at. The words of the others are left zero.
func (e *emitter) saveFrame(state int, locals []uint32) {
	e.cur.i32c(e.frameSize())
	e.cur.call(e.g.index["rt_frame_push"])
	e.cur.set(e.tmp)
	if locals == nil {
		for j := uint32(0); j < e.nI64; j++ {
			locals = append(locals, j)
		}
	}
	for _, j := range locals {
		e.cur.get(e.tmp)
		e.cur.get(j)
		e.cur.storeI64(8 * j)
	}
	e.cur.get(e.tmp)
	e.cur.i64c(uint64(state))
	e.cur.storeI64(8 * e.nI64)
}

// prologue takes the frame back when rewinding.
func (e *emitter) prologue(b *buf) {
	b.loadI32(addrMode)
	b.i32c(modeRewind)
	b.byte(opI32Eq)
	b.ifVoid()
	b.i32c(e.frameSize())
	b.call(e.g.index["rt_frame_pop"])
	b.set(e.tmp)
	for j := uint32(0); j < e.nI64; j++ {
		b.get(e.tmp)
		b.loadI64(8 * j)
		b.set(j)
	}
	b.get(e.tmp)
	b.loadI64(8 * e.nI64)
	b.byte(opI32WrapI64)
	b.set(e.state)
	b.end()
}

// ---- Operations ----

// signExtend turns the boxed Int on the stack into its number.
func (e *emitter) unboxInt() {
	e.cur.i64c(16)
	e.cur.byte(opI64Shl)
	e.cur.i64c(16)
	e.cur.byte(opI64ShrS)
}

func (e *emitter) boxInt() {
	e.cur.i64c(payload)
	e.cur.byte(opI64And)
	e.cur.i64c(kindInt)
	e.cur.byte(opI64Or)
}

// overflowCheck fails the program unless the number in s2 fits an Int.
func (e *emitter) overflowCheck(in *inst) {
	e.cur.get(e.s2)
	e.unboxInt()
	e.cur.get(e.s2)
	e.cur.byte(opI64Ne)
	e.cur.ifVoid()
	e.raise(in, "rt_overflow", 1)
	e.cur.end()
}

// raise calls a function of the runtime that fails the program.
func (e *emitter) raise(in *inst, name string, nest uint32) {
	e.cur.call(e.g.index[name])
	e.cur.byte(opDrop)
	e.check(in, cThrow, nest)
}

// boolOf turns the i32 condition on the stack into true or false.
func (e *emitter) boolOf() {
	e.cur.set(e.tmp)
	e.cur.i64c(valueTrue)
	e.cur.i64c(valueFalse)
	e.cur.get(e.tmp)
	e.cur.byte(opSelect)
}

// canonical leaves the bits of the f64 in fd, NaN as the VM writes it.
func (e *emitter) canonical() {
	e.cur.get(e.fd)
	e.cur.byte(opI64ReinterpretF64)
	e.cur.i64c(canonNaN)
	e.cur.get(e.fd)
	e.cur.get(e.fd)
	e.cur.byte(opF64Eq)
	e.cur.byte(opSelect)
}

func (e *emitter) binary(in *inst) {
	p := e.g.plan(e.f, in)
	a, b := in.args[0], in.args[1]
	switch {
	case p.helper != "":
		call := &inst{k: kCall, dest: in.dest, name: p.helper, args: in.args, pos: in.pos, handler: in.handler}
		e.call(call)
		if p.invert {
			e.invert(in.dest)
		}
		return
	case p.rt != "":
		args := append([]arg(nil), in.args...)
		if p.op >= 0 {
			args = append(args, raw(p.op))
		}
		call := &inst{k: kRT, dest: in.dest, name: p.rt, args: args, pos: in.pos, handler: in.handler}
		// The class of the plan, not the table's: rt_add of numbers
		// cannot suspend, rt_equal with a scalar cannot fail
		e.callAs(call, p.class)
		if p.invert {
			e.invert(in.dest)
		}
		return
	}

	switch p.how {
	case "eqstr":
		e.equalTexts(a, b, p.invert)
		e.put(in.dest)
		return
	case "bool": // the same bits
		e.get(a)
		e.get(b)
		if p.invert {
			e.cur.byte(opI64Ne)
		} else {
			e.cur.byte(opI64Eq)
		}
		e.boolOf()
		e.put(in.dest)
		return
	case "float":
		e.get(a)
		e.cur.byte(opF64ReinterpretI64)
		e.get(b)
		e.cur.byte(opF64ReinterpretI64)
		switch in.op {
		case ir.OpEq:
			e.cur.byte(opF64Eq)
			e.boolOf()
		case ir.OpNeq:
			e.cur.byte(opF64Ne)
			e.boolOf()
		case ir.OpLt:
			e.cur.byte(opF64Lt)
			e.boolOf()
		case ir.OpLte:
			e.cur.byte(opF64Le)
			e.boolOf()
		case ir.OpGt:
			e.cur.byte(opF64Gt)
			e.boolOf()
		case ir.OpGte:
			e.cur.byte(opF64Ge)
			e.boolOf()
		default:
			op := map[ir.OpType]byte{ir.OpAdd: opF64Add, ir.OpSub: opF64Sub, ir.OpMul: opF64Mul, ir.OpDiv: opF64Div}[in.op]
			e.cur.byte(op)
			e.cur.set(e.fd)
			e.canonical()
		}
		e.put(in.dest)
		return
	}

	// Ints
	switch in.op {
	case ir.OpLt, ir.OpLte, ir.OpGt, ir.OpGte:
		// The tag shifted out, the order of the numbers is the order of
		// the words
		e.get(a)
		e.cur.i64c(16)
		e.cur.byte(opI64Shl)
		e.get(b)
		e.cur.i64c(16)
		e.cur.byte(opI64Shl)
		e.cur.byte(map[ir.OpType]byte{ir.OpLt: opI64LtS, ir.OpLte: opI64LeS, ir.OpGt: opI64GtS, ir.OpGte: opI64GeS}[in.op])
		e.boolOf()
		e.put(in.dest)
	case ir.OpBitAnd, ir.OpBitOr, ir.OpBitXor:
		e.get(a)
		e.unboxInt()
		e.get(b)
		e.unboxInt()
		e.cur.byte(map[ir.OpType]byte{ir.OpBitAnd: opI64And, ir.OpBitOr: opI64Or, ir.OpBitXor: opI64Xor}[in.op])
		e.boxInt()
		e.put(in.dest)
	case ir.OpAdd, ir.OpSub:
		e.get(a)
		e.unboxInt()
		e.get(b)
		e.unboxInt()
		if in.op == ir.OpAdd {
			e.cur.byte(opI64Add)
		} else {
			e.cur.byte(opI64Sub)
		}
		e.cur.set(e.s2)
		e.overflowCheck(in)
		e.cur.get(e.s2)
		e.boxInt()
		e.put(in.dest)
	case ir.OpMul:
		// x*y, failing unless it fits: with both under 2^47, x*y/x == y
		// tells an i64 that wrapped
		e.get(a)
		e.unboxInt()
		e.cur.set(e.s1)
		e.get(b)
		e.unboxInt()
		e.cur.get(e.s1)
		e.cur.byte(opI64Mul)
		e.cur.set(e.s2)
		e.cur.get(e.s1)
		e.cur.byte(opI64Eqz)
		e.cur.byte(opI32Eqz)
		e.cur.ifVoid()
		e.cur.get(e.s2)
		e.cur.get(e.s1)
		e.cur.byte(opI64DivS)
		e.get(b)
		e.unboxInt()
		e.cur.byte(opI64Ne)
		e.cur.ifVoid()
		e.raise(in, "rt_overflow", 2)
		e.cur.end()
		e.cur.end()
		e.overflowCheck(in)
		e.cur.get(e.s2)
		e.boxInt()
		e.put(in.dest)
	case ir.OpDiv, ir.OpMod:
		if !(b.isConst() && b.val != kindInt) { // a divisor that is a constant other than 0 needs no test
			e.get(b)
			e.unboxInt()
			e.cur.byte(opI64Eqz)
			e.cur.ifVoid()
			e.raise(in, "rt_div_zero", 1)
			e.cur.end()
		}
		e.get(a)
		e.unboxInt()
		e.get(b)
		e.unboxInt()
		if in.op == ir.OpDiv {
			e.cur.byte(opI64DivS)
			e.cur.set(e.s2)
			e.overflowCheck(in) // the smallest Int divided by -1
			e.cur.get(e.s2)
		} else {
			e.cur.byte(opI64RemS)
		}
		e.boxInt()
		e.put(in.dest)
	default:
		e.fail("operation %v on Ints not written", in.op)
	}
}

func (e *emitter) invert(dest int) {
	if dest == 0 {
		return
	}
	e.get(r(dest))
	e.cur.i64c(1)
	e.cur.byte(opI64Xor)
	e.put(dest)
}

// callAs is call with the class a plan gives.
func (e *emitter) callAs(in *inst, c class) {
	in.class, in.overridden = c, true
	e.call(in)
}

func (e *emitter) unary(in *inst) {
	p := e.g.plan(e.f, in)
	if p.rt != "" {
		e.callAs(&inst{k: kRT, dest: in.dest, name: p.rt, args: in.args, pos: in.pos, handler: in.handler}, p.class)
		return
	}
	switch p.how {
	case "bool":
		e.get(in.args[0])
		e.cur.i64c(1)
		e.cur.byte(opI64Xor)
	case "float":
		e.get(in.args[0])
		e.cur.byte(opF64ReinterpretI64)
		e.cur.byte(opF64Neg)
		e.cur.set(e.fd)
		e.canonical()
	case "int":
		e.cur.i64c(0)
		e.get(in.args[0])
		e.unboxInt()
		e.cur.byte(opI64Sub)
		e.cur.set(e.s2)
		e.overflowCheck(in)
		e.cur.get(e.s2)
		e.boxInt()
	}
	e.put(in.dest)
}

// ---- Arrays and objects, in the code when it can be ----

// Layouts of runtime/rt.h
const (
	typeArray  = 2
	typeObject = 3
	flagFrozen = 2
	tagMask    = 0xFFFF000000000000
)

// isHeapOf jumps out of the fast path (to the label nest levels out)
// unless v is an object of that type, leaving its address in tmp.
func (e *emitter) isHeapOf(v arg, typ int32, nest uint32) {
	e.get(v)
	e.cur.i64c(tagMask)
	e.cur.byte(opI64And)
	e.cur.i64c(kindHeap)
	e.cur.byte(opI64Ne)
	e.cur.byte(opBrIf)
	e.cur.u32(nest)
	e.get(v)
	e.cur.byte(opI32WrapI64)
	e.cur.tee(e.tmp)
	e.cur.byte(opI32Load8U)
	e.cur.memarg(0, 0)
	e.cur.i32c(typ)
	e.cur.byte(opI32Ne)
	e.cur.byte(opBrIf)
	e.cur.u32(nest)
}

// notFrozen jumps out unless the object at tmp may be changed.
func (e *emitter) notFrozen(nest uint32) {
	e.cur.get(e.tmp)
	e.cur.byte(opI32Load8U)
	e.cur.memarg(0, 1)
	e.cur.i32c(flagFrozen)
	e.cur.byte(opI32And)
	e.cur.byte(opBrIf)
	e.cur.u32(nest)
}

func (e *emitter) loadAt(off uint32) {
	e.cur.byte(opI32Load)
	e.cur.memarg(2, off)
}

// slotAddress pushes the address of item i of the buffer whose pointer is
// at tmp+bufOff: the item is then at that address + 8.
func (e *emitter) slotAddress(bufOff uint32, index func()) {
	e.cur.get(e.tmp)
	e.loadAt(bufOff)
	index()
	e.cur.i32c(3)
	e.cur.byte(opI32Shl)
	e.cur.byte(opI32Add)
}

// inBounds jumps out unless the index (in s2) is under the length at
// tmp+8. Compared unsigned, a negative index is past any length.
func (e *emitter) inBounds(nest uint32) {
	e.cur.get(e.s2)
	e.cur.get(e.tmp)
	e.loadAt(8)
	e.cur.byte(opI64ExtendU)
	e.cur.byte(opI64GeU)
	e.cur.byte(opBrIf)
	e.cur.u32(nest)
}

func (e *emitter) indexInS2(index arg, nest uint32) {
	if e.g.typeOf(e.f, index) != "Int" {
		e.get(index)
		e.cur.i64c(tagMask)
		e.cur.byte(opI64And)
		e.cur.i64c(kindInt)
		e.cur.byte(opI64Ne)
		e.cur.byte(opBrIf)
		e.cur.u32(nest)
	}
	e.get(index)
	e.unboxInt()
	e.cur.set(e.s2)
}

func (e *emitter) fast(in *inst) {
	slow := fastOps[in.name]
	spec := intrinsics[slow]
	e.cur.byte(opBlock)
	e.cur.byte(blockVoid) // done
	e.cur.byte(opBlock)
	e.cur.byte(blockVoid) // slow
	args := in.args
	switch in.name {
	case "get_index":
		e.isHeapOf(args[0], typeArray, 0)
		e.indexInS2(args[1], 0)
		e.inBounds(0)
		e.slotAddress(16, func() { e.cur.get(e.s2); e.cur.byte(opI32WrapI64) })
		e.cur.loadI64(8)
		e.put(in.dest)
	case "set_index":
		e.isHeapOf(args[0], typeArray, 0)
		e.notFrozen(0)
		e.indexInS2(args[1], 0)
		e.inBounds(0)
		e.slotAddress(16, func() { e.cur.get(e.s2); e.cur.byte(opI32WrapI64) })
		e.get(args[2])
		e.cur.storeI64(8)
		if in.dest != 0 {
			e.cur.i64c(valueNull)
			e.put(in.dest)
		}
	case "len":
		e.isHeapOf(args[0], typeArray, 0)
		e.cur.get(e.tmp)
		e.loadAt(8)
		e.cur.byte(opI64ExtendU)
		e.boxInt()
		e.put(in.dest)
	case "push":
		// Room for it: len < cap
		e.isHeapOf(args[0], typeArray, 0)
		e.notFrozen(0)
		e.cur.get(e.tmp)
		e.loadAt(8)
		e.cur.get(e.tmp)
		e.loadAt(12)
		e.cur.byte(opI32GeU)
		e.cur.byte(opBrIf)
		e.cur.u32(0)
		e.slotAddress(16, func() { e.cur.get(e.tmp); e.loadAt(8) })
		e.get(args[1])
		e.cur.storeI64(8)
		e.cur.get(e.tmp)
		e.cur.get(e.tmp)
		e.loadAt(8)
		e.cur.i32c(1)
		e.cur.byte(opI32Add)
		e.cur.byte(opI32Store)
		e.cur.memarg(2, 8)
		if in.dest != 0 {
			e.cur.i64c(valueNull)
			e.put(in.dest)
		}
	case "get_field", "set_field":
		// The object has the shape the cache saw: the field is in the slot
		e.isHeapOf(args[0], typeObject, 0)
		if in.name == "set_field" {
			e.notFrozen(0)
		}
		e.cur.get(e.tmp)
		e.loadAt(8)
		e.cur.i32c(int32(in.n))
		e.loadAt(0)
		e.cur.byte(opI32Ne)
		e.cur.byte(opBrIf)
		e.cur.u32(0)
		e.slotAddress(20, func() { e.cur.i32c(int32(in.n)); e.loadAt(4) })
		if in.name == "get_field" {
			e.cur.loadI64(8)
			e.put(in.dest)
		} else {
			e.get(args[2])
			e.cur.storeI64(8)
		}
	case "get_method":
		// The table of methods of the type, in its shape, at the number of
		// the name
		e.isHeapOf(args[0], typeObject, 0)
		e.cur.get(e.tmp)
		e.loadAt(8)  // shape
		e.loadAt(36) // its methods
		e.cur.tee(e.tmp)
		e.cur.byte(opI32Eqz)
		e.cur.byte(opBrIf)
		e.cur.u32(0)
		e.cur.get(e.tmp)
		e.cur.loadI64(uint32(8 * in.n))
		e.cur.set(e.s2)
		e.cur.get(e.s2)
		e.cur.byte(opI64Eqz)
		e.cur.byte(opBrIf)
		e.cur.u32(0) // none: the runtime says so
		e.cur.get(e.s2)
		e.put(in.dest)
	case "is_name":
		// The name of the type of its shape is a text the compiler made,
		// and the compiler makes each text once: the same text is the
		// same object. Another one made by the compiler is another type;
		// one made by the host is compared by the runtime
		e.isHeapOf(args[0], typeObject, 0)
		e.cur.get(e.tmp)
		e.loadAt(8)  // shape
		e.loadAt(16) // root
		e.loadAt(8)  // its type's name
		e.cur.tee(e.tmp)
		e.cur.i64c(args[1].val & payload)
		e.cur.byte(opI32WrapI64)
		e.cur.byte(opI32Eq)
		e.cur.ifVoid()
		e.cur.i64c(valueTrue)
		e.put(in.dest)
		e.cur.br(2) // done
		e.cur.end()
		e.cur.get(e.tmp)
		e.cur.byte(opI32Eqz)
		e.cur.byte(opBrIf)
		e.cur.u32(0) // a plain object: the runtime says
		e.cur.get(e.tmp)
		e.cur.byte(opI32Load8U)
		e.cur.memarg(0, 1)
		e.cur.i32c(flagStatic)
		e.cur.byte(opI32And)
		e.cur.byte(opI32Eqz)
		e.cur.byte(opBrIf)
		e.cur.u32(0) // a name the host made: the runtime compares
		e.cur.i64c(valueFalse)
		e.put(in.dest)
	default:
		e.fail("fast operation %s not written", in.name)
	}
	e.cur.br(1) // done
	e.cur.end() // slow
	for i, a := range args {
		e.get(a)
		if spec.params[i] == 'i' && !a.raw {
			e.cur.byte(opI32WrapI64)
		}
	}
	if len(spec.params) > len(args) {
		e.cur.i32c(int32(in.n)) // the cache
	}
	e.cur.call(e.g.index[slow])
	e.put(in.dest)
	e.check(in, spec.class, 1)
	e.cur.end() // done
}

// noteStage notes where a stage is: the case its call starts, and where
// each variable is in a frame.
func (e *emitter) noteStage(st *stageMeta) {
	if e.g.stages[e.f.name] == nil {
		e.g.stages[e.f.name] = map[string]StageInfo{}
	}
	info := StageInfo{Case: e.stateOf(), FrameSize: int(e.frameSize()), Vars: st.vars, Locals: map[string]int{}, Cells: map[string]bool{}}
	for i, name := range st.vars {
		info.Locals[name] = int(e.locals[st.regs[i]])
		if e.f.captured[st.regs[i]] {
			info.Cells[name] = true
		}
	}
	for reg := range e.f.captured {
		if l, ok := e.locals[reg]; ok {
			info.CellLocals = append(info.CellLocals, int(l))
		}
	}
	sort.Ints(info.CellLocals)
	e.g.stages[e.f.name][st.name] = info
}

// equalTexts compares two texts: the same object, or of other lengths,
// or of one byte, is known here; the rest is the runtime's.
func (e *emitter) equalTexts(a, b arg, invert bool) {
	const i32Result = 0x7F
	e.get(a)
	e.cur.set(e.s1)
	e.get(b)
	e.cur.set(e.s2)
	e.cur.get(e.s1)
	e.cur.get(e.s2)
	e.cur.byte(opI64Eq)
	e.cur.byte(opIf)
	e.cur.byte(i32Result)
	e.cur.i32c(1)
	e.cur.byte(opElse)
	length := func(l uint32) {
		e.cur.get(l)
		e.cur.byte(opI32WrapI64)
		e.loadAt(8)
	}
	length(e.s1)
	length(e.s2)
	e.cur.byte(opI32Ne)
	e.cur.byte(opIf)
	e.cur.byte(i32Result)
	e.cur.i32c(0)
	e.cur.byte(opElse)
	length(e.s1)
	e.cur.i32c(1)
	e.cur.byte(opI32Eq)
	e.cur.byte(opIf)
	e.cur.byte(i32Result)
	for _, l := range []uint32{e.s1, e.s2} {
		e.cur.get(l)
		e.cur.byte(opI32WrapI64)
		e.cur.byte(opI32Load8U)
		e.cur.memarg(0, 16)
	}
	e.cur.byte(opI32Eq)
	e.cur.byte(opElse)
	e.cur.get(e.s1)
	e.cur.get(e.s2)
	e.cur.call(e.g.index["rt_equal"])
	e.cur.i64c(valueTrue)
	e.cur.byte(opI64Eq)
	e.cur.end()
	e.cur.end()
	e.cur.end()
	if invert {
		e.cur.byte(opI32Eqz)
	}
	e.boolOf()
}

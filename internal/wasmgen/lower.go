package wasmgen

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/qoqiflow/qoqi/internal/codes"
	"github.com/qoqiflow/qoqi/internal/ir"
	"github.com/qoqiflow/qoqi/internal/resolve"
	"github.com/qoqiflow/qoqi/internal/token"
)

// The IR is lowered first to a smaller one, closer to what is written in
// wasm: every operation on objects becomes a call of the runtime, the
// builtins become calls of the host or of helpers, a constant made once
// becomes the blocks that make it, the variables closures capture live in
// cells.

type kind int

const (
	kMov      kind = iota // dest = a0
	kBin                  // dest = a0 op a1
	kUn                   // dest = op a0
	kJmp                  // go to t1
	kBr                   // a0 is not false ? t1 : t2
	kBrZero               // a0 is the word 0 ? t1 : t2
	kRet                  // return a0, or null
	kCall                 // dest = name(args): a function of the program
	kRT                   // dest = the runtime's name(args)
	kHost                 // dest = the host's name(args)
	kDyn                  // dest = a0(args...): a function value
	kTry                  // a failure from here goes to t1; go on at t2
	kEndTry               // the last kTry no longer holds
	kCellNew              // the local of captured dest = a new cell holding a0
	kCellRaw              // dest = the cell of captured register a0
	kUpCell               // dest = the cell of upvalue n of this closure
	kLoadUp               // dest = the value of upvalue n
	kStoreUp              // the value of upvalue n = a0
	kSetUp                // upvalue n of the function a0 = the cell a1
	kFast                 // an operation on an array or an object, done here when it can be (name: which)
	kInitSlot             // field n of a0, being made at a site (a1 its name): its slot, or rt_init_field
	kSiteDone             // a0 is made at the site n, of t1 fields: the site keeps its shape
)

// An arg is a register, a value, or an i32.
type arg struct {
	reg   int // a register, or 0
	val   uint64
	raw   bool // val is an i32, not a value
	local bool // the register itself, not what its cell holds
}

func r(id int) arg          { return arg{reg: id} }
func v(val uint64) arg      { return arg{val: val} }
func raw(n int) arg         { return arg{val: uint64(uint32(n)), raw: true} }
func localOf(id int) arg    { return arg{reg: id, local: true} }
func (a arg) isConst() bool { return a.reg == 0 }

type inst struct {
	k          kind
	dest       int
	args       []arg
	name       string
	op         ir.OpType
	n          int
	t1, t2     int
	pos        token.Position
	class      class // of a kRT call, when overridden
	overridden bool

	handler int // the block a failure here goes to, or -1 (see handlers)

	stage *stageMeta // a stage of a flow: what it is called and what is alive there
}

type block struct {
	id    int
	insts []*inst
}

type lfn struct {
	name     string
	params   []int
	blocks   []*block
	types    map[int]string
	captured map[int]bool
	next     int // the next register to make
	ir       *ir.Function
	byID     map[int]*block
}

func (f *lfn) reg() int {
	f.next++
	return f.next
}

func (f *lfn) newBlock() *block {
	id := 0
	for _, b := range f.blocks {
		if b.id >= id {
			id = b.id + 1
		}
	}
	b := &block{id: id}
	f.blocks = append(f.blocks, b)
	f.byID[id] = b
	return b
}

// ---- Boxed values, as internal/vm/value.go ----

const (
	nanBase    = 0x7FF0000000000000
	kindBool   = nanBase | 0x0001000000000000
	kindInt    = nanBase | 0x0002000000000000
	kindHeap   = nanBase | 0x0003000000000000
	valueNull  = nanBase | 0x0004000000000000
	valueTrue  = kindBool | 1
	valueFalse = kindBool
	payload    = 0x0000FFFFFFFFFFFF
	canonNaN   = nanBase | 1
)

func boxInt(n int64) uint64 { return kindInt | uint64(n)&payload }
func boxFloat(f float64) uint64 {
	if f != f {
		return canonNaN
	}
	return math.Float64bits(f)
}

// ---- The statics: texts the compiler makes, before the heap ----

type statics struct {
	base  uint32
	data  []byte
	index map[string]uint32
}

const (
	typeString = 1
	flagStatic = 4
)

// str is the value of a text made by the compiler.
func (s *statics) str(text string) uint64 {
	if at, ok := s.index[text]; ok {
		return kindHeap | uint64(at)
	}
	at := s.base + uint32(len(s.data))
	size := (16 + len(text) + 7) &^ 7
	obj := make([]byte, size)
	obj[0] = typeString
	obj[1] = flagStatic
	binary.LittleEndian.PutUint32(obj[4:], uint32(size))
	binary.LittleEndian.PutUint32(obj[8:], uint32(len(text)))
	binary.LittleEndian.PutUint32(obj[12:], uint32(utf8.RuneCountInString(text)))
	copy(obj[16:], text)
	s.data = append(s.data, obj...)
	s.index[text] = at
	return kindHeap | uint64(at)
}

func (s *statics) end() uint32 { return s.base + uint32(len(s.data)) }

// simpleStruct says whether a descriptor constant is {Name}: one struct or
// variant, no fields to check; and gives the name.
func (s *statics) simpleStruct(a arg) (string, bool) {
	if !a.isConst() || a.raw || a.val&0xFFFF000000000000 != kindHeap {
		return "", false
	}
	for text, at := range s.index {
		if uint64(at) == a.val&payload {
			if len(text) > 2 && text[0] == '{' && text[len(text)-1] == '}' && !strings.ContainsAny(text[1:len(text)-1], ":|{}#") {
				return text[1 : len(text)-1], true
			}
			return "", false
		}
	}
	return "", false
}

// cache is the place of an inline cache: 8 bytes, a shape and a slot,
// zero until the first time the instruction finds its field.
func (s *statics) cache() uint32 { return s.cacheOf(8) }

// cacheOf is the place of an inline cache of that many bytes, aligned.
func (s *statics) cacheOf(n int) uint32 {
	for len(s.data)%8 != 0 {
		s.data = append(s.data, 0)
	}
	at := s.base + uint32(len(s.data))
	s.data = append(s.data, make([]byte, n)...)
	return at
}

// ---- Lowering ----

type lowerer struct {
	g    *gen
	fn   *ir.Function
	out  *lfn
	cur  *block
	pos  token.Position
	name map[int]string // registers that hold the name of a function
	text map[int]string // registers that only ever hold a text constant
	used map[int]bool   // those of them read as values
	made map[int]bool   // registers just made by NEW*, set field by field
	site map[int]*site  // of them, those made at a site that keeps their shape
}

// site is a place a struct is made, its fields set one after the other:
// once made, the object has its final shape, which the site keeps, and
// the next ones are made with it.
type site struct {
	at     uint32 // the static that keeps the shape
	fields int
	next   int // the next field set
}

func (g *gen) lower(fn *ir.Function) (*lfn, error) {
	out := &lfn{name: fn.Name, types: fn.Types, captured: map[int]bool{}, ir: fn, byID: map[int]*block{}}
	if out.types == nil {
		out.types = map[int]string{}
	}
	l := &lowerer{g: g, fn: fn, out: out, name: map[int]string{}, used: map[int]bool{}, text: map[int]string{}}
	defs := map[int]int{}

	// Registers: what holds a function's name, and what closures capture
	other := map[int]bool{}
	for _, b := range fn.Blocks {
		for _, in := range b.Instructions {
			if in.Dest != nil {
				if in.Dest.ID > out.next {
					out.next = in.Dest.ID
				}
				defs[in.Dest.ID]++
				if c, ok := constOf(in); ok && c.Type == "String" {
					if str, ok := c.Val.(string); ok {
						l.text[in.Dest.ID] = str
					}
				}
				if c, ok := constOf(in); ok && c.Type == "FuncRef" {
					if s, ok := c.Val.(string); ok {
						if have, seen := l.name[in.Dest.ID]; !seen || have == s {
							l.name[in.Dest.ID] = s
							continue
						}
					}
				}
				other[in.Dest.ID] = true
			}
			for i, op := range in.Operands {
				if rr, ok := regOf(op); ok {
					if rr.ID > out.next {
						out.next = rr.ID
					}
					if !(in.Op == ir.OpCall && i == 0) {
						l.used[rr.ID] = true
					}
					if in.Op == ir.OpMakeClosure || in.Op == ir.OpCloseUpvalues {
						out.captured[rr.ID] = true
					}
				}
			}
		}
	}
	for id := range other {
		delete(l.name, id)
	}
	for id, n := range defs {
		if n != 1 {
			delete(l.text, id)
		}
	}
	for _, p := range fn.Params {
		out.params = append(out.params, p.ID)
		if p.ID > out.next {
			out.next = p.ID
		}
	}

	// The blocks keep their numbers; the new ones come after
	for _, b := range fn.Blocks {
		nb := &block{id: b.ID}
		out.blocks = append(out.blocks, nb)
		out.byID[b.ID] = nb
	}
	for i, b := range fn.Blocks {
		l.cur = out.blocks[i]
		l.made = map[int]bool{}
		l.site = map[int]*site{}
		if b == fn.EntryBlock || (fn.EntryBlock == nil && i == 0) {
			l.prologue()
		}
		for j, in := range b.Instructions {
			l.pos = in.Pos
			if err := l.instr(in, b.Instructions[j+1:]); err != nil {
				return nil, fmt.Errorf("%s: %w", fn.Name, err)
			}
		}
	}
	// The entry block first: the state machine starts at case 0
	if fn.EntryBlock != nil && len(out.blocks) > 0 && out.blocks[0].id != fn.EntryBlock.ID {
		for i, b := range out.blocks {
			if b.id == fn.EntryBlock.ID {
				out.blocks[0], out.blocks[i] = out.blocks[i], out.blocks[0]
				break
			}
		}
	}
	return out, nil
}

func constOf(in *ir.Instruction) (ir.Constant, bool) {
	if in.Op != ir.OpMov || len(in.Operands) != 1 {
		return ir.Constant{}, false
	}
	c, ok := in.Operands[0].(ir.Constant)
	return c, ok
}

func regOf(v ir.Value) (ir.Register, bool) {
	switch x := v.(type) {
	case ir.Register:
		return x, true
	case *ir.Register:
		if x != nil {
			return *x, true
		}
	}
	return ir.Register{}, false
}

func (l *lowerer) emit(in *inst) *inst {
	in.pos = l.pos
	l.cur.insts = append(l.cur.insts, in)
	return in
}

// prologue gives each captured variable its cell.
func (l *lowerer) prologue() {
	isParam := map[int]bool{}
	for _, p := range l.out.params {
		isParam[p] = true
	}
	for _, id := range sortedKeys(l.out.captured) {
		init := v(valueNull)
		if isParam[id] {
			init = localOf(id)
		}
		l.emit(&inst{k: kCellNew, dest: id, args: []arg{init}})
	}
}

func (l *lowerer) operand(op ir.Value) (arg, error) {
	if rr, ok := regOf(op); ok {
		return r(rr.ID), nil
	}
	c, ok := op.(ir.Constant)
	if !ok {
		return arg{}, fmt.Errorf("unsupported operand %T", op)
	}
	return l.constant(c)
}

func (l *lowerer) constant(c ir.Constant) (arg, error) {
	switch c.Type {
	case "Null":
		return v(valueNull), nil
	case "Bool":
		if b, _ := c.Val.(bool); b {
			return v(valueTrue), nil
		}
		return v(valueFalse), nil
	case "Int":
		n, ok := toInt64(c.Val)
		if !ok {
			return arg{}, fmt.Errorf("invalid integer constant %v", c.Val)
		}
		return v(boxInt(n)), nil
	case "Float":
		f, _ := c.Val.(float64)
		return v(boxFloat(f)), nil
	case "String":
		s, _ := c.Val.(string)
		return v(l.g.statics.str(s)), nil
	}
	switch x := c.Val.(type) {
	case nil:
		return v(valueNull), nil
	case bool:
		if x {
			return v(valueTrue), nil
		}
		return v(valueFalse), nil
	case int, int64:
		n, _ := toInt64(x)
		return v(boxInt(n)), nil
	case float64:
		return v(boxFloat(x)), nil
	case string:
		return v(l.g.statics.str(x)), nil
	}
	return arg{}, fmt.Errorf("unsupported constant %v of type %s", c.Val, c.Type)
}

func toInt64(v interface{}) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case int32:
		return int64(n), true
	case uint16:
		return int64(n), true
	case float64:
		return int64(n), n == math.Trunc(n)
	}
	return 0, false
}

func dest(in *ir.Instruction) int {
	if in.Dest == nil {
		return 0
	}
	return in.Dest.ID
}

func (l *lowerer) args(ops []ir.Value) ([]arg, error) {
	out := make([]arg, 0, len(ops))
	for _, op := range ops {
		a, err := l.operand(op)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

func (l *lowerer) blockArg(op ir.Value) (int, error) {
	if b, ok := op.(*ir.BasicBlock); ok {
		return b.ID, nil
	}
	return 0, fmt.Errorf("a jump to %T", op)
}

func (l *lowerer) rt(dest int, name string, args ...arg) *inst {
	return l.emit(&inst{k: kRT, dest: dest, name: name, args: args})
}

func (l *lowerer) instr(in *ir.Instruction, rest []*ir.Instruction) error {
	d := dest(in)
	switch in.Op {
	case ir.OpNop, ir.OpStage:
		return nil

	case ir.OpMov:
		if _, isName := l.name[d]; isName {
			if !l.used[d] {
				return nil // only ever called
			}
			c, _ := constOf(in)
			name, _ := c.Val.(string)
			i, ok := l.g.funcIndex[name]
			if !ok {
				return fmt.Errorf("unsupported by the wasm backend: the host function %s as a value", name)
			}
			l.rt(d, "rt_func_value", raw(i))
			return nil
		}
		// A register given a different function on each path (the method
		// of a trait chosen by the type of a value) holds a value
		if c, ok := constOf(in); ok && c.Type == "FuncRef" {
			name, _ := c.Val.(string)
			i, ok := l.g.funcIndex[name]
			if !ok {
				return fmt.Errorf("unsupported by the wasm backend: the host function %s as a value", name)
			}
			l.rt(d, "rt_func_value", raw(i))
			return nil
		}
		a, err := l.operand(in.Operands[0])
		if err != nil {
			return err
		}
		l.emit(&inst{k: kMov, dest: d, args: []arg{a}})

	case ir.OpAdd, ir.OpSub, ir.OpMul, ir.OpDiv, ir.OpMod, ir.OpBitAnd, ir.OpBitOr, ir.OpBitXor,
		ir.OpShl, ir.OpShr, ir.OpEq, ir.OpNeq, ir.OpLt, ir.OpLte, ir.OpGt, ir.OpGte:
		a, err := l.args(in.Operands)
		if err != nil {
			return err
		}
		if len(a) != 2 {
			return fmt.Errorf("%v with %d operands", in.Op, len(a))
		}
		l.emit(&inst{k: kBin, dest: d, op: in.Op, args: a})

	case ir.OpNeg, ir.OpNot:
		a, err := l.args(in.Operands)
		if err != nil {
			return err
		}
		l.emit(&inst{k: kUn, dest: d, op: in.Op, args: a})

	case ir.OpJmp:
		t, err := l.blockArg(in.Operands[0])
		if err != nil {
			return err
		}
		l.emit(&inst{k: kJmp, t1: t})

	case ir.OpBr:
		c, err := l.operand(in.Operands[0])
		if err != nil {
			return err
		}
		t1, err1 := l.blockArg(in.Operands[1])
		t2, err2 := l.blockArg(in.Operands[2])
		if err1 != nil || err2 != nil {
			return fmt.Errorf("bad branch")
		}
		l.emit(&inst{k: kBr, args: []arg{c}, t1: t1, t2: t2})

	case ir.OpRet:
		ret := &inst{k: kRet}
		if len(in.Operands) > 0 && in.Operands[0] != nil {
			a, err := l.operand(in.Operands[0])
			if err != nil {
				return err
			}
			ret.args = []arg{a}
		}
		l.emit(ret)

	case ir.OpTry:
		h, err1 := l.blockArg(in.Operands[0])
		b, err2 := l.blockArg(in.Operands[1])
		if err1 != nil || err2 != nil {
			return fmt.Errorf("bad try")
		}
		l.emit(&inst{k: kTry, t1: h, t2: b})

	case ir.OpEndTry:
		l.emit(&inst{k: kEndTry})

	case ir.OpRethrow:
		l.rt(0, "rt_rethrow")
		l.emit(&inst{k: kRet})

	case ir.OpCall:
		return l.call(in, d, rest)

	case ir.OpNewStruct, ir.OpNewVariant:
		name, _ := in.Operands[0].(ir.Constant).Val.(string)
		kindNum := 1
		if in.Op == ir.OpNewVariant {
			kindNum = 2
		}
		fields := 0
		for _, next := range rest {
			if next.Op == ir.OpSetField && len(next.Operands) > 0 {
				if rr, ok := regOf(next.Operands[0]); ok && rr.ID == d {
					fields++
				}
			}
		}
		// The fields, in the order they are set: all known, each once,
		// the object is made with its final shape from the second time on
		var names []string
		distinct := map[string]bool{}
		for _, next := range rest {
			if next.Op == ir.OpSetField && len(next.Operands) > 1 {
				if rr, ok := regOf(next.Operands[0]); ok && rr.ID == d {
					key, isText := next.Operands[1].(ir.Constant).Val.(string)
					if !isText || distinct[key] {
						names = nil
						break
					}
					distinct[key] = true
					names = append(names, key)
				}
			}
		}
		l.made[d] = true
		// A value of a generic type whose type arguments are known here
		// carries them: Box<Int>, Option<Int>.Some
		typeName, of := codes.Made(name)
		carried, shown := v(valueNull), v(valueNull)
		if of != "" {
			carried, shown = v(l.g.statics.str(of)), v(l.g.statics.str(codes.Written(of)))
		}
		if len(names) > 0 && len(names) == fields && !l.out.captured[d] {
			at := l.g.statics.cache()
			l.site[d] = &site{at: at, fields: fields}
			l.rt(d, "rt_new_site", raw(int(at)), raw(kindNum), v(l.g.statics.str(typeName)), carried, shown, raw(fields))
		} else {
			l.rt(d, "rt_new_object", raw(kindNum), v(l.g.statics.str(typeName)), carried, shown, raw(fields))
		}

	case ir.OpSetField:
		target, err := l.operand(in.Operands[0])
		if err != nil {
			return err
		}
		name, _ := in.Operands[1].(ir.Constant).Val.(string)
		value, err := l.operand(in.Operands[2])
		if err != nil {
			return err
		}
		if st := l.site[target.reg]; st != nil && st.next < st.fields {
			l.emit(&inst{k: kInitSlot, args: []arg{target, v(l.g.statics.str(name)), value}, n: st.next})
			st.next++
			if st.next == st.fields {
				l.emit(&inst{k: kSiteDone, args: []arg{target}, n: int(st.at), t1: st.fields})
				delete(l.site, target.reg)
			}
		} else if l.made[target.reg] && !l.out.captured[target.reg] {
			l.rt(0, "rt_init_field", target, v(l.g.statics.str(name)), value)
		} else {
			l.emit(&inst{k: kFast, name: "set_field", args: []arg{target, v(l.g.statics.str(name)), value}, n: int(l.g.statics.cache())})
		}

	case ir.OpGetField, ir.OpGetMethod:
		target, err := l.operand(in.Operands[0])
		if err != nil {
			return err
		}
		name, _ := in.Operands[1].(ir.Constant).Val.(string)
		if in.Op == ir.OpGetMethod {
			l.emit(&inst{k: kFast, dest: d, name: "get_method", args: []arg{target, v(l.g.statics.str(name))}, n: l.g.selector(name)})
			break
		}
		l.emit(&inst{k: kFast, dest: d, name: "get_field", args: []arg{target, v(l.g.statics.str(name))}, n: int(l.g.statics.cache())})

	case ir.OpNewArray:
		capacity := 0
		if len(in.Operands) > 0 {
			if c, ok := in.Operands[0].(ir.Constant); ok {
				n, _ := toInt64(c.Val)
				capacity = int(n)
			}
		}
		l.rt(d, "rt_new_array", raw(capacity))

	case ir.OpGetIndex, ir.OpSetIndex, ir.OpLen, ir.OpPush:
		a, err := l.args(in.Operands)
		if err != nil {
			return err
		}
		fn := map[ir.OpType]string{ir.OpGetIndex: "get_index", ir.OpSetIndex: "set_index", ir.OpLen: "len", ir.OpPush: "push"}[in.Op]
		l.emit(&inst{k: kFast, dest: d, name: fn, args: a})

	case ir.OpOnce:
		return l.once(in, d)

	case ir.OpMakeClosure:
		return l.closure(in, d)

	case ir.OpCloseUpvalues:
		for _, op := range in.Operands {
			if rr, ok := regOf(op); ok {
				l.emit(&inst{k: kCellNew, dest: rr.ID, args: []arg{r(rr.ID)}})
			}
		}

	case ir.OpLoadUpvalue:
		n, _ := toInt64(in.Operands[0].(ir.Constant).Val)
		l.emit(&inst{k: kLoadUp, dest: d, n: int(n)})

	case ir.OpStoreUpvalue:
		n, _ := toInt64(in.Operands[0].(ir.Constant).Val)
		a, err := l.operand(in.Operands[1])
		if err != nil {
			return err
		}
		l.emit(&inst{k: kStoreUp, n: int(n), args: []arg{a}})

	default:
		return fmt.Errorf("unsupported by the wasm backend: %v at %v", in.Op, in.Pos)
	}
	return nil
}

func (l *lowerer) call(in *ir.Instruction, d int, rest []*ir.Instruction) error {
	args, err := l.args(in.Operands[1:])
	if err != nil {
		return err
	}
	callee, _ := regOf(in.Operands[0])
	name, known := l.name[callee.ID]
	if !known {
		f, err := l.operand(in.Operands[0])
		if err != nil {
			return err
		}
		l.emit(&inst{k: kDyn, dest: d, args: append([]arg{f}, args...)})
		return nil
	}
	if fn, defined := l.g.defined[name]; defined {
		want := len(fn.Params)
		if want != len(args) {
			return fmt.Errorf("a call of %s with %d arguments, it takes %d", name, len(args), want)
		}
		if fn.Step {
			l.stepCall(fn, d, args)
			return nil
		}
		l.emit(&inst{k: kCall, dest: d, name: name, args: args})
		return nil
	}
	if name == "std.flow.passStage" && len(rest) > 0 && rest[0].Op == ir.OpStage {
		return l.stage(d, rest[0])
	}
	switch name {
	case "println", "print", "panic":
		texts := make([]arg, len(args))
		for i, a := range args {
			t := l.out.reg()
			l.emit(&inst{k: kCall, dest: t, name: helperShow, args: []arg{a}})
			texts[i] = r(t)
		}
		host := map[string]string{"println": "print_line", "print": "print", "panic": "panic"}[name]
		l.emit(&inst{k: kHost, dest: d, name: host, args: texts})
	case "toString", "__text":
		if len(args) != 1 {
			return fmt.Errorf("%s expects 1 argument", name)
		}
		l.emit(&inst{k: kCall, dest: d, name: helperText, args: args})
	case "__slice":
		l.rt(d, "rt_slice", args...)
	case "__push":
		l.rt(d, "rt_push_fn", args...)
	case "std.result.protect":
		l.emit(&inst{k: kCall, dest: d, name: helperProtect, args: args})
	case "__is", "__cast":
		if len(args) == 3 {
			// The type is read from the type arguments self carries: the
			// host's to tell
			l.emit(&inst{k: kHost, dest: d, name: name, args: args})
			return nil
		}
		if len(args) != 2 {
			return fmt.Errorf("%s expects 2 or 3 arguments", name)
		}
		l.typeTest(name, d, args[0], args[1])
	case "__carry":
		if len(args) != 3 {
			return fmt.Errorf("%s expects 3 arguments", name)
		}
		l.emit(&inst{k: kHost, dest: d, name: name, args: args})
	default:
		if rt, ok := nativeIntrinsics[name]; ok {
			l.rt(d, rt, args...)
			return nil
		}
		if rt, ok := nativeFirst[name]; ok && len(args) == len(intrinsics[rt].params) {
			l.runtimeFirst(rt, name, d, args)
			return nil
		}
		l.emit(&inst{k: kHost, dest: d, name: name, args: args})
	}
	return nil
}

// once: the value of a constant, made the first time.
//
//	cur:  t = once_made(i); brzero t, make, done
//	make: v = fn(); once_set(i, v, frozen); jmp done
//	done: dest = once_get(i)
func (l *lowerer) once(in *ir.Instruction, d int) error {
	name, _ := in.Operands[0].(ir.Constant).Val.(string)
	fn, ok := l.g.defined[name]
	if !ok {
		return fmt.Errorf("the constant made by %s has no function", name)
	}
	slot, seen := l.g.onceIndex[name]
	if !seen {
		slot = len(l.g.onceIndex)
		l.g.onceIndex[name] = slot
	}
	frozen := 1
	if strings.HasPrefix(name, resolve.VariablePrefix) {
		frozen = 0
	}
	t := l.out.reg()
	make, done := l.out.newBlock(), l.out.newBlock()
	l.rt(t, "rt_once_made", raw(slot))
	l.emit(&inst{k: kBrZero, args: []arg{r(t)}, t1: make.id, t2: done.id})

	l.cur = make
	value := l.out.reg()
	l.emit(&inst{k: kCall, dest: value, name: fn.Name})
	l.rt(0, "rt_once_set", raw(slot), r(value), raw(frozen))
	l.emit(&inst{k: kJmp, t1: done.id})

	l.cur = done
	l.rt(d, "rt_once_get", raw(slot))
	return nil
}

func (l *lowerer) closure(in *ir.Instruction, d int) error {
	ref, _ := in.Operands[0].(ir.Constant)
	name, _ := ref.Val.(string)
	fn, ok := l.g.defined[name]
	if !ok {
		return fmt.Errorf("a closure of %s, which is not a function of the program", name)
	}
	caps := in.Operands[1:]
	l.rt(d, "rt_new_func", raw(l.g.funcIndex[name]), raw(len(fn.Params)), v(l.g.statics.str(name)), raw(len(caps)))
	for i, c := range caps {
		cell := l.out.reg()
		if rr, ok := regOf(c); ok {
			l.emit(&inst{k: kCellRaw, dest: cell, args: []arg{localOf(rr.ID)}})
		} else {
			k, _ := c.(ir.Constant)
			n, ok := toInt64(k.Val)
			if !ok || k.Type != "Upvalue" {
				return fmt.Errorf("cannot capture %v", c)
			}
			l.emit(&inst{k: kUpCell, dest: cell, n: int(n)})
		}
		l.emit(&inst{k: kSetUp, n: i, args: []arg{r(d), r(cell)}})
	}
	return nil
}

func sortedKeys(m map[int]bool) []int {
	var keys []int
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j-1] > keys[j]; j-- {
			keys[j-1], keys[j] = keys[j], keys[j-1]
		}
	}
	return keys
}

// typeTest is `value is Type` and `value as Type`: the runtime says yes or
// no, and the host is asked only for what it cannot say (the type of a
// function), and for why a cast fails.
//
//	cur:  t = rt_is(v, d); brzero t, host, known
//	known: [is] dest = t; jmp done
//	       [as] br t, ok, host
//	ok:   dest = v; jmp done
//	host: dest = host.__is/__cast(v, d); jmp done
func (l *lowerer) typeTest(name string, d int, value, descriptor arg) {
	t := l.out.reg()
	if d == 0 {
		d = l.out.reg()
	}
	if descriptor.reg != 0 {
		if text, ok := l.text[descriptor.reg]; ok {
			descriptor = v(l.g.statics.str(text))
		}
	}
	if typeName, ok := l.g.statics.simpleStruct(descriptor); ok {
		// {Name}: whether it is a value of that struct or variant, with
		// the answers of the last shapes kept (an inline cache)
		cache := int(l.g.statics.cache())
		if name == "__is" {
			l.emit(&inst{k: kFast, dest: d, name: "is_name", args: []arg{value, v(l.g.statics.str(typeName))}, n: cache})
			return
		}
		ok, host, done := l.out.newBlock(), l.out.newBlock(), l.out.newBlock()
		l.emit(&inst{k: kFast, dest: t, name: "is_name", args: []arg{value, v(l.g.statics.str(typeName))}, n: cache})
		l.emit(&inst{k: kBr, args: []arg{r(t)}, t1: ok.id, t2: host.id})
		l.cur = ok
		l.emit(&inst{k: kMov, dest: d, args: []arg{value}})
		l.emit(&inst{k: kJmp, t1: done.id})
		l.cur = host
		l.emit(&inst{k: kHost, dest: d, name: name, args: []arg{value, descriptor}})
		l.emit(&inst{k: kJmp, t1: done.id})
		l.cur = done
		return
	}
	known, host, done := l.out.newBlock(), l.out.newBlock(), l.out.newBlock()
	l.rt(t, "rt_is", value, descriptor)
	l.emit(&inst{k: kBrZero, args: []arg{r(t)}, t1: host.id, t2: known.id})

	l.cur = known
	if name == "__is" {
		l.emit(&inst{k: kMov, dest: d, args: []arg{r(t)}})
		l.emit(&inst{k: kJmp, t1: done.id})
	} else {
		ok := l.out.newBlock()
		l.emit(&inst{k: kBr, args: []arg{r(t)}, t1: ok.id, t2: host.id})
		l.cur = ok
		l.emit(&inst{k: kMov, dest: d, args: []arg{value}})
		l.emit(&inst{k: kJmp, t1: done.id})
	}

	l.cur = host
	l.emit(&inst{k: kHost, dest: d, name: name, args: []arg{value, descriptor}})
	l.emit(&inst{k: kJmp, t1: done.id})
	l.cur = done
}

// runtimeFirst calls a native the runtime does when it can, the host when
// it gives 0:
//
//	cur:  t = rt(args); brzero t, host, ok
//	ok:   dest = t; jmp done
//	host: dest = host.name(args); jmp done
func (l *lowerer) runtimeFirst(rt, name string, d int, args []arg) {
	t := l.out.reg()
	if d == 0 {
		d = l.out.reg()
	}
	ok, host, done := l.out.newBlock(), l.out.newBlock(), l.out.newBlock()
	l.rt(t, rt, args...)
	l.emit(&inst{k: kBrZero, args: []arg{r(t)}, t1: host.id, t2: ok.id})
	l.cur = ok
	l.emit(&inst{k: kMov, dest: d, args: []arg{r(t)}})
	l.emit(&inst{k: kJmp, t1: done.id})
	l.cur = host
	l.emit(&inst{k: kHost, dest: d, name: name, args: args})
	l.emit(&inst{k: kJmp, t1: done.id})
	l.cur = done
}

// stepCall is a call of a step of a flow: the runtime of flows is asked
// first (the host), and may answer it, with what the step returned once
// already; otherwise the program calls it as any function.
//
//	cur:  a = host.$step_ask(name, args...); br a, yes, no
//	yes:  dest = host.$step_answer(); jmp done
//	no:   dest = fn(args...); jmp done
func (l *lowerer) stepCall(fn *ir.Function, d int, args []arg) {
	a := l.out.reg()
	if d == 0 {
		d = l.out.reg()
	}
	yes, no, done := l.out.newBlock(), l.out.newBlock(), l.out.newBlock()
	l.emit(&inst{k: kHost, dest: a, name: "$step_ask", args: append([]arg{v(l.g.statics.str(fn.Name))}, args...)})
	l.emit(&inst{k: kBr, args: []arg{r(a)}, t1: yes.id, t2: no.id})
	l.cur = yes
	l.emit(&inst{k: kHost, dest: d, name: "$step_answer"})
	l.emit(&inst{k: kJmp, t1: done.id})
	l.cur = no
	l.emit(&inst{k: kCall, dest: d, name: fn.Name, args: args})
	l.emit(&inst{k: kJmp, t1: done.id})
	l.cur = done
}

// stage is `stage name;` in a flow: the host is told, with the variables
// alive there, which it keeps as data. It is where an instance can be
// taken up from (StartAtStage): wasmgen notes where the call is and
// where each variable is in the frame of the function.
func (l *lowerer) stage(d int, at *ir.Instruction) error {
	name, _ := at.Operands[0].(ir.Constant).Val.(string)
	meta := &stageMeta{name: name}
	args := []arg{v(l.g.statics.str(name)), v(l.g.statics.str(l.fn.Name))}
	for i := 2; i+1 < len(at.Operands); i += 2 {
		variable, _ := at.Operands[i].(ir.Constant).Val.(string)
		rr, ok := regOf(at.Operands[i+1])
		if !ok {
			return fmt.Errorf("stage %s: %s is not in a register", name, variable)
		}
		meta.vars = append(meta.vars, variable)
		meta.regs = append(meta.regs, rr.ID)
		args = append(args, r(rr.ID))
	}
	l.emit(&inst{k: kHost, dest: d, name: "$stage", args: args, stage: meta})
	return nil
}

type stageMeta struct {
	name string
	vars []string
	regs []int
}

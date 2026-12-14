package wasmgen

// A small writer of WebAssembly binary modules: what the generator needs
// and no more. See https://webassembly.github.io/spec/core/binary/.

const (
	i32 = 0x7F
	i64 = 0x7E
	f64 = 0x7C
)

// Instruction opcodes the generator uses.
const (
	opUnreachable       = 0x00
	opNop               = 0x01
	opBlock             = 0x02
	opLoop              = 0x03
	opIf                = 0x04
	opElse              = 0x05
	opEnd               = 0x0B
	opBr                = 0x0C
	opBrIf              = 0x0D
	opBrTable           = 0x0E
	opReturn            = 0x0F
	opCall              = 0x10
	opCallIndirect      = 0x11
	opDrop              = 0x1A
	opSelect            = 0x1B
	opLocalGet          = 0x20
	opLocalSet          = 0x21
	opLocalTee          = 0x22
	opGlobalGet         = 0x23
	opGlobalSet         = 0x24
	opI32Load           = 0x28
	opI64Load           = 0x29
	opI32Store          = 0x36
	opI64Store          = 0x37
	opI32Const          = 0x41
	opI64Const          = 0x42
	opI32Eqz            = 0x45
	opI32Eq             = 0x46
	opI32Ne             = 0x47
	opI32LtU            = 0x49
	opI32GtU            = 0x4B
	opI32GeU            = 0x4F
	opI64Eqz            = 0x50
	opI64Eq             = 0x51
	opI64Ne             = 0x52
	opI64LtS            = 0x53
	opI64GtS            = 0x55
	opI64LeS            = 0x57
	opI64GeS            = 0x59
	opF64Eq             = 0x61
	opF64Ne             = 0x62
	opF64Lt             = 0x63
	opF64Gt             = 0x64
	opF64Le             = 0x65
	opF64Ge             = 0x66
	opI32Add            = 0x6A
	opI32Sub            = 0x6B
	opI32And            = 0x71
	opI32Or             = 0x72
	opI64Add            = 0x7C
	opI64Sub            = 0x7D
	opI64Mul            = 0x7E
	opI64DivS           = 0x7F
	opI64RemS           = 0x81
	opI64And            = 0x83
	opI64Or             = 0x84
	opI64Xor            = 0x85
	opI64Shl            = 0x86
	opI64ShrS           = 0x87
	opF64Neg            = 0x9A
	opF64Add            = 0xA0
	opF64Sub            = 0xA1
	opF64Mul            = 0xA2
	opF64Div            = 0xA3
	opI32WrapI64        = 0xA7
	opI64ExtendU        = 0xAD
	opF64ConvertI64S    = 0xB9
	opI64ReinterpretF64 = 0xBD
	opF64ReinterpretI64 = 0xBF
	blockVoid           = 0x40
)

type buf []byte

func (b *buf) byte(v byte)    { *b = append(*b, v) }
func (b *buf) bytes(v []byte) { *b = append(*b, v...) }
func (b *buf) name(s string)  { b.u32(uint32(len(s))); *b = append(*b, s...) }
func (b *buf) vec(n int)      { b.u32(uint32(n)) }
func (b *buf) section(id byte, body buf) {
	b.byte(id)
	b.u32(uint32(len(body)))
	b.bytes(body)
}

func (b *buf) u32(v uint32) {
	for {
		c := byte(v & 0x7F)
		v >>= 7
		if v != 0 {
			c |= 0x80
		}
		b.byte(c)
		if v == 0 {
			return
		}
	}
}

func (b *buf) s64(v int64) {
	for {
		c := byte(v & 0x7F)
		v >>= 7
		done := (v == 0 && c&0x40 == 0) || (v == -1 && c&0x40 != 0)
		if !done {
			c |= 0x80
		}
		b.byte(c)
		if done {
			return
		}
	}
}

func (b *buf) s32(v int32) { b.s64(int64(v)) }

// memarg: alignment (log2) and offset of a load or store.
func (b *buf) memarg(align, offset uint32) { b.u32(align); b.u32(offset) }

// Shorthands for the instructions written most.
func (b *buf) i32c(v int32)       { b.byte(opI32Const); b.s32(v) }
func (b *buf) i64c(v uint64)      { b.byte(opI64Const); b.s64(int64(v)) }
func (b *buf) get(l uint32)       { b.byte(opLocalGet); b.u32(l) }
func (b *buf) set(l uint32)       { b.byte(opLocalSet); b.u32(l) }
func (b *buf) tee(l uint32)       { b.byte(opLocalTee); b.u32(l) }
func (b *buf) call(f uint32)      { b.byte(opCall); b.u32(f) }
func (b *buf) br(depth uint32)    { b.byte(opBr); b.u32(depth) }
func (b *buf) ifVoid()            { b.byte(opIf); b.byte(blockVoid) }
func (b *buf) end()               { b.byte(opEnd) }
func (b *buf) loadI32(at uint32)  { b.i32c(0); b.byte(opI32Load); b.memarg(2, at) }
func (b *buf) loadI64(off uint32) { b.byte(opI64Load); b.memarg(3, off) }
func (b *buf) storeI64(off uint32) {
	b.byte(opI64Store)
	b.memarg(3, off)
}

type funcType struct {
	params  string // one letter per parameter: i (i32), l (i64), d (f64)
	results string
}

func valtype(c byte) byte {
	switch c {
	case 'i':
		return i32
	case 'd':
		return f64
	}
	return i64
}

type importFunc struct {
	module, name string
	typ          int
}

type defFunc struct {
	name   string
	typ    int
	locals []byte // value types of the locals after the parameters
	body   buf    // instructions, without the final end
	export bool
}

type dataSegment struct {
	offset uint32
	data   []byte
}

type module struct {
	types    []funcType
	imports  []importFunc
	funcs    []defFunc
	memPages uint32 // the least the imported memory must have
	table    []int  // defined function index for each call_indirect slot
	data     []dataSegment
}

func (m *module) typeIndex(t funcType) int {
	for i, have := range m.types {
		if have == t {
			return i
		}
	}
	m.types = append(m.types, t)
	return len(m.types) - 1
}

func (m *module) encode() []byte {
	var out buf
	out.bytes([]byte{0x00, 0x61, 0x73, 0x6D, 0x01, 0x00, 0x00, 0x00})

	var s buf
	s.vec(len(m.types))
	for _, t := range m.types {
		s.byte(0x60)
		s.vec(len(t.params))
		for i := 0; i < len(t.params); i++ {
			s.byte(valtype(t.params[i]))
		}
		s.vec(len(t.results))
		for i := 0; i < len(t.results); i++ {
			s.byte(valtype(t.results[i]))
		}
	}
	out.section(1, s)

	// Imports: the functions, then the memory of the runtime
	s = nil
	s.vec(len(m.imports) + 1)
	for _, im := range m.imports {
		s.name(im.module)
		s.name(im.name)
		s.byte(0x00)
		s.u32(uint32(im.typ))
	}
	s.name("rt")
	s.name("memory")
	s.byte(0x02)
	s.byte(0x00)
	s.u32(m.memPages)
	out.section(2, s)

	s = nil
	s.vec(len(m.funcs))
	for _, f := range m.funcs {
		s.u32(uint32(f.typ))
	}
	out.section(3, s)

	if len(m.table) != 0 {
		s = nil
		s.vec(1)
		s.byte(0x70) // funcref
		s.byte(0x00)
		s.u32(uint32(len(m.table)))
		out.section(4, s)
	}

	s = nil
	exports := 0
	for _, f := range m.funcs {
		if f.export {
			exports++
		}
	}
	s.vec(exports)
	for i, f := range m.funcs {
		if f.export {
			s.name(f.name)
			s.byte(0x00)
			s.u32(uint32(len(m.imports) + i))
		}
	}
	out.section(7, s)

	if len(m.table) != 0 {
		s = nil
		s.vec(1)
		s.byte(0x00) // active, table 0, offset expression, function indices
		s.i32c(0)
		s.end()
		s.vec(len(m.table))
		for _, i := range m.table {
			s.u32(uint32(len(m.imports) + i))
		}
		out.section(9, s)
	}

	s = nil
	s.vec(len(m.funcs))
	for _, f := range m.funcs {
		var body buf
		var groups [][2]int
		for _, t := range f.locals {
			if n := len(groups); n > 0 && groups[n-1][1] == int(t) {
				groups[n-1][0]++
			} else {
				groups = append(groups, [2]int{1, int(t)})
			}
		}
		body.vec(len(groups))
		for _, g := range groups {
			body.u32(uint32(g[0]))
			body.byte(byte(g[1]))
		}
		body.bytes(f.body)
		body.byte(opEnd)
		s.u32(uint32(len(body)))
		s.bytes(body)
	}
	out.section(10, s)

	if len(m.data) > 0 {
		s = nil
		s.vec(len(m.data))
		for _, d := range m.data {
			s.byte(0x00)
			s.i32c(int32(d.offset))
			s.end()
			s.vec(len(d.data))
			s.bytes(d.data)
		}
		out.section(11, s)
	}

	// Function names, for readable traps
	var names buf
	names.vec(len(m.imports) + len(m.funcs))
	for i, im := range m.imports {
		names.u32(uint32(i))
		names.name(im.module + "." + im.name)
	}
	for i, f := range m.funcs {
		names.u32(uint32(len(m.imports) + i))
		names.name(f.name)
	}
	var sub buf
	sub.byte(1)
	sub.u32(uint32(len(names)))
	sub.bytes(names)
	var custom buf
	custom.name("name")
	custom.bytes(sub)
	out.section(0, custom)

	return out
}

// More opcodes, for the fast paths (emit.go).
const (
	opI32Load8U = 0x2D
	opI64GeU    = 0x5A
	opI32Shl    = 0x74
)

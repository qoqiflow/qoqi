package wasmgen

// A small writer of WebAssembly binary modules: just what the generator
// needs (one memory, i64 globals and an i32 one, imported and defined
// functions, exports). See https://webassembly.github.io/spec/core/binary/.

const (
	i32 = 0x7F
	i64 = 0x7E
)

// Instruction opcodes the generator uses.
const (
	opUnreachable = 0x00
	opBlock       = 0x02
	opLoop        = 0x03
	opIf          = 0x04
	opElse        = 0x05
	opEnd         = 0x0B
	opBr          = 0x0C
	opBrIf        = 0x0D
	opBrTable     = 0x0E
	opReturn      = 0x0F
	opCall        = 0x10
	opDrop        = 0x1A
	opLocalGet    = 0x20
	opLocalSet    = 0x21
	opLocalTee    = 0x22
	opGlobalGet   = 0x23
	opGlobalSet   = 0x24
	opI64Load     = 0x29
	opI64Store    = 0x37
	opI32Const    = 0x41
	opI64Const    = 0x42
	opI32Eqz      = 0x45
	opI32Eq       = 0x46
	opI32Ne       = 0x47
	opI64Eqz      = 0x50
	opI64Eq       = 0x51
	opI64Ne       = 0x52
	opI64LtS      = 0x53
	opI64GtS      = 0x55
	opI64LeS      = 0x57
	opI64GeS      = 0x59
	opI32Add      = 0x6A
	opI32Sub      = 0x6B
	opI64Add      = 0x7C
	opI64Sub      = 0x7D
	opI64Mul      = 0x7E
	opI64DivS     = 0x7F
	opI64RemS     = 0x81
	opI64And      = 0x83
	opI64Or       = 0x84
	opI64Xor      = 0x85
	opI64Shl      = 0x86
	opI64ShrS     = 0x87
	opI32WrapI64  = 0xA7
	opI64ExtendU  = 0xAD
	blockVoid     = 0x40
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

type funcType struct {
	params  int // all i64
	results int // 0 or 1, i64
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

type global struct {
	typ     byte
	mutable bool
	init    int64
	export  string
}

type module struct {
	types   []funcType
	imports []importFunc
	funcs   []defFunc
	globals []global
	pages   uint32 // initial memory size, in 64 KiB pages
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
		s.vec(t.params)
		for i := 0; i < t.params; i++ {
			s.byte(i64)
		}
		s.vec(t.results)
		for i := 0; i < t.results; i++ {
			s.byte(i64)
		}
	}
	out.section(1, s)

	s = nil
	s.vec(len(m.imports))
	for _, im := range m.imports {
		s.name(im.module)
		s.name(im.name)
		s.byte(0x00)
		s.u32(uint32(im.typ))
	}
	out.section(2, s)

	s = nil
	s.vec(len(m.funcs))
	for _, f := range m.funcs {
		s.u32(uint32(f.typ))
	}
	out.section(3, s)

	s = nil
	s.vec(1)
	s.byte(0x00)
	s.u32(m.pages)
	out.section(5, s)

	s = nil
	s.vec(len(m.globals))
	for _, g := range m.globals {
		s.byte(g.typ)
		if g.mutable {
			s.byte(1)
		} else {
			s.byte(0)
		}
		if g.typ == i32 {
			s.byte(opI32Const)
			s.s32(int32(g.init))
		} else {
			s.byte(opI64Const)
			s.s64(g.init)
		}
		s.byte(opEnd)
	}
	out.section(6, s)

	s = nil
	exports := 1 // the memory
	for _, f := range m.funcs {
		if f.export {
			exports++
		}
	}
	for _, g := range m.globals {
		if g.export != "" {
			exports++
		}
	}
	s.vec(exports)
	s.name("memory")
	s.byte(0x02)
	s.u32(0)
	for i, f := range m.funcs {
		if f.export {
			s.name(f.name)
			s.byte(0x00)
			s.u32(uint32(len(m.imports) + i))
		}
	}
	for i, g := range m.globals {
		if g.export != "" {
			s.name(g.export)
			s.byte(0x03)
			s.u32(uint32(i))
		}
	}
	out.section(7, s)

	s = nil
	s.vec(len(m.funcs))
	for _, f := range m.funcs {
		var body buf
		// Locals, run-length encoded by type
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

	// Function names, for readable traps
	var names buf
	names.vec(len(m.imports) + len(m.funcs))
	for i, im := range m.imports {
		names.u32(uint32(i))
		names.name(im.name)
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

package wasmrt

import (
	"strings"

	"github.com/qoqiflow/qoqi/internal/codes"
)

// Reading the values of the program where they are, in its memory: what
// the host tells of them (casts, std.reflect) is about the values
// themselves, not copies. The layouts are those of runtime/rt.h.

// Where an object (rt.h Object) and its shape (Shape) keep what is read.
const (
	objectShape = 8
	objectLen   = 12
	objectSlots = 20

	shapeType    = 8
	shapeVariant = 12
	shapeRoot    = 16
	shapeKeys    = 24
	shapeShown   = 44
)

// heapKind is the type of the object a value is (tString...), and false
// for a value that is not one.
func (m *Machine) heapKind(v uint64) (byte, bool) {
	if v&kindMask != kindHeap {
		return 0, false
	}
	k := m.byteAt(uint32(v & payloadMask))
	if k == tRope {
		k = tString
	}
	return k, true
}

func isInt(v uint64) bool  { return v&kindMask == intBits }
func isBool(v uint64) bool { return v&kindMask == falseBits }
func isNull(v uint64) bool { return v == nullBits }
func isFloat(v uint64) bool {
	return v&0x7FF0000000000000 != 0x7FF0000000000000 || v&0x000F000000000000 == 0
}

// object is a value of a struct or an enum, or a plain object, as it is
// in memory.
type object struct {
	at    uint32
	shape uint32
}

// objectOf is the object a value is, if it is one.
func (m *Machine) objectOf(v uint64) (object, bool) {
	if k, ok := m.heapKind(v); !ok || k != tObject {
		return object{}, false
	}
	at := uint32(v & payloadMask)
	return object{at: at, shape: m.u32(at + objectShape)}, true
}

// typed is the object a value of a struct or an enum is, if it is one.
func (m *Machine) typed(v uint64) (object, bool) {
	o, ok := m.objectOf(v)
	if !ok || m.u32(o.shape+shapeType) == 0 {
		return object{}, false
	}
	return o, true
}

func (m *Machine) textAt(at uint32) string {
	if at == 0 {
		return ""
	}
	return m.stringAt(kindHeap | uint64(at))
}

// typeName is the struct's, or "Enum.Variant": the name the values are
// known by.
func (m *Machine) objTypeName(o object) string { return m.textAt(m.u32(o.shape + shapeType)) }
func (m *Machine) objVariant(o object) bool    { return m.u32(o.shape+shapeVariant) != 0 }
func (m *Machine) objOf(o object) string       { return m.textAt(m.u32(o.shape + shapeOf)) }
func (m *Machine) objRoot(o object) uint32     { return m.u32(o.shape + shapeRoot) }

// objKeys are the fields of an object, in the order they were set.
func (m *Machine) objKeys(o object) []string {
	n := m.u32(o.at + objectLen)
	keys := make([]string, n)
	at := m.u32(o.shape + shapeKeys)
	for i := range keys {
		keys[i] = m.textAt(m.u32(at + 4*uint32(i)))
	}
	return keys
}

// objSlot is the value of the i-th field of an object.
func (m *Machine) objSlot(o object, i int) uint64 {
	v, _ := m.mem.ReadUint64Le(m.u32(o.at+objectSlots) + 8 + 8*uint32(i))
	return v
}

// objGet is the value of a field of an object, and whether it has one.
func (m *Machine) objGet(o object, name string) (uint64, bool) {
	for i, key := range m.objKeys(o) {
		if key == name {
			return m.objSlot(o, i), true
		}
	}
	return nullBits, false
}

// arrayItems are the items of an array.
func (m *Machine) arrayItems(v uint64) []uint64 {
	at := uint32(v & payloadMask)
	n, buf := m.u32(at+8), m.u32(at+16)
	items := make([]uint64, n)
	for i := range items {
		items[i], _ = m.mem.ReadUint64Le(buf + 8 + 8*uint32(i))
	}
	return items
}

// funcSignature is the type a function records of itself, as a cast
// descriptor: "" for one that records none.
func (m *Machine) funcSignature(v uint64) string {
	i := int(m.u32(uint32(v&payloadMask) + 8))
	if i < len(m.res.Funcs) {
		return m.res.Funcs[i].Signature
	}
	return ""
}

// valueTypeName names the type of a value, for messages, as the VM does.
func (m *Machine) valueTypeName(v uint64) string {
	switch {
	case isInt(v):
		return "Int"
	case isBool(v):
		return "Bool"
	case isNull(v):
		return "null"
	case isFloat(v):
		return "Float"
	}
	switch k, _ := m.heapKind(v); k {
	case tString:
		return "String"
	case tArray:
		return "array"
	case tFunc:
		return "function"
	case tObject:
		o, _ := m.objectOf(v)
		name := m.objTypeName(o)
		if name == "" {
			return "struct"
		}
		if strings.HasPrefix(name, codes.TuplePrefix) {
			return "tuple"
		}
		if shown := m.textAt(m.u32(o.shape + shapeShown)); shown != "" && !m.objVariant(o) {
			return shown
		}
		return name
	case tIndex:
		return "index"
	}
	return "unknown"
}

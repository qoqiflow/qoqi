package wasmrt

import (
	"fmt"
	"math"

	"github.com/qoqiflow/qoqi/internal/codes"
	"github.com/qoqiflow/qoqi/internal/natives"
	"github.com/qoqiflow/qoqi/internal/vm"
)

// Values between the program's memory and the heap of the VM the natives
// run on. The layouts are those of runtime/rt.h.

const (
	kindMask    = 0x7FFF000000000000
	kindHeap    = 0x7FF3000000000000
	payloadMask = 0x0000FFFFFFFFFFFF

	tString = 1
	tArray  = 2
	tObject = 3
	tFunc   = 4
	tIndex  = 8
	tRope   = 10
)

const maxDepth = 64

// Where a shape (rt.h) keeps the code of the type its values carry
const shapeOf = 40

// toVMOn copies a value of the program to the heap of a VM.
func (m *Machine) toVMOn(target *vm.VM, v uint64, depth int) (vm.Value, error) {
	if v&kindMask != kindHeap {
		return vm.Value(v), nil // a number, a boolean or null: the same bits
	}
	if depth > maxDepth {
		return vm.NewNull(), fmt.Errorf("a value nested too deep")
	}
	at := uint32(v & payloadMask)
	typ, _ := m.mem.ReadByte(at)
	switch typ {
	case tString, tRope:
		return target.MakeString(m.stringAt(v))
	case tArray:
		n, buf := m.u32(at+8), m.u32(at+16)
		items := make([]vm.Value, n)
		for i := uint32(0); i < n; i++ {
			item, _ := m.mem.ReadUint64Le(buf + 8 + 8*i)
			x, err := m.toVMOn(target, item, depth+1)
			if err != nil {
				return vm.NewNull(), err
			}
			items[i] = target.Pin(x)
		}
		return target.MakeArray(items)
	case tObject:
		shape, n, slots := m.u32(at+8), m.u32(at+12), m.u32(at+20)
		typeName := ""
		if t := m.u32(shape + 8); t != 0 {
			typeName = m.stringAt(kindHeap | uint64(t))
		}
		variant := m.u32(shape+12) != 0
		keysAt := m.u32(shape + 24)
		keys := make([]string, n)
		values := make([]vm.Value, n)
		for i := uint32(0); i < n; i++ {
			keys[i] = m.stringAt(kindHeap | uint64(m.u32(keysAt+4*i)))
			item, _ := m.mem.ReadUint64Le(slots + 8 + 8*i)
			x, err := m.toVMOn(target, item, depth+1)
			if err != nil {
				return vm.NewNull(), err
			}
			values[i] = target.Pin(x)
		}
		return target.MakeObject(typeName, variant, keys, values)
	case tFunc:
		return vm.NewNull(), fmt.Errorf("a function cannot be handed to the standard library yet")
	}
	return vm.NewNull(), errNoBridge
}

// fromVM copies a value of the VM into the program's memory. The
// collector is held off meanwhile (rt_inhibit): what is being made is in
// no frame yet.
func (m *Machine) fromVM(v vm.Value, depth int) uint64 {
	switch vm.BridgeKind(v) {
	case vm.BridgeNone:
		return uint64(v)
	case vm.BridgeText:
		return m.newString(vm.BridgeString(v))
	case vm.BridgeList:
		items := vm.BridgeArray(v)
		arr := m.rtCall("rt_new_array", uint64(len(items)))
		for _, item := range items {
			m.rtCall("rt_push", arr, m.fromVM(item, depth+1))
		}
		return arr
	case vm.BridgeStruct:
		typeName, variant, keys, values := vm.BridgeObject(v)
		kind := uint64(0)
		var name uint64 = nullBits
		if typeName != "" {
			kind = 1
			if variant {
				kind = 2
			}
			name = m.newString(typeName)
		}
		obj := m.rtCall("rt_new_object", kind, name, nullBits, nullBits, uint64(len(keys)))
		for i, key := range keys {
			m.rtCall("rt_init_field", obj, m.newString(key), m.fromVM(values[i], depth+1))
		}
		return obj
	}
	return nullBits
}

func (m *Machine) newString(s string) uint64 {
	at := uint32(m.rtCall("rt_scratch", uint64(len(s)+1)))
	m.mem.Write(at, []byte(s))
	return m.rtCall("rt_string", uint64(at), uint64(len(s)))
}

// ---- Values of Go, for the natives (internal/natives) ----

// toGo copies a value of the program out of its memory.
func (m *Machine) toGo(v uint64, depth int) (natives.Value, error) {
	switch {
	case v&kindMask == intBits:
		return unboxInt(v), nil
	case v&kindMask == 0x7FF1000000000000:
		return v == trueBits, nil
	case v == nullBits:
		return nil, nil
	case v&kindMask != kindHeap:
		return math.Float64frombits(v), nil
	}
	if depth > maxDepth {
		return nil, fmt.Errorf("a value nested too deep")
	}
	at := uint32(v & payloadMask)
	switch m.byteAt(at) {
	case tString, tRope:
		return m.stringAt(v), nil
	case tArray:
		n, buf := m.u32(at+8), m.u32(at+16)
		a := &natives.Array{Items: make([]natives.Value, n)}
		for i := uint32(0); i < n; i++ {
			item, _ := m.mem.ReadUint64Le(buf + 8 + 8*i)
			x, err := m.toGo(item, depth+1)
			if err != nil {
				return nil, err
			}
			a.Items[i] = x
		}
		return a, nil
	case tObject:
		shape, n, slots := m.u32(at+8), m.u32(at+12), m.u32(at+20)
		o := &natives.Object{Variant: m.u32(shape+12) != 0, Keys: make([]string, n), Values: make([]natives.Value, n)}
		if t := m.u32(shape + 8); t != 0 {
			o.Type = m.stringAt(kindHeap | uint64(t))
		}
		if of := m.u32(shape + shapeOf); of != 0 {
			o.Of = m.stringAt(kindHeap | uint64(of))
		}
		keysAt := m.u32(shape + 24)
		for i := uint32(0); i < n; i++ {
			o.Keys[i] = m.stringAt(kindHeap | uint64(m.u32(keysAt+4*i)))
			item, _ := m.mem.ReadUint64Le(slots + 8 + 8*i)
			x, err := m.toGo(item, depth+1)
			if err != nil {
				return nil, err
			}
			o.Values[i] = x
		}
		return o, nil
	case tFunc:
		i := m.u32(at + 8)
		f := &natives.Func{Name: m.stringAt(kindHeap | uint64(m.u32(at+16)))}
		if int(i) < len(m.res.Funcs) {
			f.Signature, f.Step = m.res.Funcs[i].Signature, m.res.Funcs[i].Step
		}
		return f, nil
	case tIndex:
		// A table of (key, position) pairs in a buffer, its first word;
		// an empty pair has 0 as key, a dropped one false
		table := m.u32(at + 8)
		n := (m.u32(table+4) - 8) / 16
		ix := &natives.Index{At: map[string]int32{}}
		for i := uint32(0); i < n; i++ {
			key, _ := m.mem.ReadUint64Le(table + 8 + 16*i)
			if key == 0 || key == falseBits {
				continue
			}
			pos, _ := m.mem.ReadUint64Le(table + 16 + 16*i)
			ix.At[m.stringAt(key)] = int32(unboxInt(pos))
		}
		return ix, nil
	}
	return nil, errNoBridge
}

// fromGo copies a value of Go into the program's memory, the collector
// held off (rt_inhibit) by the caller.
func (m *Machine) fromGo(v natives.Value) uint64 {
	switch v := v.(type) {
	case nil:
		return nullBits
	case bool:
		if v {
			return trueBits
		}
		return falseBits
	case int64:
		return boxInt(v)
	case float64:
		if math.IsNaN(v) {
			return 0x7FF0000000000001 // the NaN every NaN is, as the VM's
		}
		return math.Float64bits(v)
	case string:
		return m.newString(v)
	case *natives.Array:
		arr := m.rtCall("rt_new_array", uint64(len(v.Items)))
		for _, item := range v.Items {
			m.rtCall("rt_push", arr, m.fromGo(item))
		}
		return arr
	case *natives.Object:
		kind := uint64(0)
		var name uint64 = nullBits
		if v.Type != "" {
			kind = 1
			if v.Variant {
				kind = 2
			}
			name = m.newString(v.Type)
		}
		of, shown := uint64(nullBits), uint64(nullBits)
		if v.Of != "" && kind != 0 {
			of, shown = m.newString(v.Of), m.newString(codes.Written(v.Of))
		}
		obj := m.rtCall("rt_new_object", kind, name, of, shown, uint64(len(v.Keys)))
		for i, key := range v.Keys {
			m.rtCall("rt_init_field", obj, m.newString(key), m.fromGo(v.Values[i]))
		}
		return obj
	case *natives.Index:
		ix := m.rtCall("rt_dict_indexed", m.rtCall("rt_new_array", 0))
		for key, at := range v.At {
			m.rtCall("rt_dict_index_put", ix, m.newString(key), boxInt(int64(at)))
		}
		return ix
	}
	return nullBits // a function: the natives give none
}

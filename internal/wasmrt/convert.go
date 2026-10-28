package wasmrt

import (
	"fmt"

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
	tRope   = 10
)

const maxDepth = 64

func (m *Machine) toVM(v uint64, depth int) (vm.Value, error) { return m.toVMOn(m.natives, v, depth) }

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
		obj := m.rtCall("rt_new_object", kind, name, uint64(len(keys)))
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

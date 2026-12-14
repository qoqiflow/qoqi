package wasmrt

import (
	"fmt"
	"math"
	"strings"

	"github.com/qoqiflow/qoqi/internal/codes"
	"github.com/qoqiflow/qoqi/internal/natives"
)

// Values between the program's memory and Go. The layouts are those of
// runtime/rt.h.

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
		name := m.stringAt(kindHeap | uint64(m.u32(at+16)))
		// A function written in an expression has a name only for this
		// build (irgen/closure.go): never data, even with no captures
		f := &natives.Func{Name: name, Closure: m.u32(at+20) != 0 || isLambda(name)}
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

func isLambda(name string) bool {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		name = name[i+1:]
	}
	return strings.HasPrefix(name, "lambda_")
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
	case *natives.Func:
		// A named function kept as data: the function of that name, if
		// the program still has it with the same signature
		fn, err := m.funcNamed(v.Name)
		if err != nil {
			return nullBits
		}
		if i := m.funcIndex[v.Name]; v.Signature != "" && m.res.Funcs[i].Signature != v.Signature {
			return nullBits
		}
		return fn
	}
	return nullBits
}

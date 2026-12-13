package natives_test

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/qoqiflow/qoqi/internal/natives"
	"github.com/qoqiflow/qoqi/internal/vm"
)

// The natives here and the VM's give the same results and the same
// failures, for every native that is a function of its arguments: called
// with values of every kind, in every place.

// leftOut are those that are not: they reach the world, draw, or keep
// something between calls.
var leftOut = map[string]bool{
	"std.os.exit": true, "std.os.execute": true, "std.os.executeIn": true, "std.os.listenSignals": true,
	"std.os.nextSignal": true, "std.os.variables": true, "std.os.hostname": true,
	"std.io.readLine": true, "std.io.readBytes": true, "std.io.printError": true, "std.io.writeText": true,
	"std.io.appendText": true, "std.io.removeFile": true,
	"std.fs.makeFolder": true, "std.fs.removeTree": true, "std.fs.move": true, "std.fs.duplicate": true,
	"std.fs.newTempDir": true,
	"std.time.now":      true, "std.time.ticks": true, "std.task.clock": true,
	"std.random.seed": true, "std.random.below": true, "std.random.between": true, "std.random.float": true,
	"std.random.uuid": true, "std.random.token": true,
	"std.http.transfer": true, "std.http.openStream": true, "std.http.streamLine": true, "std.http.streamRest": true,
	"std.http.streamClose": true,
}

func pool() []natives.Value {
	return []natives.Value{
		nil, true, false, int64(0), int64(3), int64(-2), int64(1 << 40), 2.5, -0.0, math.NaN(), math.Inf(1), 1e300,
		"", "a", "abc", "héllo wörld", "  x y  ", "1,2,3", "12", "-7", "3.5e2", "aGVsbG8=", "%41b", "&lt;a&gt;",
		"[1, {\"a\": null}]", "a\nb\nc", "^a+$", "(a)(b)?", "x:y", ".", "/tmp/a.txt", "http://u@h:8/p?q=1#f",
		natives.Strings([]string{"a", "b"}), natives.Strings(nil), natives.Ints([]int64{104, 105}),
		&natives.Array{Items: []natives.Value{natives.Strings([]string{"x", "y,z"}), natives.Strings([]string{"1"})}},
		&natives.Array{Items: []natives.Value{int64(2000), int64(2), int64(30), int64(10), int64(4), int64(5), int64(6)}},
		&natives.Object{Type: "Point", Keys: []string{"x", "y"}, Values: []natives.Value{int64(1), "two"}},
	}
}

func toVM(t *testing.T, m *vm.VM, v natives.Value) vm.Value {
	switch v := v.(type) {
	case nil:
		return vm.NewNull()
	case bool:
		return vm.NewBool(v)
	case int64:
		return vm.NewInt(v)
	case float64:
		return vm.NewNumber(v)
	case string:
		s, err := m.MakeString(v)
		if err != nil {
			t.Fatal(err)
		}
		return m.Pin(s)
	case *natives.Array:
		items := make([]vm.Value, len(v.Items))
		for i, item := range v.Items {
			items[i] = toVM(t, m, item)
		}
		a, err := m.MakeArray(items)
		if err != nil {
			t.Fatal(err)
		}
		return m.Pin(a)
	case *natives.Object:
		values := make([]vm.Value, len(v.Values))
		for i, item := range v.Values {
			values[i] = toVM(t, m, item)
		}
		o, err := m.MakeObject(v.Type, v.Variant, v.Keys, values)
		if err != nil {
			t.Fatal(err)
		}
		return m.Pin(o)
	}
	t.Fatalf("no VM value for %#v", v)
	return vm.NewNull()
}

func fromVM(v vm.Value) natives.Value {
	switch vm.BridgeKind(v) {
	case vm.BridgeText:
		return vm.BridgeString(v)
	case vm.BridgeList:
		var items []natives.Value
		for _, item := range vm.BridgeArray(v) {
			items = append(items, fromVM(item))
		}
		return &natives.Array{Items: items}
	case vm.BridgeStruct:
		typ, variant, keys, values := vm.BridgeObject(v)
		o := &natives.Object{Type: typ, Variant: variant, Keys: keys}
		for _, item := range values {
			o.Values = append(o.Values, fromVM(item))
		}
		return o
	case vm.BridgeNone:
		switch {
		case v.IsNull():
			return nil
		case v.IsBool():
			return v.AsBool()
		case v.IsInt():
			return v.AsInt()
		case v.IsNumber():
			return v.AsNumber()
		}
	}
	return fmt.Sprintf("<%v>", uint64(v))
}

func show(v natives.Value) string {
	switch v := v.(type) {
	case *natives.Array:
		parts := make([]string, len(v.Items))
		for i, item := range v.Items {
			parts[i] = show(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *natives.Object:
		parts := make([]string, len(v.Keys))
		for i, k := range v.Keys {
			parts[i] = k + ": " + show(v.Values[i])
		}
		return v.Type + "{" + strings.Join(parts, ", ") + "}"
	case float64:
		if math.IsNaN(v) {
			return "NaN"
		}
	}
	return fmt.Sprintf("%#v", v)
}

func TestTheNativesAsTheVM(t *testing.T) {
	m := vm.NewVM()
	c := natives.NewContext()
	values := pool()
	calls, differ, results := 0, 0, 0
	for _, name := range natives.Names() {
		if leftOut[name] || !m.HasNative(name) || strings.HasPrefix(name, "std.flow.") {
			continue
		}
		arity := -1
		for _, n := range []int{0, 1, 2, 3, 4, 5, 7} {
			if _, err := natives.Call(c, name, make([]natives.Value, n)); err == nil || !strings.HasPrefix(err.Error(), "expects ") {
				arity = n
				break
			}
		}
		if arity < 0 {
			t.Errorf("%s: no arity found", name)
			continue
		}
		var tuples [][]natives.Value
		switch {
		case arity == 0:
			tuples = [][]natives.Value{{}}
		case arity <= 2:
			var gen func(prefix []natives.Value)
			gen = func(prefix []natives.Value) {
				if len(prefix) == arity {
					tuples = append(tuples, append([]natives.Value(nil), prefix...))
					return
				}
				for _, v := range values {
					gen(append(prefix, v))
				}
			}
			gen(nil)
		default:
			// One place at a time takes every value, the others a few
			for place := 0; place < arity; place++ {
				for _, v := range values {
					for _, rest := range []natives.Value{"abc", int64(2), natives.Strings([]string{"a"})} {
						tuple := make([]natives.Value, arity)
						for i := range tuple {
							tuple[i] = rest
						}
						tuple[place] = v
						tuples = append(tuples, tuple)
					}
				}
			}
		}
		for _, tuple := range tuples {
			vmArgs := make([]vm.Value, len(tuple))
			for i, v := range tuple {
				vmArgs[i] = toVM(t, m, v)
			}
			want, wantErr := m.CallNative(name, vmArgs)
			got, gotErr := natives.Call(c, name, tuple)
			calls++
			if wantErr == nil && want != vm.NewNull() {
				results++
			}
			w, g := show(fromVM(want)), show(got)
			var we, ge string
			if wantErr != nil {
				_, we = vm.FailureKind(wantErr)
				we = strings.TrimPrefix(we, name+": ")
			}
			if gotErr != nil {
				ge = gotErr.Error()
			}
			if w != g || we != ge {
				differ++
				if differ <= 40 {
					args := make([]string, len(tuple))
					for i, v := range tuple {
						args[i] = show(v)
					}
					t.Errorf("%s(%s):\n  VM:      %s %q\n  natives: %s %q", name, strings.Join(args, ", "), w, we, g, ge)
				}
			}
			if !reflect.DeepEqual(we == "", ge == "") {
				continue
			}
			m.Release()
		}
	}
	t.Logf("%d calls, %d with a result, %d differ", calls, results, differ)
	if results < calls/10 {
		t.Errorf("too few results to compare")
	}
}

package vm

import (
	"encoding/json"
	"fmt"
	"unsafe"
)

// What another runtime needs of this one to call the natives of the
// standard library: the WebAssembly backend (internal/wasmrt) makes the
// arguments of a native in the heap of a VM of its own, calls it, and
// copies the result back into its memory. Nothing of the program runs on
// that VM.

// CallNative calls a native function, or a builtin, of the standard
// library, with the failure said as the VM would say it.
func (vm *VM) CallNative(name string, args []Value) (Value, error) {
	fn, err := vm.externObject(name)
	if err != nil {
		return NewNull(), err
	}
	return vm.callExtern((*ExternFunctionObj)(unsafe.Pointer(header(fn))), args)
}

// HasNative says whether the VM has a function of that name for programs.
func (vm *VM) HasNative(name string) bool {
	_, ok := vm.externFuncs[name]
	return ok
}

// MakeString makes a text.
func (vm *VM) MakeString(s string) (Value, error) { return vm.newString(s) }

// MakeArray makes an array of the values.
func (vm *VM) MakeArray(items []Value) (Value, error) { return vm.newArrayOf(items) }

// MakeObject makes a value of a struct (or of the variant of an enum, or a
// plain object when typeName is empty) with the fields in order.
func (vm *VM) MakeObject(typeName string, variant bool, keys []string, values []Value) (Value, error) {
	shape := vm.heap.rootShape
	if typeName != "" {
		shape = vm.heap.RootShape(typeName, variant)
	}
	obj, _, err := vm.heap.AllocObjectOf(shape, len(keys))
	if err != nil {
		return NewNull(), err
	}
	for i, key := range keys {
		obj.Set(key, values[i])
	}
	return valueOf(&obj.header), nil
}

// Kinds of heap values, for a runtime that copies them.
const (
	BridgeNone = iota
	BridgeText
	BridgeList
	BridgeStruct
	BridgeFunction
	BridgeOther
)

// BridgeKind says what a heap value is.
func BridgeKind(v Value) int {
	t, ok := heapType(v)
	if !ok {
		return BridgeNone
	}
	switch t {
	case ObjTypeString:
		return BridgeText
	case ObjTypeArray:
		return BridgeList
	case ObjTypeObject:
		return BridgeStruct
	case ObjTypeFunction, ObjTypeExternFunction:
		return BridgeFunction
	}
	return BridgeOther
}

// BridgeString is the text of a text value.
func BridgeString(v Value) string {
	s, _ := stringValue(v)
	return s
}

// BridgeArray is the elements of an array value.
func BridgeArray(v Value) []Value {
	return (*ArrayObj)(unsafe.Pointer(header(v))).elements
}

// BridgeObject is the type and fields of an object value, in order.
func BridgeObject(v Value) (typeName string, variant bool, keys []string, values []Value) {
	obj := (*ObjectObj)(unsafe.Pointer(header(v)))
	return obj.shape.typeName, obj.shape.variant, obj.shape.keys, obj.slots
}

// KindOf is the kind of a failure of this message, as the VM sorts them.
func KindOf(message string) ErrorKind { return kindOf(message) }

// AtTheCall makes a failure raised inside the standard library one of the
// program's call into it, as the VM says its own.
func (e *RuntimeError) AtTheCall() { e.atTheCall() }

// Leaving says whether an error a native returned is the program asking
// to end, rather than a failure.
func Leaving(err error) bool { return leaving(err) }

// FailureKind of an error a native returned: the kind of the failure.
func FailureKind(err error) (ErrorKind, string) {
	if failure, ok := err.(*RuntimeError); ok {
		return failure.Kind, failure.Message
	}
	return KindOf(err.Error()), err.Error()
}

// Collect frees the heap of a VM that runs nothing: what natives made
// for the other runtime, once it has copied them.
func (vm *VM) Collect() { vm.CollectGarbage() }

// String is fmt's view of an error kind.
func (k ErrorKind) GoString() string { return fmt.Sprintf("vm.%s", string(k)) }

// Release lets go of what was pinned, and collects if it is time.
func (vm *VM) Release() {
	vm.pinned = vm.pinned[:0]
	if vm.heap.ShouldCollect() {
		vm.CollectGarbage()
	}
}

// SetStepContext says which step the natives run for, as a task of the
// VM that runs one has it: std.flow.key and attempt, and what a step of a
// queue is given (given, nil but for one). A key "" is none.
func (vm *VM) SetStepContext(key string, attempt int, given [][]byte) {
	vm.stepKey, vm.stepTry, vm.stepGiven = key, attempt, given
}

// GivenOf is what a step is given, as data, for SetStepContext: nil for
// an argument that is not.
func GivenOf(args []Value) [][]byte {
	given := make([][]byte, len(args))
	for i, a := range args {
		if data, err := dataOfValue(a); err == nil {
			given[i] = data
		}
	}
	return given
}

func dataOfValue(v Value) ([]byte, error) {
	out, err := dataOf(v, map[*ObjHeader]bool{})
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

// SetBlocking has what a native waits for (a request, a row, a line) be
// waited for by hook rather than by the VM's scheduler: the WebAssembly
// backend lets its own tasks go on meanwhile. wait must run without the
// natives touching the VM, as blocking says; hook returns once they may
// again, or with why they may not.
func (vm *VM) SetBlocking(hook func(wait func()) error) { vm.blockingHook = hook }

package wasmrt

import (
	"fmt"
	"io"
	"os"

	"github.com/qoqiflow/qoqi/internal/core"
	"github.com/qoqiflow/qoqi/internal/natives"
	"github.com/qoqiflow/qoqi/internal/program"
	"github.com/qoqiflow/qoqi/internal/wasmgen"
)

// Natives another package gives the machine (the trials of flow.test,
// package flowtest): such a native runs on a goroutine of its own, its
// task waiting, as one that waits for the world does (hooks.go), and may
// call function values of the program back, each in a task of its own.

// Extension is a native another package gives the machine.
type Extension func(h *Host, args []natives.Value) (natives.Value, error)

var extensions = map[string]Extension{}

// Extend gives every machine the native name: it is called by the
// program as a native of the standard library is. Call it from an init,
// before a program is compiled (wasmgen asks Waits which natives wait).
func Extend(name string, fn Extension) {
	extensions[name] = fn
	waitingNatives[name] = true
}

// Host is what an extension has at hand: the machine that called it, and
// the arguments it was called with as they are in the program's memory.
// What it holds of them (Hold) serves later calls of extensions too.
type Host struct {
	m    *Machine
	args []uint64
}

// Machine is the machine the extension runs for: a key for what it keeps
// for it.
func (h *Host) Machine() *Machine { return h.m }

// Program is the program the machine runs, if it was given (Config).
func (h *Host) Program() *program.Program { return h.m.cfg.Program }

// Output is where the program prints.
func (h *Host) Output() io.Writer {
	if h.m.cfg.Out == nil {
		return os.Stdout
	}
	return h.m.cfg.Out
}

// Held is a function value of the program the host holds on to: the
// program's collector keeps it, for as long as the machine lives.
type Held struct {
	v    uint64
	Name string // the function it is
	Step bool   // a step
}

// Hold holds the function value of the i-th argument; ok is false when
// it is not one.
func (h *Host) Hold(i int) (Held, bool) {
	if i >= len(h.args) {
		return Held{}, false
	}
	v := h.args[i]
	if v&kindMask != kindHeap || h.m.byteAt(uint32(v&payloadMask)) != tFunc {
		return Held{}, false
	}
	at := uint32(v & payloadMask)
	held := Held{v: v, Name: h.m.stringAt(kindHeap | uint64(h.m.u32(at+16)))}
	if fi := int(h.m.u32(at + 8)); fi < len(h.m.res.Funcs) {
		held.Name, held.Step = h.m.res.Funcs[fi].Name, h.m.res.Funcs[fi].Step
	}
	h.m.rtCall("rt_pin", v)
	return held, true
}

// FunctionName is the function of the program the i-th argument is,
// given by itself, as in trial.replace(charge, ...).
func (h *Host) FunctionName(i int) (string, bool) {
	if i >= len(h.args) {
		return "", false
	}
	v := h.args[i]
	if v&kindMask != kindHeap || h.m.byteAt(uint32(v&payloadMask)) != tFunc {
		return "", false
	}
	fi := int(h.m.u32(uint32(v&payloadMask) + 8))
	if fi >= len(h.m.res.Funcs) || h.m.res.Funcs[fi].Helper {
		return "", false
	}
	return h.m.res.Funcs[fi].Name, true
}

// Call calls a function value the host holds with arguments given as
// data, in a task of its own, and gives what it returned as data, and
// what it noted with flow.undo. It is called from an extension, any one
// of the machine's, whose task waits meanwhile.
func (h *Host) Call(f Held, args [][]byte) ([]byte, []core.Undo, error) {
	m := h.m
	if len(args) > wasmgen.MaxHostCall {
		return nil, nil, fmt.Errorf("%s takes %d arguments, more than a host calls a function with", f.Name, len(args))
	}
	s := m.sched
	params := []uint64{nullBits, f.v}
	m.rtCall("rt_inhibit", 1)
	roots := m.rtCall("rt_new_array", uint64(1+len(args)))
	m.rtCall("rt_push", roots, f.v)
	for _, data := range args {
		x, err := natives.ValueOfData(data)
		if err != nil {
			m.rtCall("rt_inhibit", 0)
			return nil, nil, err
		}
		v := m.fromGo(x)
		m.rtCall("rt_push", roots, v)
		params = append(params, v)
	}
	m.rtCall("rt_inhibit", 0)

	var result []byte
	var undos []core.Undo
	var failure error
	waiter := s.running
	if waiter == nil || waiter.hook == nil {
		return nil, nil, fmt.Errorf("%s is called back from a native that extends the machine", f.Name)
	}
	slot := s.slot()
	s.lastID++
	m.rtCall("rt_task_new", uint64(slot), roots)
	t := &task{
		id: s.lastID, slot: slot, status: taskReady, entry: wasmgen.HelperCall(len(args)), params: params,
		name: fmt.Sprintf("%s/%s", waiter.name, f.Name),
		then: func(v uint64, err error) {
			undos = m.TakeUndos("")
			if err != nil {
				failure = err
			} else if x, err := m.toGo(v, 0); err != nil {
				failure = fmt.Errorf("what %s returned: %v", f.Name, err)
			} else if result, err = natives.DataOf(x); err != nil {
				failure = fmt.Errorf("what %s returned is data: %v", f.Name, err)
			}
			m.woken(s, waiter)
		},
	}
	m.TakeUndos("")
	s.tasks[t.id] = t
	s.others++
	s.ready = append(s.ready, t)
	if err := m.hookPark(taskWorld, 0); err != nil {
		return nil, nil, err
	}
	return result, undos, failure
}

// extension calls a native another package gave, on a goroutine of its
// own.
func (m *Machine) extension(name string, fn Extension) func(args []uint64) uint64 {
	return func(args []uint64) uint64 {
		t := m.sched.running
		var vals []natives.Value
		if t.hook == nil {
			var ok bool
			if vals, ok = m.nativeArgs(name, args); !ok {
				return 0
			}
			m.stepContext(t)
		}
		h := &Host{m: m, args: args}
		ev := m.runHook(t, func() hookEvent {
			result, err := fn(h, vals)
			return hookEvent{native: result, err: err}
		})
		if ev.park {
			return m.parked(t, ev, name)
		}
		return m.nativeResult(name, ev.native, ev.err)
	}
}

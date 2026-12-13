package wasmrt

import (
	"fmt"
	"math"
	"sync/atomic"
	"unsafe"

	"github.com/qoqiflow/qoqi/internal/core"
)

// The guards of a machine (wasmgen/guard.go, runtime/rt.h): how deep its
// calls may nest, how long it may run, which natives it may call, and its
// interruption.

// Fixed places in memory the guards read.
const (
	addrDepth      = 24
	addrDepthLimit = 28
	addrFuel       = 32
	addrStop       = 40

	reasonStop = 3

	kindInterrupted = 11
	kindBudget      = 12
)

// DefaultMaxDepth is how deep calls may nest by default, as on the VM.
const DefaultMaxDepth = core.DefaultMaxCallDepth

// setGuards gives the program its limits: as it starts, and once thawed,
// the memory of the frozen program written over them.
func (m *Machine) setGuards() {
	depth := m.cfg.MaxDepth
	if depth <= 0 {
		depth = DefaultMaxDepth
	}
	m.fuelLeft = math.MaxInt64
	if m.cfg.Steps > 0 && m.cfg.Steps < math.MaxInt64 {
		m.fuelLeft = int64(m.cfg.Steps)
	}
	m.setU32(addrDepth, 0)
	m.setU32(addrDepthLimit, uint32(depth))
	m.mem.WriteUint64Le(addrFuel, uint64(m.refuel()))
	m.setU32(addrStop, 0)
	if m.stopped.Load() {
		m.stopFuel()
	}
}

// fuelSlice is how many steps the program takes before it asks for more
// fuel (refuel): often enough that a garbage collection, which waits for
// the program's goroutine to come back into Go, never waits long; seldom
// enough that it costs nothing.
const fuelSlice = 1 << 18

// refuel is the next slice of fuel of the program, 0 once it is
// interrupted or has used up its steps.
func (m *Machine) refuel() int64 {
	if m.stopped.Load() || m.fuelLeft <= 0 {
		return 0
	}
	take := min(m.fuelLeft, fuelSlice)
	m.fuelLeft -= take
	return take
}

// Interrupt stops the program: where it runs, at its next call or turn of
// a loop; where it waits, at once. Nothing it does catches that. It may be
// called from any goroutine.
func (m *Machine) Interrupt() {
	if m.stopped.Swap(true) {
		return
	}
	close(m.stop)
	m.stopFuel()
}

// stopFuel empties the fuel of the program, STOP said: what the generated
// code reads, written as one word while the program may run.
func (m *Machine) stopFuel() {
	mem, ok := m.mem.Read(addrStop, 4)
	if !ok {
		return
	}
	atomic.StoreUint32((*uint32)(unsafe.Pointer(&mem[0])), 1)
	fuel, ok := m.mem.Read(addrFuel, 8)
	if !ok {
		return
	}
	atomic.StoreInt64((*int64)(unsafe.Pointer(&fuel[0])), -1)
}

// interrupted is the failure of a program interrupted while it waited:
// where its main task waits.
func (m *Machine) interrupted(s *scheduler) error {
	e := &core.RuntimeError{Kind: core.KindInterrupted, Message: "interrupted"}
	if s != nil && s.main != nil {
		e.Stack = m.frames(s.main.stack, true)
	}
	return e
}

// stopKind is the failure the guards stopped the program with.
func (m *Machine) stopMessage(kind uint64, msg string) (core.ErrorKind, string) {
	switch kind {
	case kindInterrupted:
		return core.KindInterrupted, "interrupted"
	case kindBudget:
		return core.KindBudget, fmt.Sprintf("the program ran for more than the %d steps it may", m.cfg.Steps)
	}
	return "", msg
}

// permitted says whether the machine may call a native.
func (m *Machine) permitted(name string) bool {
	return m.cfg.Permit == nil || m.cfg.Permit(name)
}

// traceOf is the places a failure went through, innermost first, of the
// failure (rt_fail) or of the one attempt took (rt_prot): a place the
// runtime counted as repeated in a row, a recursion, given that often.
func (m *Machine) traceOf(of string) []int {
	n := uint32(m.rtCall(of + "_ntrace"))
	var trace []int
	for i := range n {
		at := int(m.rtCall(of+"_trace", uint64(i)))
		reps := int(m.rtCall(of+"_reps", uint64(i)))
		for range 1 + min(reps, 1<<20) {
			trace = append(trace, at)
		}
	}
	return trace
}

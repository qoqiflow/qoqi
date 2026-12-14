package wasmrt

import (
	"math"
	"path/filepath"
	"strconv"
	"strings"
)

// snapshot supplies the parts of std.runtime.context only the machine
// knows. Keep the order in sync with runtime.qi. As with result.callers,
// the library builds the public values. No store access or clock reads.
func (m *Machine) snapshot(_ []uint64) uint64 {
	var parts [12]string
	t := m.sched.running
	parts[0] = t.name
	if t.parent != nil {
		parts[1] = strconv.FormatInt(*t.parent, 10)
	}
	if file := m.natives.Program; file != "" {
		parts[2] = strings.TrimSuffix(filepath.Base(file), ".qi")
	}
	if p := m.cfg.Program; p != nil {
		parts[3] = p.Fingerprint()
	}
	if t.ctx != nil {
		parts[4] = t.ctx.fn
	}
	if f := m.cfg.Flow; f != nil {
		parts[2] = f.Program
		parts[5], parts[6], parts[7] = f.Name, f.ID, f.Version
		parts[8], parts[9] = f.Stage, strconv.Itoa(f.Pass)
		parts[10], parts[11] = f.Parent, f.Cancellation
	}
	return m.stringArray(parts[:])
}

// publishTrace routes a record to the same observer as step attempts.
// The program cannot choose the instance or the step key.
func (m *Machine) publishTrace(args []uint64) uint64 {
	f := m.cfg.Flow
	if f == nil || f.Publish == nil {
		return falseBits
	}
	key := ""
	if step := m.sched.running.ctx; step != nil {
		key = step.key
	}
	if f.Publish(m.stringAt(args[0]), key) {
		return trueBits
	}
	return falseBits
}

// traceTotal answers std.trace.totalSince: what the instances of the program
// traced of a measure since a time. Outside a flow nothing was.
func (m *Machine) traceTotal(args []uint64) uint64 {
	f := m.cfg.Flow
	if f == nil || f.Total == nil {
		return math.Float64bits(0)
	}
	return math.Float64bits(f.Total(m.stringAt(args[0]), unboxInt(args[1])))
}

package wasmrt

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/qoqiflow/qoqi/internal/core"
	"github.com/qoqiflow/qoqi/internal/wasmgen"
)

// Tasks: one runs at a time, until it
// has to wait; then the next that can go on does. Here a task waits by
// unwinding (R_YIELD): its frames are put aside in the runtime, and taken
// back to rewind it when its turn comes. The order tasks get the turn in
// is the VM's, so that programs say the same things in the same order.

type taskStatus int

const (
	taskRunning taskStatus = iota
	taskReady
	taskWaiting // for another task: to end, or to resume it
	taskOutside // for the clock (suspendFor)
	taskWorld   // for the world: a native that waits runs meanwhile (hooks.go)
	taskEnded
)

type task struct {
	parent  *int64 // spawning task, when started by std.task
	id      int64
	slot    uint32
	status  taskStatus
	entry   string
	params  []uint64
	started bool // it has unwound once: its frames are in the runtime

	// Rewound to go on from where it waited: the native it waited in
	// returns resumeVal
	resumed   bool
	resumeVal uint64

	until   int64 // when the clock wakes it (suspendFor): ms since 1970, 0 for never
	waiters []*task
	failure *core.RuntimeError
	stack   []int // where it waits, innermost first

	name     string // "0", "0/task#2", "step <key>": what the keys of steps hold
	children int    // the tasks it started, for their names
	hook     *hookRun
	step     *stepRun                       // a step run for the runtime of flows
	then     func(result uint64, err error) // a call of the host's (Host.Call): what came of it
	ctx      *stepCtx                       // the step it runs, or one of its tasks
	answer   core.Value                     // what $step_answer gives
	skip     bool                           // taken up at a stage: the call that passes it is not the hook's
	waiting  string                         // the native it waits in, while it does: "suspendFor", "step"
	real     bool                           // it waits for the time of the world, not the program's clock
	behind   bool                           // it waits for the world in the background
}

type scheduler struct {
	tasks    map[int64]*task
	ready    []*task
	outside  []*task
	running  *task
	main     *task
	lastID   int64
	others   int // tasks that have not ended, main left out
	slots    []uint32
	nextSlot uint32
	lastPark *task
	mainDone bool
	result   uint64 // what main returned
	world    int    // tasks waiting for the world
	waiting  int    // of them, those waiting in the background (a signal)
}

// over says whether the program is over: main has returned, and every
// other task has ended, or waits in the background.
func (s *scheduler) over() bool { return s.mainDone && s.others == s.waiting }

type sliceEnd int

const (
	sliceEnded sliceEnd = iota
	sliceParked
	sliceFailed
	sliceLeft // the program ends: std.os.exit, or a fault of its own
)

// schedule runs main, and the tasks it starts, to the end of the program.
func (m *Machine) schedule(entry string, args []uint64) (core.Value, error) {
	m.newScheduler(entry, args)
	return m.loop()
}

// newScheduler is one whose only task, main, runs entry.
func (m *Machine) newScheduler(entry string, args []uint64) *scheduler {
	s := &scheduler{tasks: map[int64]*task{}, nextSlot: 1}
	main := &task{id: 0, slot: 0, status: taskReady, entry: entry, params: append([]uint64{nullBits}, args...), name: "0"}
	m.rtCall("rt_task_new", 0, nullBits)
	s.main = main
	s.tasks[0] = main
	s.ready = []*task{main}
	m.sched = s
	return s
}

// loop passes the turn around until the program ends, or is frozen.
func (m *Machine) loop() (core.Value, error) {
	s := m.sched
	for {
		t, err := m.next(s)
		if err != nil {
			return core.NewNull(), err
		}
		if t == nil {
			if s.over() {
				return m.finish(s, s.result)
			}
			return core.NewNull(), m.deadlock(s)
		}
		if t.step != nil && t.step.call.elsewhere != nil {
			s.running = t
			v, err := m.runElsewhere(t)
			fatal := t.step.done(v, err)
			m.ended(s, t, nil)
			if fatal != nil {
				return core.NewNull(), fatal
			}
			if s.over() {
				return m.finish(s, s.result)
			}
			continue
		}
		end, value, err := m.slice(s, t)
		if t.then != nil && end != sliceParked {
			// A call of the host's: what came of it is the host's
			switch end {
			case sliceEnded:
				t.then(value, nil)
			case sliceFailed:
				t.then(0, err)
			default:
				return core.NewNull(), err
			}
			m.ended(s, t, nil)
			if s.over() {
				return m.finish(s, s.result)
			}
			continue
		}
		if t.step != nil && end != sliceParked {
			// A step run for the runtime of flows: what came of it is the
			// runtime's, not a failure of the program's
			switch {
			case end == sliceEnded:
			case end == sliceFailed:
				value = 0
			case m.exit != nil:
				err, m.exit = m.exit, nil
			default:
				return core.NewNull(), err
			}
			if err := m.stepEnded(s, t, value, err); err != nil {
				return core.NewNull(), err
			}
			if s.over() {
				return m.finish(s, s.result)
			}
			continue
		}
		switch end {
		case sliceParked:
			s.lastPark = t
		case sliceEnded:
			if t == s.main {
				s.mainDone = true
				s.result = value
				t.status = taskEnded
				continue
			}
			m.ended(s, t, nil)
		case sliceFailed:
			if t == s.main {
				return core.NewNull(), err
			}
			failure, _ := err.(*core.RuntimeError)
			if failure != nil {
				failure.Stack = withoutStart(failure.Stack)
			}
			m.ended(s, t, failure)
		case sliceLeft:
			return core.NewNull(), err
		}
		if s.over() {
			return m.finish(s, s.result)
		}
	}
}

// next is the task whose turn it is. When none can go on, the OnIdle
// hook is asked first, if there is one (which may freeze the program);
// otherwise the clock is waited for, if a task waits for it.
func (m *Machine) next(s *scheduler) (*task, error) {
	for {
		if m.stopped.Load() {
			return nil, m.interrupted(s)
		}
		m.drainWakes(s, false)
		m.wakeDue(s)
		if len(s.ready) > 0 {
			t := s.ready[0]
			s.ready = s.ready[1:]
			return t, nil
		}
		if s.over() {
			return nil, nil
		}

		if m.cfg.OnIdle != nil {
			// The program is not idle while a native waits for the world,
			// or a step for the time to pass: the VM's steps sleep for real
			if real := m.earliest(s, true); s.world > 0 || real >= 0 {
				m.waitFor(s, real)
				continue
			}
			if s.over() {
				return nil, nil
			}
			if err := m.cfg.OnIdle(m); err != nil {
				return nil, err
			}
			m.wakeDue(s) // the hook may have waited for the clock
			if len(s.ready) > 0 || s.world > 0 || m.earliest(s, true) >= 0 {
				continue
			}
			return nil, nil
		}
		next := m.earliest(s, false)
		if s.world == 0 && next < 0 {
			return nil, nil
		}
		m.waitFor(s, next)
	}
}

// earliest is the moment, in milliseconds since 1970, the first task that
// waits for the clock waits until: of those of steps, which wait for real,
// or of any. -1 when none waits.
func (m *Machine) earliest(s *scheduler, real bool) int64 {
	next := int64(-1)
	for _, t := range s.outside {
		if (!real || t.real) && t.hook == nil && (next < 0 || t.until < next) {
			next = t.until
		}
	}
	return next
}

// waitFor waits until a moment, or for the world, whichever comes first.
func (m *Machine) waitFor(s *scheduler, until int64) {
	if until < 0 {
		m.drainWakes(s, true)
		return
	}
	wait := until - time.Now().UnixMilli()
	if m.clock != nil && !m.anyReal(s) {
		wait = until - m.now()
	}
	if wait <= 0 {
		return
	}
	timer := time.NewTimer(time.Duration(wait) * time.Millisecond)
	defer timer.Stop()
	if s.world == 0 {
		select {
		case <-timer.C:
		case <-m.stop:
		}
		return
	}
	select {
	case w := <-m.wakes:
		m.woken(s, w)
	case <-timer.C:
	case <-m.stop:
	}
}

func (m *Machine) anyReal(s *scheduler) bool {
	for _, t := range s.outside {
		if t.real {
			return true
		}
	}
	return false
}

// wakeDue makes ready the tasks the clock has come for, earliest first.
func (m *Machine) wakeDue(s *scheduler) {
	now, real := m.now(), time.Now().UnixMilli()
	sort.SliceStable(s.outside, func(i, j int) bool { return s.outside[i].until < s.outside[j].until })
	left := s.outside[:0]
	for _, t := range s.outside {
		due := t.until <= now
		if t.real {
			due = t.until <= real
		}
		if !due {
			left = append(left, t)
			continue
		}
		t.status = taskReady
		t.resumed, t.resumeVal = true, falseBits
		s.ready = append(s.ready, t)
	}
	s.outside = left
}

// NextWake is, from the OnIdle hook, the earliest moment a task waits for
// the clock until, in milliseconds since 1970: -1 if none does. The tasks
// of steps are left out.
func (m *Machine) NextWake() int64 {
	next := int64(-1)
	for _, t := range m.sched.outside {
		if t.ctx == nil && (next < 0 || t.until < next) {
			next = t.until
		}
	}
	return next
}

// slice runs a task until it waits, ends or fails.
func (m *Machine) slice(s *scheduler, t *task) (sliceEnd, uint64, error) {
	fn := m.entry(t.entry)
	if fn == nil {
		return sliceLeft, 0, fmt.Errorf("the program has no function %s", t.entry)
	}
	params := t.params
	if t.started {
		m.rtCall("rt_task_load", uint64(t.slot))
		m.setU32(addrMode, modeRewind)
		params = make([]uint64, len(t.params))
	}
	s.running = t
	t.status = taskRunning
	t.waiting = ""
	for {
		results, err := fn.Call(m.ctx, params...)
		if err != nil {
			return sliceLeft, 0, m.trap(err)
		}
		if m.u32(addrMode) == modeRun {
			return sliceEnded, results[0], nil
		}
		switch m.u32(addrReason) {
		case reasonGC:
			m.rtCall("rt_collect")
			if m.rtCall("rt_after_collect", 0) == 0 {
				m.rtCall("rt_frames_reset")
				return sliceFailed, 0, m.failure()
			}
			m.setU32(addrMode, modeRewind)
		case reasonTrace:
			m.callers = m.trace()
			m.setU32(addrMode, modeRewind)
		case reasonYield:
			t.stack = m.trace()
			m.rtCall("rt_task_save", uint64(t.slot))
			m.setU32(addrMode, modeRun)
			m.setU32(addrReason, 0)
			t.started = true
			return sliceParked, 0, nil
		case reasonThrow:
			return sliceFailed, 0, m.failure()
		case reasonStop:
			// Out of fuel, or interrupted: the program stops
			m.rtCall("rt_frames_reset")
			return sliceLeft, 0, m.failure()
		case reasonExit:
			// Unwound to its end: a step's task, whose end is the
			// runtime's, leaves the others to go on
			m.rtCall("rt_frames_reset")
			m.setU32(addrMode, modeRun)
			m.setU32(addrReason, 0)
			if m.exit != nil {
				return sliceLeft, 0, m.exit
			}
			return sliceLeft, 0, fmt.Errorf("the program ended")
		default:
			return sliceLeft, 0, &core.RuntimeError{Kind: core.KindInternal, Message: fmt.Sprintf("the program unwound for reason %d, which this host does not handle", m.u32(addrReason))}
		}
	}
}

// trace is the places the functions noted on their way out.
func (m *Machine) trace() []int {
	return m.traceOf("rt_fail")
}

// ended is a task that has ended, how it failed if it did.
func (m *Machine) ended(s *scheduler, t *task, failure *core.RuntimeError) {
	t.status = taskEnded
	t.failure = failure
	s.others--
	m.rtCall("rt_task_free", uint64(t.slot))
	s.slots = append(s.slots, t.slot)
	for _, w := range t.waiters {
		m.wakeUp(s, w)
	}
	t.waiters = nil
	if failure == nil {
		delete(s.tasks, t.id)
	}
}

// finish is how the program went once main and every task have ended: a
// task that failed with nobody to take its failure fails the program.
func (m *Machine) finish(s *scheduler, result uint64) (core.Value, error) {
	var lost *task
	for _, t := range s.tasks {
		if t.failure != nil && (lost == nil || t.id < lost.id) {
			lost = t
		}
	}
	if lost != nil {
		return core.NewNull(), lost.failure
	}
	return m.Out(result)
}

func (m *Machine) wakeUp(s *scheduler, t *task) {
	switch t.status {
	case taskWaiting:
		t.status = taskReady
		t.resumed, t.resumeVal = true, nullBits
		s.ready = append(s.ready, t)
	case taskOutside:
		for i, o := range s.outside {
			if o == t {
				s.outside = append(s.outside[:i], s.outside[i+1:]...)
				break
			}
		}
		t.status = taskReady
		t.resumed, t.resumeVal = true, trueBits
		s.ready = append(s.ready, t)
	}
}

// deadlock says that every task waits for another.
func (m *Machine) deadlock(s *scheduler) error {
	var waiting []*task
	for _, t := range s.tasks {
		if t.status == taskWaiting {
			waiting = append(waiting, t)
		}
	}
	sort.Slice(waiting, func(i, j int) bool { return waiting[i].id < waiting[j].id })
	if len(waiting) == 0 {
		return &core.RuntimeError{Kind: core.KindDeadlock, Message: "deadlock: the task waits for something no other task is left to do"}
	}
	at := s.lastPark
	if at == nil || at.status != taskWaiting {
		at = waiting[0]
	}
	message := "deadlock: the task waits for something no other task is left to do"
	if len(waiting) > 1 {
		message = fmt.Sprintf("deadlock: %d tasks wait for each other, and none can go on", len(waiting))
	}
	stack := withoutStart(m.frames(at.stack, false))
	for len(stack) > 1 && strings.HasPrefix(stack[0].File, "<std>/") {
		stack = stack[1:]
	}
	return &core.RuntimeError{Kind: core.KindDeadlock, Message: message, Stack: stack}
}

// withoutStart leaves out the library starting a task (std.task.start).
func withoutStart(stack []core.StackFrame) []core.StackFrame {
	for len(stack) > 1 && stack[len(stack)-1].File == "<std>/task.qi" {
		stack = stack[:len(stack)-1]
	}
	return stack
}

const (
	trueBits  = 0x7FF1000000000001
	falseBits = 0x7FF1000000000000
	intBits   = 0x7FF2000000000000
)

func boxInt(n int64) uint64 { return intBits | uint64(n)&payloadMask }
func unboxInt(v uint64) int64 {
	return int64(v<<16) >> 16
}

// park gives the turn: the task unwinds, and is rewound when it may go on.
func (m *Machine) park(waiting string) uint64 {
	m.sched.running.waiting = waiting
	m.rtCall("rt_yield")
	return 0
}

// taskNative is what a native of std.task does, or nil for one the VM
// does as well as anyone (clock).
func (m *Machine) taskNative(name string) func(args []uint64) uint64 {
	switch name {
	case "std.task.spawn":
		return func(args []uint64) uint64 {
			s := m.sched
			fn := args[0]
			if fn&kindMask != kindHeap || m.byteAt(uint32(fn&payloadMask)) != tFunc {
				m.fail(kindLibrary, fmt.Sprintf("std.task.spawn: expected a function, got %s", m.typeName(fn)))
				return 0
			}
			at := uint32(fn & payloadMask)
			if arity := m.u32(at + 12); arity != 0 {
				name := m.stringAt(kindHeap | uint64(m.u32(at+16)))
				m.fail(kindLibrary, fmt.Sprintf("std.task.spawn: a task runs a function without arguments, %s takes %d", name, arity))
				return 0
			}
			slot := s.slot()
			s.lastID++
			parent := s.running
			parent.children++
			t := &task{id: s.lastID, slot: slot, status: taskReady, entry: wasmgen.HelperCall0, parent: new(parent.id), params: []uint64{nullBits, fn},
				name: fmt.Sprintf("%s/task#%d", parent.name, parent.children), ctx: parent.ctx}
			m.rtCall("rt_task_new", uint64(slot), fn)
			s.tasks[t.id] = t
			s.others++
			s.ready = append(s.ready, t)
			return boxInt(t.id)
		}
	case "std.task.running":
		return func(args []uint64) uint64 { return boxInt(m.sched.running.id) }
	case "std.task.yield":
		return func(args []uint64) uint64 {
			s, t := m.sched, m.sched.running
			if t.resumed {
				t.resumed = false
				return nullBits
			}
			if len(s.ready) == 0 {
				return nullBits
			}
			t.status = taskReady
			s.ready = append(s.ready, t)
			t.resumed, t.resumeVal = true, nullBits
			return m.park("")
		}
	case "std.task.suspend":
		return func(args []uint64) uint64 {
			t := m.sched.running
			if t.resumed {
				t.resumed = false
				return t.resumeVal
			}
			t.status = taskWaiting
			return m.park("suspend")
		}
	case "std.task.suspendFor":
		return func(args []uint64) uint64 {
			s, t := m.sched, m.sched.running
			if t.resumed {
				t.resumed = false
				return t.resumeVal
			}
			ms := unboxInt(args[0])
			if ms <= 0 {
				if len(s.ready) == 0 {
					return falseBits
				}
				t.status = taskReady
				s.ready = append(s.ready, t)
				t.resumed, t.resumeVal = true, falseBits
				return m.park("suspendFor")
			}
			t.status = taskOutside
			t.until, t.real = m.now()+ms, t.ctx != nil
			if t.real {
				// A step's time is the world's (vm.blocking)
				t.until = time.Now().UnixMilli() + ms
			}
			s.outside = append(s.outside, t)
			return m.park("suspendFor")
		}
	case "std.task.resume":
		return func(args []uint64) uint64 {
			if t := m.sched.tasks[unboxInt(args[0])]; t != nil {
				m.wakeUp(m.sched, t)
			}
			return nullBits
		}
	case "std.task.alive":
		return func(args []uint64) uint64 {
			t := m.sched.tasks[unboxInt(args[0])]
			if t != nil && t.status != taskEnded {
				return trueBits
			}
			return falseBits
		}
	case "std.task.watchTask":
		return func(args []uint64) uint64 {
			s := m.sched
			t := s.tasks[unboxInt(args[0])]
			if t == nil || t.status == taskEnded {
				return nullBits
			}
			for _, w := range t.waiters {
				if w == s.running {
					return nullBits
				}
			}
			t.waiters = append(t.waiters, s.running)
			return nullBits
		}
	case "std.task.fault":
		return func(args []uint64) uint64 {
			s := m.sched
			t := s.tasks[unboxInt(args[0])]
			if t == nil || t.status != taskEnded || t.failure == nil {
				return m.stringArray(nil)
			}
			delete(s.tasks, t.id)
			return m.stringArray(append([]string{string(t.failure.Kind), t.failure.Message}, frameParts(t.failure.Stack)...))
		}
	}
	return nil
}

func (m *Machine) byteAt(at uint32) byte {
	b, _ := m.mem.ReadByte(at)
	return b
}

// typeName names the type of a value, for messages.
func (m *Machine) typeName(v uint64) string {
	switch {
	case v&kindMask == intBits:
		return "Int"
	case v&kindMask == 0x7FF1000000000000:
		return "Bool"
	case v&kindMask == nullBits:
		return "null"
	case v&kindMask != kindHeap:
		return "Float"
	}
	switch m.byteAt(uint32(v & payloadMask)) {
	case tString, tRope:
		return "String"
	case tArray:
		return "array"
	case tFunc:
		return "function"
	}
	return "struct"
}

// slot is a free slot of the runtime's table of tasks.
func (s *scheduler) slot() uint32 {
	if n := len(s.slots); n > 0 {
		slot := s.slots[n-1]
		s.slots = s.slots[:n-1]
		return slot
	}
	s.nextSlot++
	return s.nextSlot - 1
}

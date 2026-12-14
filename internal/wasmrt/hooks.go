package wasmrt

import (
	"errors"
	"fmt"
	"time"

	"github.com/qoqiflow/qoqi/internal/core"
	"github.com/qoqiflow/qoqi/internal/natives"
)

// Go code that waits while the program goes on.
//
// A host function runs on the goroutine of the program: while it does,
// no task goes on. Some must wait, though: a native for the world (a
// request, a row of a database), a hook of the runtime of flows for a step
// to come back. Such a function runs on a goroutine of its own instead
// (runHook), and talks with the host function that started it:
//
//   - it parks (park): the host function unwinds its task, as std.task
//     does, and the other tasks go on; once the task may go on, it is
//     rewound, the host function is called again, and tells the goroutine
//     to go on (it has the turn again);
//   - it ends: the host function returns what it gave.
//
// The goroutine only touches the machine while the host function waits
// for it, so never at the same time as the program.

// hookRun is the goroutine of a host function that waits.
type hookRun struct {
	events chan hookEvent
	resume chan error
	closed bool
}

// hookEvent is what the goroutine says: that it parks, or what it gave.
type hookEvent struct {
	park   bool
	status taskStatus // what it waits for: another task, the clock or the world
	behind bool       // the world, in the background
	until  int64

	result   core.Value
	native   natives.Value // what a native gave
	answered bool
	err      error
}

var errClosed = errors.New("the machine was closed")

// runHook starts work on a goroutine for the task, or lets the one it
// waited in go on, and waits for what it says next. A task that parks is
// unwound by the caller: m.park().
func (m *Machine) runHook(t *task, work func() hookEvent) hookEvent {
	if t.hook == nil {
		h := &hookRun{events: make(chan hookEvent, 1), resume: make(chan error, 1)}
		t.hook = h
		go func() {
			var ev hookEvent
			defer func() {
				if r := recover(); r != nil {
					ev = hookEvent{err: fmt.Errorf("a host function failed: %v", r)}
				}
				h.events <- ev
			}()
			ev = work()
		}()
	} else {
		t.resumed = false
		t.hook.resume <- nil
	}
	ev := <-t.hook.events
	if !ev.park {
		t.hook = nil
	}
	return ev
}

// parked is a task whose goroutine parked: it waits as it said, and is
// unwound.
func (m *Machine) parked(t *task, ev hookEvent, waiting string) uint64 {
	s := m.sched
	t.status = ev.status
	switch ev.status {
	case taskOutside:
		t.until, t.real = ev.until, false
		s.outside = append(s.outside, t)
	case taskWorld:
		s.world++
		if ev.behind {
			t.behind = true
			s.waiting++
		}
	}
	return m.park(waiting)
}

// hookPark parks the goroutine of the task that has the turn, from that
// goroutine, until its task is rewound.
func (m *Machine) hookPark(status taskStatus, until int64) error {
	t := m.sched.running
	h := t.hook
	if h == nil {
		return fmt.Errorf("a host function waits outside of a task")
	}
	if h.closed {
		return errClosed
	}
	h.events <- hookEvent{park: true, status: status, until: until}
	return <-h.resume
}

// blocking is what a native waits for the world with (Context.Blocking):
// its task waits meanwhile, the others go on, and it goes on once it has
// the turn again. A native that runs on the program's goroutine, one that
// does not wait as a rule, just waits.
func (m *Machine) blocking(wait func()) error { return m.waitWorld(wait, false) }

// background is blocking for what does not keep the program alive, a
// signal: once main has returned and the other tasks have ended, the
// program ends.
func (m *Machine) background(wait func()) error { return m.waitWorld(wait, true) }

func (m *Machine) waitWorld(wait func(), behind bool) error {
	t := m.sched.running
	if t == nil || t.hook == nil {
		wait()
		return nil
	}
	h := t.hook
	if h.closed {
		return errClosed
	}
	h.events <- hookEvent{park: true, status: taskWorld, behind: behind}
	wait()
	select {
	case m.wakes <- t:
	case <-m.done:
		return errClosed
	}
	return <-h.resume
}

// drainWakes makes ready the tasks the world is done with, waiting for
// one if block.
func (m *Machine) drainWakes(s *scheduler, block bool) {
	if block {
		select {
		case t := <-m.wakes:
			m.woken(s, t)
		case <-m.stop:
			return
		}
	}
	for {
		select {
		case t := <-m.wakes:
			m.woken(s, t)
		default:
			return
		}
	}
}

func (m *Machine) woken(s *scheduler, t *task) {
	if t.status != taskWorld {
		return
	}
	s.world--
	if t.behind {
		t.behind = false
		s.waiting--
	}
	t.status = taskReady
	s.ready = append(s.ready, t)
}

// now is the time the program reads, in milliseconds since 1970.
func (m *Machine) now() int64 {
	if m.clock != nil {
		return m.clock()
	}
	return time.Now().UnixMilli()
}

// SetClock makes the time the program reads, and what waits for the
// clock, what clock says: milliseconds since 1970.
func (m *Machine) SetClock(clock func() int64) {
	m.clock = clock
	m.natives.Clock = clock
}

// stopHooks lets every goroutine that waits know that it waits in vain.
func (m *Machine) stopHooks() {
	if m.sched == nil {
		return
	}
	for _, t := range m.sched.tasks {
		if h := t.hook; h != nil && !h.closed {
			h.closed = true
			select {
			case h.resume <- errClosed:
			default:
			}
		}
	}
}

// waitingNatives are those of the standard library that wait for the
// world: they run on a goroutine of their own, their task waiting, so
// that the others go on (vm.blocking).
var waitingNatives = map[string]bool{
	"std.http.transfer": true, "std.http.openStream": true, "std.http.streamLine": true, "std.http.streamRest": true,
	"std.http.accept": true, "std.http.shut": true,
	"std.sql.exec": true, "std.sql.query": true, "std.sql.openAt": true, "std.sql.begin": true,
	"std.sql.end": true, "std.sql.close": true, "std.sql.storeTx": true,
	"std.io.readLine": true, "std.io.readBytes": true,
	"std.os.execute": true, "std.os.executeIn": true, "std.os.nextSignal": true,
	"std.flow.engineOpen": true, "std.flow.engineCall": true,
	"std.flow.deliver": true, "std.flow.deliverUndone": true, "std.flow.deliverOpen": true,
}

// Waits says which host functions can wait, for wasmgen.Options.
func Waits(name string) bool { return waitingNatives[name] }

// waitingNative calls a native that waits, on a goroutine of its own.
func (m *Machine) waitingNative(name string) func(args []uint64) uint64 {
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
		ev := m.runHook(t, func() hookEvent {
			result, err := natives.Call(m.natives, name, vals)
			return hookEvent{native: result, err: err}
		})
		if ev.park {
			return m.parked(t, ev, name)
		}
		return m.nativeResult(name, ev.native, ev.err)
	}
}

package wasmgen

import (
	"strings"

	"github.com/qoqiflow/qoqi/internal/token"
)

// The guards of a function: how deep calls nest, and how long the program
// runs. A function that calls another, or that loops, counts itself in
// DEPTH as it starts, and out again whichever way it leaves; it fails when
// calls already nest DEPTH_LIMIT deep, a failure attempt catches. It and
// each turn of its loops burn a unit of FUEL; when FUEL runs out (or the
// host empties it to interrupt the program: STOP), the program stops, and
// nothing catches that (runtime/rt.h).

// Fixed places in memory the guards read (runtime/rt.h).
const (
	addrDepth      = 24
	addrDepthLimit = 28
	addrFuel       = 32
)

// guarded says whether a function is guarded: it calls a function of the
// program, a value, or loops. One that does neither ends by itself.
func guarded(f *lfn) bool {
	for _, b := range f.blocks {
		for _, in := range b.insts {
			if in.k == kCall || in.k == kDyn {
				return true
			}
		}
	}
	return loops(f)
}

// loops says whether a function has a cycle among its blocks.
func loops(f *lfn) bool {
	if len(f.blocks) == 0 {
		return false
	}
	byID := map[int]*block{}
	for _, b := range f.blocks {
		byID[b.id] = b
	}
	const (
		unseen = iota
		open
		done
	)
	state := map[int]int{}
	var visit func(b *block) bool
	visit = func(b *block) bool {
		state[b.id] = open
		for _, s := range successors(b) {
			next := byID[s]
			if next == nil {
				continue
			}
			switch state[s] {
			case open:
				return true
			case unseen:
				if visit(next) {
					return true
				}
			}
		}
		state[b.id] = done
		return false
	}
	return visit(f.blocks[0])
}

func successors(b *block) []int {
	if len(b.insts) == 0 {
		return nil
	}
	last := b.insts[len(b.insts)-1]
	var out []int
	switch last.k {
	case kJmp:
		out = []int{last.t1}
	case kBr, kBrZero:
		out = []int{last.t1, last.t2}
	case kTry:
		out = []int{last.t2}
	}
	// A handler is reached from any instruction under it
	for _, in := range b.insts {
		if in.handler >= 0 {
			out = append(out, in.handler)
		}
	}
	return out
}

// enter is where a guarded function starts: it fails if calls nest too
// deep already (the call that went too deep is where it failed: the
// caller says where it was), and counts itself in. (It burns fuel as the loop of its
// regions starts: writeRegions.)
func (e *emitter) enter() {
	b := &e.cur
	b.loadI32(addrDepth)
	b.loadI32(addrDepthLimit)
	b.byte(opI32GtU)
	b.ifVoid()
	b.call(e.g.index["rt_too_deep"])
	b.byte(opDrop)
	b.i64c(0)
	b.byte(opReturn)
	b.end()
	b.i32c(0)
	b.loadI32(addrDepth)
	b.i32c(1)
	b.byte(opI32Add)
	b.byte(opI32Store)
	b.memarg(2, addrDepth)
}

// leave counts a guarded function out, before it returns.
func (e *emitter) leave() {
	if !e.guarded {
		return
	}
	b := &e.cur
	b.i32c(0)
	b.loadI32(addrDepth)
	b.i32c(1)
	b.byte(opI32Sub)
	b.byte(opI32Store)
	b.memarg(2, addrDepth)
}

// burns says whether the function burns fuel: a guarded one of the
// program's. A helper ($text, $call1, ...) is the runtime's work, which
// the steps of a program do not count; what it calls of the program does.
func (e *emitter) burns() bool {
	return e.guarded && !strings.HasPrefix(e.f.name, "$")
}

// burn takes a unit of fuel. Fuel comes in slices: once one is used up,
// rt_no_fuel asks the host for the next (a call into Go, where the Go
// runtime may stop the program's goroutine: a garbage collection waits for
// that), and stops the program once there is none.
func (e *emitter) burn(pos int32) {
	b := &e.cur
	b.i32c(0)
	b.i32c(0)
	b.loadI64(addrFuel)
	b.i64c(1)
	b.byte(opI64Sub)
	b.tee(e.s1)
	b.storeI64(addrFuel)
	b.get(e.s1)
	b.i64c(0)
	b.byte(opI64LtS)
	b.ifVoid()
	b.call(e.g.index["rt_no_fuel"])
	b.i64c(0)
	b.byte(opI64Ne)
	b.ifVoid()
	b.i32c(pos)
	b.call(e.g.index["rt_trace"])
	e.leave()
	b.i64c(0)
	b.byte(opReturn)
	b.end()
	b.end()
}

// firstPos is the first place of the function.
func (e *emitter) firstPos() (pos token.Position) {
	for _, b := range e.f.blocks {
		for _, in := range b.insts {
			if in.pos.Line > 0 {
				return in.pos
			}
		}
	}
	return pos
}

// loopPos is the place of the loop that starts at a case: its first
// instruction's, or the function's.
func (e *emitter) loopPos(x int) token.Position {
	c := e.ecases[x]
	for _, in := range c.block.insts[c.from:c.to] {
		if in.pos.Line > 0 {
			return in.pos
		}
	}
	return e.firstPos()
}

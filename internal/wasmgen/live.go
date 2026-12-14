package wasmgen

import "sort"

// observeLive is told what liveAtCalls found, for the tests.
var observeLive func(fn string, live map[*inst][]uint32)

// liveAtCalls works out, for each call of f that can suspend, the locals
// its frame has to keep: those alive when the call is made, which a
// rewind makes again. A frame keeps only them: keeping every local at
// every call made a function of many calls and many locals grow as
// their product, in wasm and more so in machine code. The others are
// left zero (rt_frame_push), which the collector reads as no value.
func (e *emitter) liveAtCalls() map[*inst][]uint32 {
	f := e.f
	uses := func(in *inst, use func(int)) {
		for _, a := range in.args {
			if !a.isConst() {
				use(a.reg)
			}
		}
		// Storing into a captured register reads the local: its cell
		if in.dest != 0 && f.captured[in.dest] && in.k != kCellNew {
			use(in.dest)
		}
	}
	defines := func(in *inst) int {
		if in.dest != 0 && (!f.captured[in.dest] || in.k == kCellNew) {
			return in.dest
		}
		return 0
	}
	index := map[int]int{}
	for i, b := range f.blocks {
		index[b.id] = i
	}
	succs := func(i int) []int {
		b := f.blocks[i]
		var out []int
		if !terminates(b) {
			if i+1 < len(f.blocks) {
				out = append(out, i+1)
			}
			return out
		}
		last := b.insts[len(b.insts)-1]
		switch last.k {
		case kJmp:
			out = append(out, index[last.t1])
		case kBr, kBrZero, kTry:
			out = append(out, index[last.t1], index[last.t2])
		}
		return out
	}

	type set map[int]bool
	liveIn := make([]set, len(f.blocks))
	for i := range liveIn {
		liveIn[i] = set{}
	}
	// What is alive before each instruction of a block, from what is
	// alive after it
	walk := func(i int, visit func(in *inst, before set)) set {
		live := set{}
		for _, s := range succs(i) {
			for r := range liveIn[s] {
				live[r] = true
			}
		}
		insts := f.blocks[i].insts
		for j := len(insts) - 1; j >= 0; j-- {
			in := insts[j]
			if in.handler >= 0 {
				for r := range liveIn[index[in.handler]] {
					live[r] = true
				}
			}
			if d := defines(in); d != 0 {
				delete(live, d)
			}
			uses(in, func(r int) { live[r] = true })
			if visit != nil {
				visit(in, live)
			}
		}
		return live
	}
	for changed := true; changed; {
		changed = false
		for i := len(f.blocks) - 1; i >= 0; i-- {
			in := walk(i, nil)
			if len(in) != len(liveIn[i]) {
				liveIn[i], changed = in, true
			}
		}
	}

	captured := make([]int, 0, len(f.captured))
	for r := range f.captured {
		captured = append(captured, r)
	}
	out := map[*inst][]uint32{}
	for i := range f.blocks {
		walk(i, func(in *inst, before set) {
			if !e.startsCase(in) || in.stage != nil {
				return
			}
			locals := []uint32{0} // the closure the function runs in
			for _, p := range f.params {
				locals = append(locals, e.locals[p])
			}
			for r := range before {
				if l, ok := e.locals[r]; ok {
					locals = append(locals, l)
				}
			}
			// A cell is shared with the closures that hold it: kept always
			for _, r := range captured {
				if l, ok := e.locals[r]; ok {
					locals = append(locals, l)
				}
			}
			sort.Slice(locals, func(a, b int) bool { return locals[a] < locals[b] })
			kept := locals[:0]
			for k, l := range locals {
				if k == 0 || l != locals[k-1] {
					kept = append(kept, l)
				}
			}
			out[in] = kept
		})
	}
	return out
}

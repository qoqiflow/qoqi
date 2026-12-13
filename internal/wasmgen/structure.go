package wasmgen

import (
	"fmt"
	"sort"
)

// ---- The control flow of a function, as wasm has it ----
//
// A function is cut into cases: its blocks, and in a function that can be
// suspended, one more at every call that can suspend it, which rewinding
// makes again. Some cases are entries: the first, those a rewind comes
// back to, the handlers a failure goes to. The code of a function is a
// loop around one block per entry, dispatched by a br_table on the state
// (the entry's number), as before; but each entry starts a region, the
// cases it reaches without going through another entry, whose control
// flow is wasm's own: loops, blocks and ifs, which the engine compiles to
// plain jumps. A region is written as Ramsey's "Beyond Relooper" has it
// (ICFP 2022), from its dominator tree:
//
//   - a case that is the target of a branch backwards is a loop header,
//     and its code a wasm loop, which those branches continue;
//   - a case reached forwards from more than one place is a merge, written
//     after a wasm block that the case that dominates it opens, and the
//     branches to it leave that block;
//   - a case reached from one place only is written where the branch is.
//
// A branch to another entry sets the state and goes back to the dispatch,
// but for one to the entry written next, which falls into it. A region
// whose control flow is not reducible has its odd headers made entries.

// ecase is a stretch of a block: instructions from..to.
type ecase struct {
	block    *block
	from, to int
	succ     []int // the cases it goes on to: the terminator's, or the next
	term     *inst // its jmp, br, br_zero or try, if it ends with one
	split    bool  // it ends where a call that can suspend starts the next
	entry    bool
	region   int   // the entry's number, which the state holds
	rpo      int   // in its region
	idom     int   // in its region, -1 for its entry
	loopHead bool  // a branch backwards comes to it
	merge    bool  // more than one branch forwards comes to it
	kids     []int // what it dominates in its region
}

type labelKind int

const (
	lDispatch labelKind = iota
	lRegion             // the block whose end is the code of the next region
	lLoop
	lBlock
	lIf
	lSuspend // the block whose end keeps the frame of a suspension
)

type label struct {
	kind labelKind
	node int
}

// cutCases cuts the function into cases.
func (e *emitter) cutCases() {
	e.blockCase = map[int]int{}
	for _, b := range e.f.blocks {
		e.blockCase[b.id] = len(e.ecases)
		from := 0
		for i, in := range b.insts {
			if i > from && e.startsCase(in) {
				e.ecases = append(e.ecases, &ecase{block: b, from: from, to: i, split: true})
				from = i
			}
		}
		e.ecases = append(e.ecases, &ecase{block: b, from: from, to: len(b.insts)})
	}
	for i, c := range e.ecases {
		if c.split {
			c.succ = []int{i + 1}
			continue
		}
		if c.to == 0 {
			continue
		}
		last := c.block.insts[c.to-1]
		switch last.k {
		case kJmp:
			c.term, c.succ = last, []int{e.blockCase[last.t1]}
		case kBr, kBrZero:
			c.term, c.succ = last, []int{e.blockCase[last.t1], e.blockCase[last.t2]}
		case kTry:
			c.term, c.succ = last, []int{e.blockCase[last.t2]}
		}
	}
	// Entries: the start, what a rewind comes back to, and the handlers
	e.ecases[0].entry = true
	for i, c := range e.ecases {
		if c.from > 0 || (len(c.block.insts) > 0 && c.from == 0 && e.startsCase(c.block.insts[0])) {
			e.ecases[i].entry = true
		}
		for _, in := range c.block.insts[c.from:c.to] {
			if in.handler >= 0 {
				e.ecases[e.blockCase[in.handler]].entry = true
			}
		}
	}
}

// makeRegions gives each case its region, makes entries of the cases more
// than one entry reaches and of the headers a region cannot nest, and
// works out each region's dominators.
func (e *emitter) makeRegions() error {
	for round := 0; ; round++ {
		if round > len(e.ecases)+1 {
			return fmt.Errorf("the control flow of %s cannot be structured", e.f.name)
		}
		changed := false
		owner := make([]int, len(e.ecases))
		for i := range owner {
			owner[i] = -1
		}
		for i, c := range e.ecases {
			if !c.entry {
				continue
			}
			stack := []int{i}
			owner[i] = i
			for len(stack) > 0 {
				n := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				for _, s := range e.ecases[n].succ {
					if e.ecases[s].entry {
						continue
					}
					switch owner[s] {
					case -1:
						owner[s] = i
						stack = append(stack, s)
					case i:
					default:
						e.ecases[s].entry = true
						changed = true
					}
				}
			}
		}
		if changed {
			continue
		}
		e.entries = nil
		for i, c := range e.ecases {
			if c.entry {
				c.region = len(e.entries)
				e.entries = append(e.entries, i)
			}
		}
		for i, c := range e.ecases {
			if !c.entry {
				if owner[i] < 0 {
					c.region = -1 // reached by nothing
				} else {
					c.region = e.ecases[owner[i]].region
				}
			}
		}
		if !e.dominators() {
			continue // an odd header was made an entry
		}
		return nil
	}
}

func (e *emitter) inRegion(n, region int) bool {
	c := e.ecases[n]
	return c.region == region && (!c.entry || e.entries[region] == n)
}

// internal are the successors of a case within its region: a branch to the
// region's own entry is one, backwards.
func (e *emitter) internal(n int) []int {
	var out []int
	for _, s := range e.ecases[n].succ {
		if e.inRegion(s, e.ecases[n].region) {
			out = append(out, s)
		}
	}
	return out
}

// dominators works out, region by region, the reverse postorder, the
// dominator tree, the loop headers and the merges. A branch backwards to
// a case that does not dominate it makes that case an entry: false then.
func (e *emitter) dominators() bool {
	ok := true
	for r, entry := range e.entries {
		var order []int
		seen := map[int]bool{}
		var visit func(n int)
		visit = func(n int) {
			seen[n] = true
			for _, s := range e.internal(n) {
				if !seen[s] {
					visit(s)
				}
			}
			order = append(order, n)
		}
		visit(entry)
		for i, j := 0, len(order)-1; i < j; i, j = i+1, j-1 {
			order[i], order[j] = order[j], order[i]
		}
		for i, n := range order {
			c := e.ecases[n]
			c.rpo, c.idom, c.loopHead, c.merge, c.kids = i, -1, false, false, nil
		}
		preds := map[int][]int{}
		for _, n := range order {
			for _, s := range e.internal(n) {
				preds[s] = append(preds[s], n)
			}
		}
		// Cooper, Harvey and Kennedy
		e.ecases[entry].idom = entry
		for changed := true; changed; {
			changed = false
			for _, n := range order[1:] {
				idom := -1
				for _, p := range preds[n] {
					if e.ecases[p].idom < 0 {
						continue
					}
					if idom < 0 {
						idom = p
						continue
					}
					a, b := p, idom
					for a != b {
						for e.ecases[a].rpo > e.ecases[b].rpo {
							a = e.ecases[a].idom
						}
						for e.ecases[b].rpo > e.ecases[a].rpo {
							b = e.ecases[b].idom
						}
					}
					idom = a
				}
				if idom >= 0 && e.ecases[n].idom != idom {
					e.ecases[n].idom = idom
					changed = true
				}
			}
		}
		dominates := func(a, b int) bool {
			for {
				if b == a {
					return true
				}
				if b == entry {
					return false
				}
				b = e.ecases[b].idom
			}
		}
		forward := map[int]int{}
		for _, n := range order {
			for _, s := range e.internal(n) {
				if e.ecases[s].rpo <= e.ecases[n].rpo {
					if !dominates(s, n) {
						e.ecases[s].entry = true
						ok = false
					}
					e.ecases[s].loopHead = true
				} else {
					forward[s]++
				}
			}
		}
		for _, n := range order {
			c := e.ecases[n]
			c.merge = forward[n] > 1
			if n != entry {
				p := e.ecases[c.idom]
				p.kids = append(p.kids, n)
			}
		}
		e.ecases[entry].idom = -1
		_ = r
	}
	return ok
}

// ---- Writing it ----

func (e *emitter) push(kind labelKind, node int) {
	e.labels = append(e.labels, label{kind, node})
}

func (e *emitter) pop() { e.labels = e.labels[:len(e.labels)-1] }

// depthOf is how far a label is, for br, extra labels opened inside the
// code of a case besides.
func (e *emitter) depthOf(find func(l label) bool, extra uint32) uint32 {
	for i := len(e.labels) - 1; i >= 0; i-- {
		if find(e.labels[i]) {
			return uint32(len(e.labels)-1-i) + extra
		}
	}
	e.fail("a branch to a label that is not open")
	return 0
}

// toEntry goes to an entry by the dispatch.
func (e *emitter) toEntry(n int, extra uint32) {
	e.cur.i32c(int32(e.ecases[n].region))
	e.cur.set(e.state)
	e.cur.br(e.depthOf(func(l label) bool { return l.kind == lDispatch }, extra))
}

// stateOf is the state the case being written is taken up at: its
// region's entry, which a call that can suspend starts.
func (e *emitter) stateOf() int { return e.ecases[e.curCase].region }

// writeRegions writes the dispatch and every region.
func (e *emitter) writeRegions() {
	n := len(e.entries)
	e.cur.byte(opLoop)
	e.cur.byte(blockVoid)
	e.push(lDispatch, -1)
	if e.burns() {
		e.burn(e.g.place(e.f, e.firstPos()))
	}
	for i := n - 1; i >= 1; i-- {
		e.cur.byte(opBlock)
		e.cur.byte(blockVoid)
		e.push(lRegion, i)
	}
	e.cur.byte(opBlock)
	e.cur.byte(blockVoid)
	e.cur.get(e.state)
	e.cur.byte(opBrTable)
	e.cur.vec(n - 1)
	for i := 0; i < n-1; i++ {
		e.cur.u32(uint32(i))
	}
	e.cur.u32(uint32(n - 1))
	e.cur.end()
	for r := 0; r < n; r++ {
		e.region = r
		e.doTree(e.entries[r])
		e.cur.byte(opUnreachable)
		if r < n-1 {
			e.cur.end()
			e.pop()
		}
	}
	e.cur.end()
	e.pop()
}

func (e *emitter) doTree(x int) {
	var merges []int
	for _, k := range e.ecases[x].kids {
		if e.ecases[k].merge {
			merges = append(merges, k)
		}
	}
	sort.Slice(merges, func(i, j int) bool { return e.ecases[merges[i]].rpo > e.ecases[merges[j]].rpo })
	if e.ecases[x].loopHead {
		e.cur.byte(opLoop)
		e.cur.byte(blockVoid)
		e.push(lLoop, x)
		if e.burns() {
			e.burn(e.g.place(e.f, e.loopPos(x)))
		}
		e.nodeWithin(x, merges)
		e.pop()
		e.cur.end()
		return
	}
	e.nodeWithin(x, merges)
}

func (e *emitter) nodeWithin(x int, merges []int) {
	if len(merges) > 0 {
		y := merges[0]
		e.cur.byte(opBlock)
		e.cur.byte(blockVoid)
		e.push(lBlock, y)
		e.nodeWithin(x, merges[1:])
		e.pop()
		e.cur.end()
		e.doTree(y)
		return
	}
	c := e.ecases[x]
	e.curCase = x
	insts := c.block.insts[c.from:c.to]
	if c.term != nil {
		insts = insts[:len(insts)-1]
	}
	for _, in := range insts {
		e.instr(in)
	}
	switch {
	case c.split:
		e.doBranch(x, c.succ[0])
	case c.term == nil:
		if len(insts) == 0 || insts[len(insts)-1].k != kRet {
			e.cur.byte(opUnreachable)
		}
	case c.term.k == kJmp || c.term.k == kTry:
		e.doBranch(x, c.succ[0])
	default:
		e.condition(c.term)
		yes, no := c.succ[0], c.succ[1]
		// A side that is only a br is a br_if
		if e.isBr(x, yes) && !e.isBr(x, no) {
			e.brIf(x, yes)
			e.doBranch(x, no)
			return
		}
		if e.isBr(x, no) {
			e.cur.byte(opI32Eqz)
			e.brIf(x, no)
			e.doBranch(x, yes)
			return
		}
		e.cur.ifVoid()
		e.push(lIf, -1)
		e.doBranch(x, yes)
		e.cur.byte(opElse)
		e.doBranch(x, no)
		e.pop()
		e.cur.end()
		e.cur.byte(opUnreachable)
	}
}

// condition pushes the i32 that says a br goes to its first target.
func (e *emitter) condition(in *inst) {
	e.get(in.args[0])
	if in.k == kBr {
		e.cur.i64c(valueFalse)
		e.cur.byte(opI64Ne)
	} else {
		e.cur.byte(opI64Eqz)
	}
}

// isBr says whether going from x to y is a br to an open label, without
// setting the state.
func (e *emitter) isBr(x, y int) bool {
	if !e.inRegion(y, e.region) {
		return e.ecases[y].region == e.region+1 && e.ecases[y].entry
	}
	return e.ecases[y].rpo <= e.ecases[x].rpo || e.ecases[y].merge
}

func (e *emitter) brIf(x, y int) {
	e.cur.byte(opBrIf)
	e.cur.u32(e.target(x, y))
}

// target is the depth of the label a branch from x to y goes to (isBr).
func (e *emitter) target(x, y int) uint32 {
	switch {
	case !e.inRegion(y, e.region):
		return e.depthOf(func(l label) bool { return l.kind == lRegion && l.node == e.region+1 }, 0)
	case e.ecases[y].rpo <= e.ecases[x].rpo:
		return e.depthOf(func(l label) bool { return l.kind == lLoop && l.node == y }, 0)
	default:
		return e.depthOf(func(l label) bool { return l.kind == lBlock && l.node == y }, 0)
	}
}

func (e *emitter) doBranch(x, y int) {
	switch {
	case e.isBr(x, y):
		e.cur.br(e.target(x, y))
	case !e.inRegion(y, e.region):
		e.toEntry(y, 0)
	default:
		e.doTree(y)
	}
}

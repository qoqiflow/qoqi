package wasmrt

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"sync"

	"github.com/qoqiflow/qoqi/internal/core"
	"github.com/qoqiflow/qoqi/internal/wasmgen"
)

// Freezing a program while it waits, and taking it up again elsewhere.
//
// When no task can go on, every task is unwound: its registers and where
// it is are frames, in memory, and the runtime keeps everything else in
// memory too. So a frozen program is the memory of its module, up to the
// end of the heap, and what the host's scheduler knows of the tasks.
// Thaw makes a new machine of it, on the same module, and the tasks go on
// as if the functions they waited in had just returned.

// FreezeFormat names what Freeze writes.
const FreezeFormat = "qoqi.wasm/1"

// FrozenError ends a run that OnIdle froze: Run returns it, with what
// Freeze wrote.
type FrozenError struct {
	State []byte
}

func (e *FrozenError) Error() string { return "the program was frozen while it waited" }

type frozen struct {
	Stage    string             `json:"stage,omitempty"` // latest stage, even when no migration was possible
	Format   string             `json:"format"`
	Module   string             `json:"module"`
	Memory   []byte             `json:"memory"` // the blocks that differ from a program's start, one after the other, deflated
	Blocks   []uint32           `json:"blocks"` // which they are, by number: blockSize bytes each
	Deflated bool               `json:"deflated,omitempty"`
	Size     uint32             `json:"size"`
	Pages    uint32             `json:"pages"` // what the memory had: the heap counts on all of it
	Tasks    []frozenTask       `json:"tasks"`
	Ready    []int64            `json:"ready"`
	Outside  []int64            `json:"outside"`
	LastID   int64              `json:"lastID"`
	Next     uint32             `json:"nextSlot"`
	Slots    []uint32           `json:"slots,omitempty"`
	Done     bool               `json:"mainDone,omitempty"`
	Free     []uint32           `json:"free,omitempty"` // slots of tasks left out: steps under way
	Awaits   map[string][]int64 `json:"awaits,omitempty"`
	Result   uint64             `json:"result,omitempty"`
	Main     int64              `json:"main"`
}

type frozenTask struct {
	Parent    *int64             `json:"parent,omitempty"`
	ID        int64              `json:"id"`
	Slot      uint32             `json:"slot"`
	Status    taskStatus         `json:"status"`
	Entry     string             `json:"entry"`
	Params    []uint64           `json:"params"`
	Started   bool               `json:"started,omitempty"`
	Resumed   bool               `json:"resumed,omitempty"`
	ResumeVal uint64             `json:"resumeVal,omitempty"`
	Until     int64              `json:"until,omitempty"` // ms since 1970
	Waiters   []int64            `json:"waiters,omitempty"`
	Failure   *core.RuntimeError `json:"failure,omitempty"`
	Stack     []int              `json:"stack,omitempty"`
	Name      string             `json:"name,omitempty"`
	Children  int                `json:"children,omitempty"`
	Skip      bool               `json:"skip,omitempty"`
	Waiting   string             `json:"waiting,omitempty"`
}

// ModuleID names a compiled program, runtime included: a program is taken
// up by the module that froze it.
func ModuleID(res *wasmgen.Result) string {
	// The module cache uses weak keys. Keeping res itself as a key in
	// another map would prevent the cleanup of every frozen module.
	of := ofModuleOf(res)
	of.idOnce.Do(func() {
		h := sha256.New()
		h.Write(runtimeWasm)
		h.Write(res.Wasm)
		of.id = hex.EncodeToString(h.Sum(nil))
	})
	return of.id
}

// Freeze writes the program as it is, from OnIdle: every task unwound.
func (m *Machine) Freeze() ([]byte, error) {
	s := m.sched
	if s == nil {
		return nil, fmt.Errorf("a program is frozen while it runs, from its OnIdle hook")
	}
	for _, t := range s.tasks {
		if t.status == taskRunning {
			return nil, fmt.Errorf("a program is frozen while no task runs, from its OnIdle hook")
		}
		if t.status == taskWorld && t.ctx == nil {
			return nil, fmt.Errorf("a program is frozen while no task waits for the world: a request, a file")
		}
	}
	// What is dead is not kept: collected, it is zeros again
	m.rtCall("rt_collect")
	top := uint32(m.rtCall("rt_heap_top"))
	mem, ok := m.mem.Read(0, top)
	if !ok {
		return nil, fmt.Errorf("the memory cannot be read")
	}
	// Most of the memory is as the program starts: zeros, what was
	// never used or the collector freed, and what the runtime and the
	// program's statics are. Only the other blocks are kept
	var changed []byte
	var blocks []uint32
	p := m.inst.pool
	for at := uint32(0); at < top; at += blockSize {
		block := mem[at:min(at+blockSize, top)]
		if !p.same(at, block) {
			blocks = append(blocks, at/blockSize)
			changed = append(changed, block...)
		}
	}
	// Deflated only when there is much: for a little, making the tables
	// costs more than it saves
	deflated := len(changed) > 32<<10
	if deflated {
		var packed bytes.Buffer
		w := writers.Get().(*flate.Writer)
		w.Reset(&packed)
		w.Write(changed)
		w.Close()
		writers.Put(w)
		changed = packed.Bytes()
	}

	f := frozen{
		Format: FreezeFormat, Module: ModuleID(m.res), Memory: changed, Deflated: deflated, Blocks: blocks, Size: top, Pages: m.mem.Size() / 65536,
		LastID: s.lastID, Next: s.nextSlot, Slots: s.slots, Done: s.mainDone, Result: s.result, Main: s.main.id,
		Awaits: m.flow.awaits,
	}
	if m.cfg.Flow != nil {
		f.Stage = m.cfg.Flow.Stage
	}
	// The steps under way are not kept: their tasks are at the call. A
	// task that waits in a hook is at the call too: it calls again
	var again []int64
	for _, t := range s.tasks {
		if t.ctx != nil {
			if t.status != taskEnded {
				f.Free = append(f.Free, t.slot)
			}
			continue
		}
		ft := frozenTask{
			ID: t.id, Slot: t.slot, Status: t.status, Entry: t.entry, Params: t.params,
			Started: t.started, Resumed: t.resumed, ResumeVal: t.resumeVal, Failure: t.failure, Stack: t.stack,
			Until: t.until, Name: t.name, Parent: t.parent, Children: t.children, Skip: t.skip, Waiting: t.waiting,
		}
		if t.hook != nil {
			ft.Status, ft.Resumed, ft.ResumeVal, ft.Until = taskReady, false, 0, 0
			again = append(again, t.id)
		}
		for _, w := range t.waiters {
			if w.ctx == nil {
				ft.Waiters = append(ft.Waiters, w.id)
			}
		}
		f.Tasks = append(f.Tasks, ft)
	}
	sortTasks(f.Tasks)
	for _, t := range s.ready {
		if t.ctx == nil {
			f.Ready = append(f.Ready, t.id)
		}
	}
	sort.Slice(again, func(i, j int) bool { return again[i] < again[j] })
	f.Ready = append(f.Ready, again...)
	for _, t := range s.outside {
		if t.ctx == nil && t.hook == nil {
			f.Outside = append(f.Outside, t.id)
		}
	}
	return json.Marshal(f)
}

func sortTasks(ts []frozenTask) {
	for i := 1; i < len(ts); i++ {
		for j := i; j > 0 && ts[j-1].ID > ts[j].ID; j-- {
			ts[j-1], ts[j] = ts[j], ts[j-1]
		}
	}
}

// FrozenOn says whether a frozen program was frozen on this module, and
// so can be thawed on it. One frozen on another (a qoqi whose runtime or
// generator changed since) is not: the runtime of flows plays it again
// from its last stage instead. A state that cannot be read says yes:
// Thaw says what is wrong with it.
func FrozenOn(res *wasmgen.Result, state []byte) bool {
	var f struct {
		Format string `json:"format"`
		Module string `json:"module"`
	}
	if err := json.Unmarshal(state, &f); err != nil || f.Format != FreezeFormat {
		return true
	}
	return f.Module == ModuleID(res)
}

// Thaw makes a machine of a frozen program, ready to go on (Resume).
func Thaw(ctx context.Context, res *wasmgen.Result, cfg Config, state []byte) (*Machine, error) {
	var f frozen
	if err := json.Unmarshal(state, &f); err != nil {
		return nil, fmt.Errorf("cannot read a frozen program: %v", err)
	}
	if f.Format != FreezeFormat {
		return nil, fmt.Errorf("a frozen program of format %q, not %q", f.Format, FreezeFormat)
	}
	if f.Module != ModuleID(res) {
		return nil, fmt.Errorf("the program was frozen by another module (%.12s, not %.12s)", f.Module, ModuleID(res))
	}
	var size uint32
	for _, b := range f.Blocks {
		if b*blockSize >= f.Size {
			return nil, fmt.Errorf("cannot read the memory of a frozen program")
		}
		size += min(blockSize, f.Size-b*blockSize)
	}
	data := make([]byte, size)
	if f.Deflated {
		if _, err := io.ReadFull(flate.NewReader(bytes.NewReader(f.Memory)), data); err != nil {
			return nil, fmt.Errorf("cannot read the memory of a frozen program")
		}
	} else if copy(data, f.Memory) != len(data) {
		return nil, fmt.Errorf("cannot read the memory of a frozen program")
	}
	m, err := New(ctx, res, cfg)
	if err != nil {
		return nil, err
	}
	want := f.Pages * 65536
	if want < f.Size {
		want = f.Size
	}
	if have := m.mem.Size(); have < want {
		if _, ok := m.mem.Grow((want - have + 65535) / 65536); !ok {
			m.Close()
			return nil, fmt.Errorf("the memory cannot hold the frozen program")
		}
	}
	// The new machine's memory is as the program starts: the blocks
	// that differ are written over it, and what is past the end cleared
	made := m.inst.pool.top
	mem, _ := m.mem.Read(0, max(f.Size, made))
	clear(mem[min(f.Size, made):made])
	for _, b := range f.Blocks {
		at := b * blockSize
		data = data[copy(mem[at:min(at+blockSize, f.Size)], data):]
	}
	m.rtCall("rt_memory_grown")
	m.rtCall("rt_set_limit", cfg.HeapLimit)
	m.setGuards()

	s := &scheduler{tasks: map[int64]*task{}, lastID: f.LastID, nextSlot: f.Next, slots: f.Slots, mainDone: f.Done, result: f.Result}
	for _, ft := range f.Tasks {
		t := &task{
			id: ft.ID, slot: ft.Slot, status: ft.Status, entry: ft.Entry, params: ft.Params,
			started: ft.Started, resumed: ft.Resumed, resumeVal: ft.ResumeVal, failure: ft.Failure, stack: ft.Stack,
			name: ft.Name, children: ft.Children, parent: ft.Parent, skip: ft.Skip, waiting: ft.Waiting,
		}
		t.until = ft.Until
		s.tasks[t.id] = t
		if t.id != f.Main && t.status != taskEnded {
			s.others++
		}
	}
	for _, ft := range f.Tasks {
		for _, id := range ft.Waiters {
			s.tasks[ft.ID].waiters = append(s.tasks[ft.ID].waiters, s.tasks[id])
		}
	}
	for _, id := range f.Ready {
		s.ready = append(s.ready, s.tasks[id])
	}
	for _, id := range f.Outside {
		s.outside = append(s.outside, s.tasks[id])
	}
	for _, slot := range f.Free {
		m.rtCall("rt_task_free", uint64(slot))
		s.slots = append(s.slots, slot)
	}
	m.flow.awaits = f.Awaits
	if cfg.Flow != nil && f.Stage != "" {
		cfg.Flow.Stage = f.Stage
	}
	s.main = s.tasks[f.Main]
	if s.main == nil {
		s.main = &task{id: f.Main, status: taskEnded}
	}
	m.sched = s
	return m, nil
}

// Resume runs a thawed program on, to its end or its next freeze.
func (m *Machine) Resume() (core.Value, error) {
	if m.sched == nil {
		return core.NewNull(), fmt.Errorf("nothing to resume: the machine was not thawed")
	}
	return m.loop()
}

// Where reads where the tasks of a program frozen on a module are, as
// core.Where does those the VM froze.
func Where(res *wasmgen.Result, state []byte) ([]core.Place, error) {
	var f frozen
	if err := json.Unmarshal(state, &f); err != nil {
		return nil, fmt.Errorf("not a frozen program: %v", err)
	}
	if f.Format != FreezeFormat {
		return nil, fmt.Errorf("a frozen program of format %q, not %q", f.Format, FreezeFormat)
	}
	ready := map[int64]bool{}
	for _, id := range f.Ready {
		ready[id] = true
	}
	m := &Machine{res: res}
	var places []core.Place
	for _, t := range f.Tasks {
		if t.Status == taskEnded && t.Failure == nil {
			continue
		}
		place := core.Place{Task: t.Name, Waiting: t.Waiting, Until: t.Until, Ready: ready[t.ID], Started: t.Started}
		if place.Task == "" {
			place.Task = fmt.Sprint(t.ID)
		}
		if t.Failure != nil {
			place.Failed = t.Failure.Message
		}
		if t.Started && t.Failure == nil {
			for _, frame := range m.frames(t.Stack, false) {
				place.Frames = append(place.Frames, core.PlaceFrame{Function: frame.Function, File: frame.File, Line: frame.Line, Column: frame.Column})
			}
		}
		places = append(places, place)
	}
	return places, nil
}

const blockSize = 1024

func zeros(b []byte) bool {
	for len(b) >= 8 {
		if binary.LittleEndian.Uint64(b) != 0 {
			return false
		}
		b = b[8:]
	}
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

var writers = sync.Pool{New: func() any {
	w, _ := flate.NewWriter(nil, flate.BestSpeed)
	return w
}}

package wasmrt

import (
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"

	"github.com/qoqiflow/qoqi/internal/core"
	"github.com/qoqiflow/qoqi/internal/natives"
	"github.com/qoqiflow/qoqi/internal/program"
	"github.com/qoqiflow/qoqi/internal/sqldb"
	"github.com/qoqiflow/qoqi/internal/wasmgen"
)

// The program of an instance of a flow, run for the runtime of flows
// (internal/flowrt, through its wasm.go).
//
// The runtime is given values of Go, never of the program's memory: what
// a step is given, what it returns, what a run ended with, copied out
// (natives.Value).
//
// A call of a step asks the host first ($step_ask): the OnStep hook may
// answer it, or say that the program calls the step itself. The hook may
// wait, for the step to come back (StepCall.Wait) or for the clock: it
// runs on a goroutine of its own meanwhile (hooks.go), and its task is
// unwound. Frozen, the task is at the call, and asks again once taken up.
// A stage tells the OnStage hook ($stage); the instance can be taken up
// from it (StartAtStage), from a frame made as the function's would be
// there.

type flowState struct {
	onStep  func(call *StepCall) (core.Value, bool, error)
	onStage func(name string) error
	queues  core.Queues
	open    func() (*sql.DB, sqldb.Kind, error)
	host    core.FlowHost
	remote  map[string]*natives.Context // the natives of steps run in another version, by key

	stage  *stageNow
	undos  []core.Undo
	awaits map[string][]int64
}

// stageNow is the stage being passed, while the OnStage hook runs.
type stageNow struct {
	fn, name string
	vals     []uint64
}

// stepCtx is the step a task runs, or one of the tasks it started does.
type stepCtx struct {
	key   string
	try   int
	given [][]byte
	fn    string

	// What a queue answered for the open step that runs, a value of the
	// program already: kept for the step, which reads it as it is
	kept    core.Value
	hasKept bool
}

// stepRun is a task that runs a step for the runtime of flows.
type stepRun struct {
	call *StepCall
	done func(result core.Value, err error) error
}

// StepCall is a call of a step, as the OnStep hook is asked about it.
type StepCall struct {
	name    string
	args    []core.Value
	once    bool
	byQueue bool

	m         *Machine
	elsewhere *wasmgen.Result  // the version it runs in, when not this one (RunIn)
	program   *program.Program // the program of that version
	task      *task
	given     bool
	result    core.Value
	err       error
}

func (c *StepCall) Name() string       { return c.name }
func (c *StepCall) Args() []core.Value { return c.args }
func (c *StepCall) Once() bool         { return c.once }
func (c *StepCall) ByQueue() bool      { return c.byQueue }

// Wait, from the OnStep hook, lets the task that calls the step wait until
// Give says what the step gave.
func (c *StepCall) Wait() (core.Value, error) {
	c.task = c.m.sched.running
	for !c.given {
		if err := c.m.hookPark(taskWaiting, 0); err != nil {
			return core.NewNull(), err
		}
	}
	// A retry may already be due when the store answers. In that case
	// there is no freeze/thaw to create a fresh StepCall for the next
	// attempt. Consume this answer exactly once.
	c.given = false
	return c.result, c.err
}

// Give says what the step gave, and lets the task that waits for it go on.
func (c *StepCall) Give(result core.Value, err error) {
	c.result, c.err, c.given = result, err, true
	if c.task != nil {
		c.m.wakeUp(c.m.sched, c.task)
	}
}

// RunIn has the step run in another version of the program, from the
// OnIdle hook, before RunStep: the newest, so that a step fixed there is
// fixed for every instance at its next attempt. Only a step of the same
// name and signature there is taken, and it runs in a machine of its own
// (RunStep); otherwise it runs where it was called, and RunIn says so.
func (c *StepCall) RunIn(prog *program.Program) bool {
	mod, err := ModuleOf(prog)
	if err != nil || mod == c.m.res {
		return false
	}
	i, ok := c.m.funcInfo(c.name)
	if !ok {
		return false
	}
	mine := c.m.res.Funcs[i]
	for _, f := range mod.Funcs {
		if f.Name == c.name && !f.Helper && f.Step && f.Signature == mine.Signature && f.Arity == mine.Arity && f.Once == mine.Once {
			c.elsewhere = mod
			c.program = prog
			return true
		}
	}
	return false
}

// ModuleOf is the module of a program for this runtime: made once, and
// kept with the program. The modules made last are kept too, by the hash
// of their program, places included, for the same version read again (a
// deploy of it again, a restart of the daemon). Not by its fingerprint:
// a module knows where its code was written, which the fingerprint of a
// version leaves out.
func ModuleOf(prog *program.Program) (*wasmgen.Result, error) {
	made, err := prog.Cached("wasm/"+RuntimeID(), func() (any, error) {
		key := ""
		if data, err := prog.Encode(); err == nil {
			sum := sha256.Sum256(data)
			key = hex.EncodeToString(sum[:])
		}
		if mod, ok := recent.get(key); ok {
			return mod, nil
		}
		base, err := HeapBase()
		if err != nil {
			return nil, err
		}
		mod, err := wasmgen.Generate(prog.IR, wasmgen.Options{HeapBase: base, Waits: Waits})
		if err == nil && key != "" {
			recent.put(key, mod)
		}
		return mod, err
	})
	if err != nil {
		return nil, err
	}
	return made.(*wasmgen.Result), nil
}

// ---- What the runtime of flows gives ----

func (m *Machine) SetOnStep(hook func(call *StepCall) (core.Value, bool, error)) {
	m.flow.onStep = hook
}
func (m *Machine) SetOnStage(hook func(name string) error) { m.flow.onStage = hook }
func (m *Machine) SetOnDraw(hook func(fresh core.Drawn) core.Drawn) {
	m.natives.Draw = hook
}
func (m *Machine) SetOnIdle(hook func() error) {
	m.cfg.OnIdle = func(*Machine) error { return hook() }
}
func (m *Machine) SetFlowHost(host core.FlowHost) {
	m.flow.host = host
	m.natives.FlowHost = host
}
func (m *Machine) SetQueues(queues core.Queues) {
	m.flow.queues = queues
}
func (m *Machine) SetStore(open func() (*sql.DB, sqldb.Kind, error)) {
	m.flow.open = open
	m.natives.Store = open
}
func (m *Machine) SetServed(name string) { m.natives.Served = name }
func (m *Machine) SetOutput(w io.Writer) {
	m.cfg.Out = w
	m.natives.Out = w
}

// ---- Values ----

// Out is a value of the program, as the runtime of flows is given it.
func (m *Machine) Out(v uint64) (core.Value, error) {
	return m.toGo(v, 0)
}

func (m *Machine) DataOf(v core.Value) ([]byte, error)         { return natives.DataOf(v) }
func (m *Machine) ValueOfData(data []byte) (core.Value, error) { return natives.ValueOfData(data) }

// outData is a value of the program as data, or an error for one that is
// not: a function.
func (m *Machine) outData(v uint64) (core.Value, []byte, error) {
	x, err := m.toGo(v, 0)
	if err != nil {
		return nil, nil, err
	}
	data, err := natives.DataOf(x)
	return x, data, err
}

// in is a value the runtime gave, in the program's memory.
func (m *Machine) in(v core.Value) uint64 {
	m.rtCall("rt_inhibit", 1)
	defer m.rtCall("rt_inhibit", 0)
	return m.fromGo(v)
}

// ---- From the hooks ----

// TakeUndos gives the undos noted by the step of a key, or, for "", by the
// flow's own tasks, and forgets them.
func (m *Machine) TakeUndos(from string) []core.Undo {
	var taken, left []core.Undo
	for _, u := range m.flow.undos {
		if u.From == from {
			taken = append(taken, u)
		} else {
			left = append(left, u)
		}
	}
	m.flow.undos = left
	return taken
}

// Awaited are the instances tasks wait for.
func (m *Machine) Awaited() []string {
	names := make([]string, 0, len(m.flow.awaits))
	for name := range m.flow.awaits {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Arrived wakes the tasks that wait for an instance that has ended.
func (m *Machine) Arrived(name string) {
	for _, id := range m.flow.awaits[name] {
		if t := m.sched.tasks[id]; t != nil {
			m.wakeUp(m.sched, t)
		}
	}
	delete(m.flow.awaits, name)
}

func (m *Machine) await(name string, id int64) {
	if m.flow.awaits == nil {
		m.flow.awaits = map[string][]int64{}
	}
	for _, have := range m.flow.awaits[name] {
		if have == id {
			return
		}
	}
	m.flow.awaits[name] = append(m.flow.awaits[name], id)
}

// Alone reports whether the task that has the turn is the program's only
// one.
func (m *Machine) Alone() bool {
	return m.sched.others == 0 && m.sched.running == m.sched.main
}

// TaskName is the name of the task that has the turn.
func (m *Machine) TaskName() string { return m.sched.running.name }

// InStep reports whether the task that has the turn runs a step.
func (m *Machine) InStep() bool { return m.sched.running.ctx != nil }

// StageData gives, from the OnStage hook, the variables alive at the
// stage, as data.
func (m *Machine) StageData() (map[string]json.RawMessage, error) {
	st := m.flow.stage
	if st == nil {
		return nil, fmt.Errorf("the variables of a stage are known as it is passed")
	}
	info, ok := m.res.Stages[st.fn][st.name]
	if !ok {
		return nil, fmt.Errorf("a stage passed in %s, which has none there", st.fn)
	}
	vars := make(map[string]json.RawMessage, len(info.Vars))
	for i, name := range info.Vars {
		x, err := m.toGo(st.vals[i], 0)
		if err != nil {
			return nil, fmt.Errorf("%s is not data: %v", name, err)
		}
		data, err := natives.KeptDataOf(x)
		if err != nil {
			return nil, fmt.Errorf("%s is not data: %v", name, err)
		}
		vars[name] = data
	}
	return vars, nil
}

// SleepUntil lets the task that asks wait, from the OnStep hook, until the
// clock reaches a moment.
func (m *Machine) SleepUntil(moment int64) error {
	for m.now() < moment {
		if err := m.hookPark(taskOutside, moment); err != nil {
			return err
		}
	}
	return nil
}

// AwaitUntil lets the task that asks wait, from the OnStep hook, until
// Arrived is told the name or the clock reaches until.
func (m *Machine) AwaitUntil(name string, until int64) error {
	me := m.sched.running.id
	m.await(name, me)
	err := m.hookPark(taskOutside, until)
	left := m.flow.awaits[name][:0]
	for _, id := range m.flow.awaits[name] {
		if id != me {
			left = append(left, id)
		}
	}
	if len(left) == 0 {
		delete(m.flow.awaits, name)
	} else {
		m.flow.awaits[name] = left
	}
	return err
}

// TakeStoreTx is the transaction of flow.store() of a step.
func (m *Machine) TakeStoreTx(key string) (*sql.Tx, bool) {
	if natives, ok := m.flow.remote[key]; ok {
		delete(m.flow.remote, key)
		return natives.TakeStoreTx(key)
	}
	return m.natives.TakeStoreTx(key)
}

// RunStep runs, from the OnIdle hook, a step a task waits for, in a task
// of its own. done is told what came of it; an error it returns ends the
// program.
func (m *Machine) RunStep(call *StepCall, key string, attempt int, done func(result core.Value, err error) error) {
	s := m.sched
	slot := s.slot()
	s.lastID++
	params := []uint64{nullBits}
	m.rtCall("rt_inhibit", 1)
	roots := m.rtCall("rt_new_array", uint64(len(call.args)))
	for _, a := range call.args {
		v := m.fromGo(a)
		m.rtCall("rt_push", roots, v)
		params = append(params, v)
	}
	m.rtCall("rt_inhibit", 0)
	// Its arguments are in no frame until it starts: the task holds them
	m.rtCall("rt_task_new", uint64(slot), roots)
	t := &task{
		id: s.lastID, slot: slot, status: taskReady, entry: call.name, params: params, name: "step " + key,
		step: &stepRun{call: call, done: done}, ctx: &stepCtx{key: key, try: attempt, given: core.GivenOf(call.args), fn: call.name},
	}
	s.tasks[t.id] = t
	s.others++
	s.ready = append(s.ready, t)
}

// stepEnded is a step run for the runtime that has ended: what came of it
// is the runtime's.
func (m *Machine) stepEnded(s *scheduler, t *task, result uint64, err error) error {
	v := core.NewNull()
	if err == nil {
		v, err = m.Out(result)
	}
	fatal := t.step.done(v, err)
	m.ended(s, t, nil)
	return fatal
}

// stepContext is the step the natives run for: that of the task.
func (m *Machine) stepContext(t *task) {
	if t != nil && t.ctx != nil {
		m.natives.Step = natives.Step{Key: t.ctx.key, Try: t.ctx.try, Given: t.ctx.given}
		return
	}
	m.natives.Step = natives.Step{}
}

// ---- Starting ----

func (m *Machine) funcInfo(name string) (int, bool) {
	for i, f := range m.res.Funcs {
		if f.Name == name && !f.Helper {
			return i, true
		}
	}
	return -1, false
}

func (m *Machine) startArgs(function string, args [][]byte) ([]uint64, error) {
	i, ok := m.funcInfo(function)
	if !ok {
		return nil, fmt.Errorf("the program has no function %s", function)
	}
	if want := m.res.Funcs[i].Arity; want != len(args) {
		return nil, fmt.Errorf("%s takes %d arguments, not %d", function, want, len(args))
	}
	params := []uint64{nullBits}
	m.rtCall("rt_inhibit", 1)
	defer m.rtCall("rt_inhibit", 0)
	for _, data := range args {
		v, err := natives.ValueOfData(data)
		if err != nil {
			return nil, err
		}
		params = append(params, m.fromGo(v))
	}
	return params, nil
}

// Start runs a function with the arguments given as data, to its end.
func (m *Machine) Start(function string, args ...[]byte) (core.Value, error) {
	params, err := m.startArgs(function, args)
	if err != nil {
		return core.NewNull(), err
	}
	return m.schedule(function, params[1:])
}

// StartStep runs a step on its own, std.flow.key and attempt giving key
// and attempt: an undo of a flow that is ending.
func (m *Machine) StartStep(step, key string, attempt int, args ...[]byte) (core.Value, error) {
	params, err := m.startArgs(step, args)
	if err != nil {
		return core.NewNull(), err
	}
	i, _ := m.funcInfo(step)
	ctx := &stepCtx{key: key, try: attempt, fn: step}
	if m.res.Funcs[i].ByQueue {
		ctx.given = args
	}
	m.newScheduler(step, params[1:]).main.ctx = ctx
	return m.loop()
}

// StartAtStage runs a function from one of its stages, its variables
// given as data: a frame is made as the function's would be at the call
// that passes the stage, and rewound.
func (m *Machine) StartAtStage(function, stage string, vars map[string]json.RawMessage) (core.Value, error) {
	info, ok := m.res.Stages[function][stage]
	if !ok {
		return core.NewNull(), fmt.Errorf("%s has no stage %s", function, stage)
	}
	n := info.FrameSize/8 - 1
	words := make([]uint64, n+1)
	for i := 0; i < n; i++ {
		words[i] = nullBits
	}
	words[n] = uint64(info.Case)
	m.rtCall("rt_inhibit", 1)
	for _, l := range info.CellLocals {
		words[l] = m.rtCall("rt_new_cell", nullBits)
	}
	for _, name := range info.Vars {
		data, ok := vars[name]
		if !ok {
			m.rtCall("rt_inhibit", 0)
			return core.NewNull(), fmt.Errorf("stage %s of %s has %s, which is not given", stage, function, name)
		}
		v, err := natives.ValueOfData(data)
		if err != nil {
			m.rtCall("rt_inhibit", 0)
			return core.NewNull(), fmt.Errorf("%s: %v", name, err)
		}
		bits := m.fromGo(v)
		if info.Cells[name] {
			bits = m.rtCall("rt_new_cell", bits)
		}
		words[info.Locals[name]] = bits
	}
	s := m.newScheduler(function, nil)
	at := uint32(m.rtCall("rt_frame_push", uint64(info.FrameSize)))
	frame := make([]byte, 8*len(words))
	for i, w := range words {
		binary.LittleEndian.PutUint64(frame[8*i:], w)
	}
	m.mem.Write(at, frame)
	m.rtCall("rt_task_save", 0)
	m.rtCall("rt_inhibit", 0)
	s.main.started, s.main.skip = true, true
	// The entry takes its parameters; rewound, it is given zeros
	i, _ := m.funcInfo(function)
	s.main.params = make([]uint64, m.res.Funcs[i].Arity+1)
	return m.loop()
}

// ---- Host functions ----

// flowFunction is what a host function of flows does, or nil.
func (m *Machine) flowFunction(name string) func(args []uint64) uint64 {
	switch name {
	case "$step_ask":
		return m.stepAsk
	case "$step_answer":
		return func(args []uint64) uint64 {
			t := m.sched.running
			v := t.answer
			t.answer = core.NewNull()
			return m.in(v)
		}
	case "$stage":
		return m.stagePassed
	case "std.flow.watchInstance":
		return func(args []uint64) uint64 {
			m.await(m.stringAt(args[0]), m.sched.running.id)
			return nullBits
		}
	case "std.flow.noteUndo":
		return func(args []uint64) uint64 {
			step, ok := m.stepOf(args[0])
			if !ok {
				m.fail(kindLibrary, "flow.undo is given a step fn, which the runtime runs as a step")
				return 0
			}
			_, argument, err := m.outData(args[1])
			if err != nil {
				m.fail(kindLibrary, fmt.Sprintf("what flow.undo gives its step is data: %v", err))
				return 0
			}
			from := ""
			if ctx := m.sched.running.ctx; ctx != nil {
				from = ctx.key
			}
			m.flow.undos = append(m.flow.undos, core.Undo{Step: step, Argument: argument, From: from})
			return nullBits
		}
	case "std.flow.deliver", "std.flow.deliverUndone":
		return m.deliver
	case "std.flow.deliverOpen":
		return m.deliverOpen
	case "std.flow.stepName":
		return func(args []uint64) uint64 {
			step, ok := m.stepOf(args[0])
			if !ok {
				m.fail(kindLibrary, "what undoes a step of a queue is a step fn")
				return 0
			}
			return m.newString(step)
		}
	case "std.flow.answerKept":
		return func(args []uint64) uint64 {
			if ctx := m.sched.running.ctx; ctx != nil && ctx.hasKept {
				return trueBits
			}
			return falseBits
		}
	case "std.flow.keptAnswer":
		return func(args []uint64) uint64 {
			ctx := m.sched.running.ctx
			if ctx == nil || !ctx.hasKept {
				return nullBits
			}
			kept := ctx.kept
			ctx.kept, ctx.hasKept = core.NewNull(), false
			return m.in(kept)
		}
	}
	return nil
}

// stepOf is the name of the step a function value is, if it is one.
func (m *Machine) stepOf(fn uint64) (string, bool) {
	if fn&kindMask != kindHeap || m.byteAt(uint32(fn&payloadMask)) != tFunc {
		return "", false
	}
	i := m.u32(uint32(fn&payloadMask) + 8)
	if int(i) >= len(m.res.Funcs) || !m.res.Funcs[i].Step {
		return "", false
	}
	return m.res.Funcs[i].Name, true
}

// stepAsk is the call of a step: the OnStep hook is asked first. It gives
// true when the hook answered, $step_answer then giving what it said.
func (m *Machine) stepAsk(args []uint64) uint64 {
	t := m.sched.running
	if m.flow.onStep == nil {
		return falseBits
	}
	var call *StepCall
	if t.hook == nil {
		name := m.stringAt(args[0])
		vals := make([]core.Value, len(args)-1)
		for i, a := range args[1:] {
			v, _, err := m.outData(a)
			if err != nil {
				// Not data, and not for the runtime: the program calls it
				return falseBits
			}
			vals[i] = v
		}
		call = &StepCall{name: name, args: vals, m: m}
		if i, ok := m.funcInfo(name); ok {
			call.once, call.byQueue = m.res.Funcs[i].Once, m.res.Funcs[i].ByQueue
		}
	}
	ev := m.runHook(t, func() hookEvent {
		v, answered, err := m.flow.onStep(call)
		return hookEvent{result: v, answered: answered, err: err}
	})
	if ev.park {
		return m.parked(t, ev, "step")
	}
	if ev.err != nil {
		m.raise(ev.err)
		return 0
	}
	if !ev.answered {
		return falseBits
	}
	t.answer = ev.result
	return trueBits
}

// stagePassed is `stage name;`: the OnStage hook is told.
func (m *Machine) stagePassed(args []uint64) uint64 {
	t := m.sched.running
	if t.skip {
		// Taken up from this stage: it was passed already
		t.skip = false
		return nullBits
	}
	if m.flow.onStage == nil {
		return nullBits
	}
	name := m.stringAt(args[0])
	m.flow.stage = &stageNow{name: name, fn: m.stringAt(args[1]), vals: args[2:]}
	ev := m.runHook(t, func() hookEvent { return hookEvent{err: m.flow.onStage(name)} })
	if ev.park {
		return m.parked(t, ev, "stage")
	}
	m.flow.stage = nil
	if ev.err != nil {
		m.raise(ev.err)
		return 0
	}
	return nullBits
}

// deliver sends the step that runs to its queue, and gives what the
// application answered: std.flow.deliver, and deliverUndone, whose fourth
// argument is the step that undoes it.
func (m *Machine) deliver(args []uint64) uint64 {
	t := m.sched.running
	var d core.Delivery
	var once bool
	if t.hook == nil {
		queue, params := m.stringAt(args[0]), m.stringAt(args[1])
		within := unboxInt(args[2])
		undo := ""
		if len(args) > 3 {
			step, ok := m.stepOf(args[3])
			if !ok {
				m.fail(kindLibrary, "what undoes a step of a queue is a step fn")
				return 0
			}
			undo = step
		}
		ctx := t.ctx
		if ctx == nil {
			m.fail(kindOther, fmt.Sprintf("a step of the queue %s is carried out for a flow, by qoqi serve", queue))
			return 0
		}
		i, _ := m.funcInfo(ctx.fn)
		info := m.res.Funcs[i]
		name := ctx.fn[strings.LastIndex(ctx.fn, ".")+1:]
		if m.flow.queues == nil {
			m.raise(&core.Stop{Reason: fmt.Errorf("%s is carried out by the queue %s, which nothing serves here: a trial replaces it, trial.replace(%s, ...)", name, queue, name)})
			return 0
		}
		if within <= 0 {
			m.fail(kindOther, fmt.Sprintf("%s may take %d milliseconds: within is more than nothing", name, within))
			return 0
		}
		var names []string
		if params != "" {
			names = strings.Split(params, ",")
		}
		if len(names) != info.Arity || len(ctx.given) != info.Arity {
			m.fail(kindOther, fmt.Sprintf("%s is sent with %d parameters, and takes %d", name, len(names), info.Arity))
			return 0
		}
		var body strings.Builder
		body.WriteByte('{')
		for i, param := range names {
			if ctx.given[i] == nil {
				m.fail(kindOther, fmt.Sprintf("what %s is given is data: %s is not", name, param))
				return 0
			}
			if i > 0 {
				body.WriteByte(',')
			}
			key, _ := json.Marshal(param)
			body.Write(key)
			body.WriteByte(':')
			body.Write(ctx.given[i])
		}
		body.WriteByte('}')
		once = info.Once
		d = core.Delivery{
			Queue: queue, Step: name, Shape: core.StepShape(name, info.Signature),
			Key: ctx.key, Attempt: ctx.try, Within: within, Settled: once, Undo: undo, Args: json.RawMessage(body.String()),
		}
	}
	ev := m.sendToQueue(t, d, once)
	if ev.park {
		return m.parked(t, ev, "step")
	}
	if ev.err != nil {
		m.raise(ev.err)
		return 0
	}
	return m.in(ev.result)
}

// sendToQueue sends a step to its queue, and gives what the application
// answered, as a value of the program.
func (m *Machine) sendToQueue(t *task, d core.Delivery, once bool) hookEvent {
	return m.runHook(t, func() hookEvent {
		var answer core.Answer
		if err := m.blocking(func() { answer = m.flow.queues.Deliver(d) }); err != nil {
			return hookEvent{err: err}
		}
		switch answer.Outcome {
		case core.Working:
			return hookEvent{err: &core.WorkingError{Until: answer.Until}}
		case core.Held:
			return hookEvent{err: &core.HeldError{Reason: answer.Reason, After: answer.After}}
		}
		data, undos, retry, err := core.Settle(d.Step, once, answer, d.Undo, d.Key)
		switch {
		case err != nil:
			return hookEvent{err: err}
		case retry != nil:
			return hookEvent{err: retry}
		}
		v, err := natives.ValueOfData(data)
		if err != nil {
			return hookEvent{err: fmt.Errorf("what the application answered for %s: %v", d.Step, err)}
		}
		m.flow.undos = append(m.flow.undos, undos...)
		return hookEvent{result: v}
	})
}

// deliverOpen sends an open step to a queue, its carrier std.flow.Queue:
// std.flow.deliverOpen(queue, step, params, within), params the names of
// what the step is given, in order. What it was given goes as a step by
// a queue goes, the carrier its call gave left out; what the application
// answered is kept for the step, which reads it with keptAnswer. Its
// shape is that of the same step declared with its queue, as qoqi gen
// writes it: the carrier is not in its signature.
func (m *Machine) deliverOpen(args []uint64) uint64 {
	t := m.sched.running
	var d core.Delivery
	var once bool
	if t.hook == nil {
		queue, name, params := m.stringAt(args[0]), m.stringAt(args[1]), m.stringAt(args[2])
		within, undo := unboxInt(args[3]), m.stringAt(args[4])
		ctx := t.ctx
		if ctx == nil {
			m.fail(kindOther, fmt.Sprintf("a step of the queue %s is carried out for a flow, by qoqi serve", queue))
			return 0
		}
		if m.flow.queues == nil {
			m.raise(&core.Stop{Reason: fmt.Errorf("%s is carried out by the queue %s, which nothing serves here: a trial replaces it, trial.replace(\"%s\", ...)", name, queue, name)})
			return 0
		}
		if within <= 0 {
			m.fail(kindOther, fmt.Sprintf("%s may take %d milliseconds: within is more than nothing", name, within))
			return 0
		}
		var names []string
		if params != "" {
			names = strings.Split(params, ",")
		}
		if len(ctx.given) != len(names)+1 {
			m.fail(kindOther, fmt.Sprintf("%s is sent with %d parameters, and takes %d", name, len(names), len(ctx.given)-1))
			return 0
		}
		var body strings.Builder
		body.WriteByte('{')
		for i, param := range names {
			if ctx.given[i] == nil {
				m.fail(kindOther, fmt.Sprintf("what %s is given is data: %s is not", name, param))
				return 0
			}
			if i > 0 {
				body.WriteByte(',')
			}
			key, _ := json.Marshal(param)
			body.Write(key)
			body.WriteByte(':')
			body.Write(ctx.given[i])
		}
		body.WriteByte('}')
		i, _ := m.funcInfo(ctx.fn)
		info := m.res.Funcs[i]
		once = info.Once
		d = core.Delivery{
			Queue: queue, Step: name, Shape: core.StepShape(name, program.WithoutCarrier(info.Signature)),
			Key: ctx.key, Attempt: ctx.try, Within: within, Settled: once, Undo: undo, Args: json.RawMessage(body.String()),
		}
	}
	ev := m.sendToQueue(t, d, once)
	if ev.park {
		return m.parked(t, ev, "step")
	}
	if ev.err != nil {
		m.raise(ev.err)
		return 0
	}
	if ctx := t.ctx; ctx != nil {
		ctx.kept, ctx.hasKept = ev.result, true
	}
	return nullBits
}

// runElsewhere runs a step in the version RunIn chose, in a machine of its
// own, while the other tasks wait: what it gives, as the runtime is given
// it.
func (m *Machine) runElsewhere(t *task) (core.Value, error) {
	call, ctx := t.step.call, t.ctx
	args := make([][]byte, len(call.args))
	for i, a := range call.args {
		data, err := natives.DataOf(a)
		if err != nil {
			return core.NewNull(), fmt.Errorf("what %s is given is data: %v", call.name, err)
		}
		args[i] = data
	}
	nat := natives.NewContext()
	nat.Args, nat.Program, nat.In = m.natives.Args, m.natives.Program, m.natives.In
	w, err := New(m.ctx, call.elsewhere, Config{Out: m.cfg.Out, Natives: nat, Program: call.program, Flow: m.cfg.Flow, SourceLine: call.program.SourceLine, HeapLimit: m.cfg.HeapLimit})
	if err != nil {
		return core.NewNull(), err
	}
	defer w.Close()
	if m.clock != nil {
		w.SetClock(m.clock)
	}
	if m.flow.open != nil {
		w.SetStore(m.flow.open)
	}
	w.SetServed(m.natives.Served)
	if m.flow.host != nil {
		w.SetFlowHost(m.flow.host)
	}
	if m.flow.queues != nil {
		w.SetQueues(m.flow.queues)
	}
	result, err := w.StartStep(call.name, ctx.key, ctx.try, args...)
	m.flow.undos = append(m.flow.undos, w.TakeUndos(ctx.key)...)
	if m.flow.remote == nil {
		m.flow.remote = map[string]*natives.Context{}
	}
	m.flow.remote[ctx.key] = nat
	return result, err
}

// recent are the modules made last, by the fingerprint of their program:
// a few, the oldest let go.
var recent = &recentModules{keep: 16}

type recentModules struct {
	mu    sync.Mutex
	keep  int
	order []string
	byKey map[string]*wasmgen.Result
}

func (c *recentModules) get(key string) (*wasmgen.Result, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	mod, ok := c.byKey[key]
	return mod, ok
}

func (c *recentModules) put(key string, mod *wasmgen.Result) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byKey == nil {
		c.byKey = map[string]*wasmgen.Result{}
	}
	if _, ok := c.byKey[key]; ok {
		return
	}
	c.byKey[key] = mod
	c.order = append(c.order, key)
	if len(c.order) > c.keep {
		delete(c.byKey, c.order[0])
		c.order = c.order[1:]
	}
}

// Package flowtest gives std.flow its trials: an instance of a flow run by
// the test that makes it, in a machine of its own, on a store in memory
// and a clock that only moves when the test moves it (see flow.test in
// std.flow, and docs/flow.md, "Testing a flow").
//
// The instance runs the program again, in another machine. A step
// the test replaced is called back in the test's machine; what crosses
// between the two is data, as what a step is given and returns always is.
package flowtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/qoqiflow/qoqi/internal/core"
	"github.com/qoqiflow/qoqi/internal/flowrt"
	"github.com/qoqiflow/qoqi/internal/program"
)

// trial is one instance under test.
type trial struct {
	prog   *program.Program
	out    io.Writer
	flow   string
	fields []byte

	replaced map[string]stepFn // step -> a function of the test's machine
	store    *flowrt.Memory
	rt       *flowrt.Runtime
	now      int64

	calls    map[string]int
	onceRuns map[string]int // by key: the runs of steps never run twice
}

// stepFn is a function of the test's machine that stands for a step: it
// is given the step's arguments as data, and gives what it returned as
// data, and what it noted with flow.undo.
type stepFn func(given [][]byte) ([]byte, []core.Undo, error)

const trialID = "trial"

// trialHooks is where the addresses of a trial's inboxes are.
const trialHooks = "https://hooks.test"

var (
	mu     sync.Mutex
	trials = map[any]map[int64]*trial{}
	last   int64
)

// register keeps a trial for the machine of the test (host).
func register(host any, t *trial) int64 {
	mu.Lock()
	defer mu.Unlock()
	last++
	if trials[host] == nil {
		trials[host] = map[int64]*trial{}
	}
	trials[host][last] = t
	return last
}

// Release forgets the trials of a machine done with (a *core.VM or a
// *wasmrt.Machine): a process that runs tests again and again, as the
// daemon does for its console, keeps none.
func Release(host any) {
	mu.Lock()
	defer mu.Unlock()
	delete(trials, host)
}

func find(c caller, i int) (*trial, error) {
	id, err := c.int(i)
	if err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	t := trials[c.key()][id]
	if t == nil {
		return nil, fmt.Errorf("no trial %d", id)
	}
	return t, nil
}

// newTrial makes a trial and starts its instance, the store failing at
// the write given (0 for none).
func newTrial(prog *program.Program, out io.Writer, flow string, fields []byte, replaced map[string]stepFn, failAt int) (*trial, error) {
	if out == nil {
		out = io.Discard
	}
	t := &trial{
		prog: prog, out: out, flow: flow, fields: fields,
		replaced: map[string]stepFn{}, store: flowrt.NewMemory(),
		now: time.Now().UnixMilli(), calls: map[string]int{}, onceRuns: map[string]int{},
	}
	for k, v := range replaced {
		t.replaced[k] = v
	}
	t.rt = flowrt.New(prog, t.store, out)
	t.rt.Now = func() int64 { return t.now }
	// The address of an inbox, the same in every run of a scenario
	t.rt.HookBase = trialHooks
	t.rt.NewToken = func(instance, inbox string) string { return "trial-" + inbox }
	t.rt.Ran = func(step, key string, once bool) {
		t.calls[step]++
		if once {
			t.onceRuns[key]++
		}
	}
	t.rt.Replace = map[string]func(m flowrt.Machine, args []core.Value) (core.Value, []core.Undo, error){}
	for name := range t.replaced {
		t.replace(name)
	}
	t.store.FailAt = failAt
	if _, err := t.rt.Start(trialID, flow, fields); err != nil {
		if !errors.Is(err, flowrt.ErrCrash) {
			return nil, err
		}
		// Stopped as it was being made: whoever started it starts it again
		t.store.FailAt = 0
		if _, err := t.rt.Start(trialID, flow, fields); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// replace gives the runtime the function that stands for a step: called
// in the test's machine, on the step's arguments made over as data there.
// What it gives flow.undo is the step's.
func (t *trial) replace(step string) {
	t.rt.Replace[step] = func(m flowrt.Machine, args []core.Value) (core.Value, []core.Undo, error) {
		given := make([][]byte, len(args))
		for i, arg := range args {
			data, err := m.DataOf(arg)
			if err != nil {
				return core.NewNull(), nil, err
			}
			given[i] = data
		}
		result, undos, err := t.replaced[step](given)
		if err != nil {
			return core.NewNull(), nil, err
		}
		v, err := m.ValueOfData(result)
		return v, undos, err
	}
}

// run runs what is due until nothing is: a stop of the process is taken
// up at once, as a new process would.
func (t *trial) run() error {
	for rounds := 0; rounds < 100000; rounds++ {
		n, err := t.rt.RunDue()
		if errors.Is(err, flowrt.ErrCrash) {
			t.store.FailAt = 0
			continue
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
	}
	return fmt.Errorf("the trial's instance did not settle")
}

func (t *trial) instance() *flowrt.Instance {
	inst, _, _ := t.store.Get(trialID)
	return inst
}

// caller is the machine of the test that called a native of the trials,
// with its arguments: the VM's, or the WebAssembly backend's (wasm.go).
type caller interface {
	key() any // what the machine's trials are kept under
	program() (*program.Program, error)
	output() io.Writer
	int(i int) (int64, error)
	string(i int) (string, error)
	data(i int) ([]byte, error)
	// function is the function of the program the i-th argument is,
	// given by itself; standIn holds it as what stands for a step
	function(i int) (string, bool)
	standIn(i int) (stepFn, bool)
}

// data is what a native gives as data, made a value of the test's
// machine: a native gives nil, an int64 or data.
type data []byte

// openCopies are the steps the program made of the open step of that
// name, one for each type of carrier its calls give: personalize is
// main.personalize$std.llm.Model, main.personalize$std.flow.Queue.
func openCopies(prog *program.Program, name string) []string {
	var copies []string
	for fn, info := range prog.Manifest.Functions {
		base, _, made := strings.Cut(fn, "$")
		if !made || !info.Step {
			continue
		}
		if base == name || strings.HasSuffix(base, "."+name) {
			copies = append(copies, fn)
		}
	}
	sort.Strings(copies)
	return copies
}

// withoutCarrier is what stands for an open step: given what the step
// is given, without the carrier its call gave last.
func withoutCarrier(fn stepFn) stepFn {
	return func(given [][]byte) ([]byte, []core.Undo, error) {
		if len(given) > 0 {
			given = given[:len(given)-1]
		}
		return fn(given)
	}
}

// stepName is the name of the step a function value is.
func stepName(c caller, i int) (string, error) {
	name, ok := c.function(i)
	if !ok {
		return "", fmt.Errorf("a step is given by itself, as in trial.replace(charge, ...)")
	}
	return name, nil
}

// trialNative is a native of the trials (std.flow.trial...).
type trialNative struct {
	arity int
	fn    func(c caller) (any, error)
}

var trialNatives = map[string]trialNative{
	"trialStart": {1, func(c caller) (any, error) {
		fields, err := c.data(0)
		if err != nil {
			return nil, fmt.Errorf("the instance of a trial is data: %v", err)
		}
		flow, err := typeOf(fields)
		if err != nil {
			return nil, err
		}
		prog, err := c.program()
		if err != nil {
			return nil, err
		}
		t, err := newTrial(prog, c.output(), flow, fields, nil, 0)
		if err != nil {
			return nil, err
		}
		return register(c.key(), t), nil
	}},
	"trialReplace": {3, func(c caller) (any, error) {
		t, err := find(c, 0)
		if err != nil {
			return nil, err
		}
		fn, ok := c.standIn(2)
		if _, named := c.function(1); !named {
			// An open step, by its name: trial.replace("personalize", ...)
			// stands for it whatever carries it out
			name, err := c.string(1)
			if err != nil {
				return nil, fmt.Errorf("a step is given by itself, as in trial.replace(charge, ...), or an open step by its name, trial.replace(\"personalize\", ...)")
			}
			if !ok {
				return nil, fmt.Errorf("what stands for %s is a function", name)
			}
			copies := openCopies(t.prog, name)
			if len(copies) == 0 {
				return nil, fmt.Errorf("the program calls no open step named %s", name)
			}
			for _, step := range copies {
				t.replaced[step] = withoutCarrier(fn)
				t.replace(step)
			}
			return nil, nil
		}
		step, err := stepName(c, 1)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("what stands for %s is a function", step)
		}
		t.replaced[step] = fn
		t.replace(step)
		return nil, nil
	}},
	"trialGo": {1, func(c caller) (any, error) {
		t, err := find(c, 0)
		if err != nil {
			return nil, err
		}
		return nil, t.run()
	}},
	"trialAdvance": {2, func(c caller) (any, error) {
		t, err := find(c, 0)
		if err != nil {
			return nil, err
		}
		ms, err := c.int(1)
		if err != nil {
			return nil, err
		}
		if ms < 0 {
			return nil, fmt.Errorf("a trial's clock goes forward, not by %d", ms)
		}
		return nil, flowrt.Pass(t.store, &t.now, ms, t.run)
	}},
	"trialCancel": {2, func(c caller) (any, error) {
		t, err := find(c, 0)
		if err != nil {
			return nil, err
		}
		reason, err := c.string(1)
		if err != nil {
			return nil, err
		}
		err = t.rt.Cancel(trialID, reason)
		if errors.Is(err, flowrt.ErrCrash) {
			// Stopped as it was asked: whoever asked asks again
			t.store.FailAt = 0
			err = t.rt.Cancel(trialID, reason)
		}
		if err != nil {
			return nil, err
		}
		return nil, t.run()
	}},
	"trialSend": {3, func(c caller) (any, error) {
		t, err := find(c, 0)
		if err != nil {
			return nil, err
		}
		inbox, err := c.string(1)
		if err != nil {
			return nil, err
		}
		message, err := c.data(2)
		if err != nil {
			return nil, fmt.Errorf("a message is data: %v", err)
		}
		if _, err := t.rt.Send(trialID, inbox, "", message); err != nil {
			return nil, err
		}
		return nil, t.run()
	}},
	"trialURL": {2, func(c caller) (any, error) {
		t, err := find(c, 0)
		if err != nil {
			return nil, err
		}
		inbox, err := c.string(1)
		if err != nil {
			return nil, err
		}
		url, ok := t.rt.Hooks(trialID)[inbox]
		if !ok {
			return nil, nil
		}
		return data(quoted(url)), nil
	}},
	"trialCall": {3, func(c caller) (any, error) {
		t, err := find(c, 0)
		if err != nil {
			return nil, err
		}
		url, err := c.string(1)
		if err != nil {
			return nil, err
		}
		message, err := c.data(2)
		if err != nil {
			return nil, fmt.Errorf("a message is data: %v", err)
		}
		token, ok := strings.CutPrefix(url, trialHooks+flowrt.HookPath)
		if !ok {
			return int64(http.StatusNotFound), nil
		}
		_, err = t.rt.Call(token, "", message)
		status := flowrt.CallStatus(err)
		if status == http.StatusInternalServerError {
			return nil, err
		}
		return int64(status), t.run()
	}},
	"trialCalls": {2, func(c caller) (any, error) {
		t, err := find(c, 0)
		if err != nil {
			return nil, err
		}
		if _, named := c.function(1); !named {
			// An open step, by its name: its calls whatever carried them out
			if name, err := c.string(1); err == nil {
				calls := 0
				for _, step := range openCopies(t.prog, name) {
					calls += t.calls[step]
				}
				return int64(calls), nil
			}
		}
		step, err := stepName(c, 1)
		if err != nil {
			return nil, err
		}
		return int64(t.calls[step]), nil
	}},
	"trialResult": {1, func(c caller) (any, error) {
		t, err := find(c, 0)
		if err != nil {
			return nil, err
		}
		inst := t.instance()
		if inst == nil || inst.Status != flowrt.Done {
			return nil, nil
		}
		return data(inst.Result), nil
	}},
	"trialStatus": {1, func(c caller) (any, error) {
		t, err := find(c, 0)
		if err != nil {
			return nil, err
		}
		return data(quoted(string(t.instance().Status))), nil
	}},
	"trialStopped": {1, func(c caller) (any, error) {
		t, err := find(c, 0)
		if err != nil {
			return nil, err
		}
		inst := t.instance()
		if inst.Status != flowrt.Stopped {
			return nil, nil
		}
		return data(quoted(inst.Stopped)), nil
	}},
	"trialWrites": {1, func(c caller) (any, error) {
		t, err := find(c, 0)
		if err != nil {
			return nil, err
		}
		return int64(t.store.Writes()), nil
	}},
	"trialCopy": {2, func(c caller) (any, error) {
		t, err := find(c, 0)
		if err != nil {
			return nil, err
		}
		failAt, err := c.int(1)
		if err != nil {
			return nil, err
		}
		copied, err := newTrial(t.prog, t.out, t.flow, t.fields, t.replaced, int(failAt))
		if err != nil {
			return nil, err
		}
		return register(c.key(), copied), nil
	}},
	"trialCompare": {3, func(c caller) (any, error) {
		clean, err := find(c, 0)
		if err != nil {
			return nil, err
		}
		other, err := find(c, 1)
		if err != nil {
			return nil, err
		}
		write, _ := c.int(2)
		if wrong := compare(clean, other); wrong != "" {
			return data(quoted(fmt.Sprintf("stopped at write %d of %d: %s", write, clean.store.Writes(), wrong))), nil
		}
		return nil, nil
	}},
}

// compare says how a trial stopped along the way ended otherwise than one
// that was not, or "".
func compare(clean, other *trial) string {
	a, b := clean.instance(), other.instance()
	if a.Status != b.Status {
		return fmt.Sprintf("it is %s, and %s without the stop", b.Status, a.Status)
	}
	if string(a.Result) != string(b.Result) {
		return fmt.Sprintf("it gave %s, and %s without the stop", b.Result, a.Result)
	}
	if a.Stopped != b.Stopped {
		return fmt.Sprintf("it stopped with %q, and %q without the stop", b.Stopped, a.Stopped)
	}
	var twice []string
	for key, n := range other.onceRuns {
		if n > 1 {
			twice = append(twice, fmt.Sprintf("%s ran %d times", key[strings.LastIndex(key, ":")+1:], n))
		}
	}
	sort.Strings(twice)
	if len(twice) > 0 {
		return "a step never run twice ran twice: " + strings.Join(twice, ", ")
	}
	return ""
}

// typeOf is the flow an instance is, from its data.
func typeOf(fields []byte) (string, error) {
	text := string(fields)
	const marker = `"$type":"`
	i := strings.Index(text, marker)
	if i < 0 {
		return "", fmt.Errorf("the instance of a trial is a struct that implements Flow")
	}
	rest := text[i+len(marker):]
	return rest[:strings.Index(rest, `"`)], nil
}

func quoted(s string) []byte {
	data, _ := json.Marshal(s)
	return data
}

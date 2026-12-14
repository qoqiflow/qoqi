package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/qoqiflow/qoqi/internal/natives"
)

// Delivery is a step as it leaves for its queue.
type Delivery struct {
	Queue   string
	Step    string // its name, as the application knows it
	Shape   string // its signature, as a digest: which handler answers it
	Key     string
	Attempt int
	Within  int64  // milliseconds it may take, from when it is sent
	Settled bool   // it returns a std.flow.Settled
	Undo    string // the step that undoes it, by its name in the program; "" for none
	Args    json.RawMessage

	// Reclaim is the attempt whose claim died with its process, and that
	// a person said did nothing: the application drops it, and acts
	Reclaim int

	// Token answers for the attempt, and Until is when it is given up:
	// drawn and written by the runtime before it leaves, or by the
	// queues when no runtime did
	Token string
	Until int64
}

// Outcome is what came of a delivery.
type Outcome int

const (
	// Answered: Value is what the step returns, and Undo, for a step
	// that names one, the argument of its undo.
	Answered Outcome = iota
	// Again: nothing was done, the application said so or the step never
	// arrived; it is sent again after After milliseconds, as its next
	// attempt.
	Again
	// Failed: the application's body went wrong, as a panic of a step.
	Failed
	// Uncertain: it may have arrived, and nothing says what came of it.
	// A plain step is sent again; a Settled one is Unknown.
	Uncertain
	// Unknown: the application acted, and cannot say how. A Settled step
	// is Unknown; a plain one stops its instance, for a person.
	Unknown
	// Working: the application is at it, and answers later, before
	// Until; the task that called waits for that, out of memory.
	Working
	// Held: it did not leave, or did not arrive: its queue is full,
	// paused or backing off. It leaves again after After milliseconds,
	// as the same attempt: an outage spends none.
	Held
	// Halt: something a person looks at stops the instance.
	Halt
)

// Answer is what a queue answered a delivery. Reason says why, for
// every outcome but Answered.
type Answer struct {
	Outcome Outcome
	Value   json.RawMessage
	Undo    json.RawMessage
	Reason  string
	After   int64
	Until   int64
}

// Queues sends steps to the queues that carry them out. Deliver is
// called without the turn: other tasks go on while it waits.
type Queues interface {
	Deliver(d Delivery) Answer
}

// WorkingError is a step the application answers later: it ends the
// step, for the runtime of flows to wait for the answer, until Until.
type WorkingError = natives.WorkingError

// HeldError is a step that did not leave for its queue, or did not
// arrive: the runtime of flows sends it again after After milliseconds,
// as the same attempt.
type HeldError = natives.HeldError

// SettledUnknown is std.flow.Settled.Unknown, as data.
const SettledUnknown = `{"$type": "std.flow.Settled.Unknown", "$variant": true}`

// Settle says what an answer of the application is to the flow, as what
// a step in Qoqi does would be: what the step returns, as data, with
// the undo it noted; a retry; or an error, which a Stop makes the
// instance's. name is the step's, settled says that it returns a
// Settled, undo names the step that undoes it, and key is its own.
//
// A value is given with an undo when the declaration names one, and is
// not an Err; with none otherwise. A Settled step whose answer is not a
// value, or not a value that fits, is Unknown: its body may have acted.
func Settle(name string, settled bool, a Answer, undo, key string) (data []byte, undos []Undo, retry *RetryError, err error) {
	switch a.Outcome {
	case Answered:
		if err := fits(name, a, undo); err != nil {
			if settled {
				return []byte(SettledUnknown), nil, nil, nil
			}
			return nil, nil, nil, err
		}
		if undo != "" && a.Undo != nil {
			undos = []Undo{{Step: undo, Argument: a.Undo, From: key}}
		}
		return a.Value, undos, nil, nil
	case Again:
		return nil, nil, &RetryError{Reason: a.Reason, After: a.After}, nil
	case Uncertain:
		if settled {
			return []byte(SettledUnknown), nil, nil, nil
		}
		return nil, nil, &RetryError{Reason: a.Reason, After: a.After}, nil
	case Failed:
		if settled {
			return []byte(SettledUnknown), nil, nil, nil
		}
		return nil, nil, nil, fmt.Errorf("%s failed in the application: %s", name, a.Reason)
	case Unknown:
		if settled {
			return []byte(SettledUnknown), nil, nil, nil
		}
		return nil, nil, nil, &Stop{Reason: fmt.Errorf("%s may have acted, and the application cannot say how: %s; once a person knows, qoqi answer gives what it did under %s, or --nothing", name, a.Reason, key)}
	}
	return nil, nil, nil, &Stop{Reason: fmt.Errorf("%s: %s", name, a.Reason)}
}

// fits says what is wrong with a value an application gave, and the
// undo it gave with it.
func fits(name string, a Answer, undo string) error {
	var tag struct {
		Type string `json:"$type"`
	}
	if a.Value == nil {
		return fmt.Errorf("the application gave %s no value", name)
	}
	if !json.Valid(a.Value) {
		return fmt.Errorf("what the application answered for %s is not JSON", name)
	}
	// Only an object has a $type: an array, a text, a number or null is a
	// value as well
	if strings.HasPrefix(strings.TrimSpace(string(a.Value)), "{") {
		if err := json.Unmarshal(a.Value, &tag); err != nil {
			return fmt.Errorf("what the application answered for %s is not JSON: %v", name, err)
		}
	}
	failed := tag.Type == "std.result.Result.Err"
	switch {
	case undo == "" && a.Undo != nil:
		return fmt.Errorf("the application gave %s an undo, and its declaration names none", name)
	case undo == "":
	case failed && a.Undo != nil:
		return fmt.Errorf("the application gave %s an undo with an Err: what was not done is not undone", name)
	case failed:
	case a.Undo == nil:
		return fmt.Errorf("the application gave %s no undo: its declaration names %s, given with every value that is not an Err", name, undo[strings.LastIndex(undo, ".")+1:])
	default:
		var undone json.RawMessage
		if err := json.Unmarshal(a.Undo, &undone); err != nil {
			return fmt.Errorf("the undo the application gave %s is not JSON: %v", name, err)
		}
	}
	return nil
}

// StepShape is the shape of a step, by its name and its signature: what
// says which handler of the application answers it. A step whose
// signature changed has another.
func StepShape(name, signature string) string {
	shape := sha256.Sum256([]byte(name + signature))
	return hex.EncodeToString(shape[:8])
}

// Undo is what flow.undo was given: a step, and the argument it will be
// called with, as data. From is the key of the step that noted it, ""
// when the flow's own tasks did.
type Undo struct {
	Step     string          `json:"step"`
	Argument json.RawMessage `json:"argument"`
	From     string          `json:"-"`
}

// FlowHost is the runtime of flows, as the program of an instance asks
// it about other instances: flow.start, and wait on what it gave.
type FlowHost = natives.FlowHost

// FlowContext belongs to one execution of an instance. Only the runtime
// of flows updates it, on the machine's turn. It grants no access to the
// store or to the queues.
type FlowContext struct {
	Program, Version string
	ID, Name, Parent string
	Stage            string
	Pass             int
	Cancellation     string // a reason already delivered to the program
	// Publish gives a trace record to the runtime; it answers whether an
	// observer took it, the program printing it on stderr otherwise
	Publish func(line, key string) bool
	// Total adds up the amounts of a measure the program's instances
	// traced since a time, in milliseconds
	Total func(name string, since int64) float64
}

// RetryError is a step that said flow.retry: it ends the step, unwound
// as the program ending would be, for the runtime of flows to run it
// again after a while.
type RetryError = natives.RetryError

// Drawn is a value the program drew without a step: the time, from
// std.time.now, or a random number, from std.random. A runtime of flows
// keeps what an instance drew since its stage, to give it back when the
// code after the stage runs again (see SetOnDraw).
type Drawn = natives.Drawn

// GivenOf is what a step is given, as data (natives.Step.Given): nil for
// an argument that is not.
func GivenOf(args []Value) [][]byte {
	given := make([][]byte, len(args))
	for i, a := range args {
		if data, err := natives.DataOf(a); err == nil {
			given[i] = data
		}
	}
	return given
}

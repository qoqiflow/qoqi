// Package natives is the part of the standard library that cannot be
// written in Qoqi: what needs the machine (files, the network, the clock,
// a database) or would be too slow written in it (searching a text). A
// module declares one with `extern fn`, and the function here with the
// same program-wide name provides it: `extern fn sqrt(x: Float) -> Float;`
// in std.math is "std.math.sqrt".
//
// The natives know nothing of the machine that runs the program. They are
// given values of Go (Value), copied from the program's by the machine,
// and their results are copied back; what they keep between calls (the
// servers they opened, the databases, what failed last) is in the Context
// of the program, which the machine makes. The WebAssembly backend
// (internal/wasmrt) calls them so.
//
// The type checker has verified the arguments against the declaration, but
// the natives check them again: what calls them may not have.
package natives

import (
	"bufio"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/qoqiflow/qoqi/internal/sqldb"
)

// Value is a value of the program, as the natives see it:
//
//	nil                null
//	bool, int64, float64, string
//	*Array             an array
//	*Object            a struct, a variant of an enum, or a plain object
//	*Func              a function, which the natives only look at
//	*Index             where the keys of a large dictionary are (std.dict)
type Value = any

// Array is an array of the program.
type Array struct{ Items []Value }

// Object is a value of a struct (Type its name), of a variant of an enum
// (Type "Enum.Variant", Variant true), or a plain object (Type ""): its
// fields in the order they were set.
type Object struct {
	Type    string
	Variant bool
	Keys    []string
	Values  []Value

	// Of is, of a value of a generic struct or enum that carries its type
	// arguments, the code of its type with them: "Box<Int>", and for
	// Option.Some(1) "Option<Int>". Empty otherwise.
	Of string
}

// Field is the value of a field, and whether there is one of that name.
func (o *Object) Field(name string) (Value, bool) {
	for i, k := range o.Keys {
		if k == name {
			return o.Values[i], true
		}
	}
	return nil, false
}

// Func is a function of the program: its name and its type as a cast
// descriptor ("fn(int)->string"), and whether it is a step of a flow.
type Func struct {
	Name      string
	Signature string
	Step      bool
	// Closure is a function that captured variables of the code around
	// it. Only a function without captures can be kept as data: it is
	// found again by its name and signature.
	Closure bool
}

// Index is the index of a dictionary: where each key is in its keys.
type Index struct{ At map[string]int32 }

// The range of an Int: 48 bits.
const (
	MaxInt = int64(1)<<47 - 1
	MinInt = -(int64(1) << 47)
)

// Strings is an array of texts.
func Strings(items []string) *Array {
	a := &Array{Items: make([]Value, len(items))}
	for i, s := range items {
		a.Items[i] = s
	}
	return a
}

// Ints is an array of whole numbers.
func Ints(items []int64) *Array {
	a := &Array{Items: make([]Value, len(items))}
	for i, n := range items {
		a.Items[i] = n
	}
	return a
}

// Table is an array of arrays of texts: the rows of a table.
func Table(rows [][]string) *Array {
	a := &Array{Items: make([]Value, len(rows))}
	for i, row := range rows {
		a.Items[i] = Strings(row)
	}
	return a
}

// ---- The natives ----

// Native is one native function.
type Native struct {
	Name string
	Args int
	Fn   func(c *Context, args []Value) (Value, error)
}

var table = map[string]Native{}

func register(prefix string, list ...Native) {
	for _, n := range list {
		n.Name = prefix + "." + n.Name
		table[n.Name] = n
	}
}

// Register adds a native provided outside this package, before a program
// runs: one that needs what this package cannot import.
func Register(name string, args int, fn func(c *Context, args []Value) (Value, error)) {
	table[name] = Native{Name: name, Args: args, Fn: fn}
}

// ofTheMachine are the externs of the standard library the machine
// carries out itself (internal/wasmrt and its runtime): they change the
// program's own values in place, look at its types, or run its tasks.
var ofTheMachine = map[string]bool{
	"std.arrays.cutAll":            true,
	"std.arrays.cutAt":             true,
	"std.arrays.cutLast":           true,
	"std.arrays.putAt":             true,
	"std.dict.find":                true,
	"std.dict.indexDrop":           true,
	"std.dict.indexPut":            true,
	"std.dict.indexed":             true,
	"std.flow.deliver":             true,
	"std.flow.deliverUndone":       true,
	"std.flow.deliverOpen":         true,
	"std.flow.answerKept":          true,
	"std.flow.keptAnswer":          true,
	"std.flow.stepName":            true,
	"std.flow.noteUndo":            true,
	"std.flow.watchInstance":       true,
	"std.json.typed":               true,
	"std.json.untyped":             true,
	"std.reflect.annotationMakers": true,
	"std.reflect.callerOf":         true,
	"std.reflect.codeOf":           true,
	"std.reflect.defaultMaker":     true,
	"std.reflect.defaultMakers":    true,
	"std.reflect.fieldsOf":         true,
	"std.reflect.get":              true,
	"std.reflect.identical":        true,
	"std.reflect.functionName":     true,
	"std.reflect.callable0":        true,
	"std.reflect.callable1":        true,
	"std.reflect.callable2":        true,
	"std.reflect.invoked":          true,
	"std.reflect.kindOf":           true,
	"std.reflect.look":             true,
	"std.reflect.make":             true,
	"std.reflect.methodsOf":        true,
	"std.reflect.partsOf":          true,
	"std.reflect.readersOf":        true,
	"std.reflect.traitsOf":         true,
	"std.reflect.valueCode":        true,
	"std.reflect.variant":          true,
	"std.reflect.variantsOf":       true,
	"std.reflect.writtenOf":        true,
	"std.result.callers":           true,
	"std.result.failure":           true,
	"std.result.outcome":           true,
	"std.result.protect":           true,
	"std.trace.publish":            true,
	"std.trace.totalSince":         true,
	"std.runtime.snapshot":         true,
	"std.task.alive":               true,
	"std.task.fault":               true,
	"std.task.resume":              true,
	"std.task.running":             true,
	"std.task.spawn":               true,
	"std.task.suspend":             true,
	"std.task.suspendFor":          true,
	"std.task.watchTask":           true,
	"std.task.yield":               true,
}

// Known says whether an extern of that name is carried out: by a native
// here, or by the machine.
func Known(name string) bool {
	_, ok := table[name]
	return ok || ofTheMachine[name]
}

// Has says whether there is a native of that name.
func Has(name string) bool {
	_, ok := table[name]
	return ok
}

// Names lists the natives, sorted.
func Names() []string {
	names := make([]string, 0, len(table))
	for name := range table {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Call calls a native. Its error is the native's own: the machine names
// it as the program does (std.math.sqrt: ...), or ends the program for one
// that asks it to (Leaving).
func Call(c *Context, name string, args []Value) (Value, error) {
	n, ok := table[name]
	if !ok {
		return nil, fmt.Errorf("there is no native function %s", name)
	}
	if len(args) != n.Args {
		return nil, fmt.Errorf("expects %d arguments, got %d", n.Args, len(args))
	}
	return n.Fn(c, args)
}

// ---- What ends the program rather than fails it ----

// ExitError is the program asking to end with a status (std.os.exit).
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("exit %d", e.Code) }

// RetryError is a step that said flow.retry: it ends the step, for the
// runtime of flows to run it again after a while.
type RetryError struct {
	Reason string
	After  int64 // milliseconds
}

func (e *RetryError) Error() string { return "the step asked to be run again: " + e.Reason }

// WorkingError is a step the application answers later: it ends the step,
// for the runtime of flows to wait for the answer, until Until.
type WorkingError struct {
	Until int64
}

func (e *WorkingError) Error() string { return "the application answers the step later" }

// HeldError is a step that did not leave for its queue, or did not arrive:
// the runtime of flows sends it again after After milliseconds, as the
// same attempt.
type HeldError struct {
	Reason string
	After  int64
}

func (e *HeldError) Error() string { return "the step waits for its queue: " + e.Reason }

// PanicError is the program failing on purpose, with that message.
type PanicError struct{ Message string }

func (e *PanicError) Error() string { return e.Message }

// Leaving says whether an error is one of those: the program ending, not a
// failure that `attempt` may recover from.
func Leaving(err error) bool {
	switch err.(type) {
	case *ExitError, *RetryError, *WorkingError, *HeldError:
		return true
	}
	return false
}

// ---- The program's context ----

// Drawn is a value the program drew without a step: the time, from
// std.time.now, or a random number, from std.random. A runtime of flows
// keeps what an instance drew since its stage, to give it back when the
// code after the stage runs again (Context.Draw).
type Drawn struct {
	// Of is what drew it, with what it was asked: "now", "below 10",
	// "token 3". A value is given back only to the same question
	Of    string  `json:"of"`
	Int   int64   `json:"int,omitempty"`
	Float float64 `json:"float,omitempty"`
	Text  string  `json:"text,omitempty"`
}

// FlowHost is the runtime of flows, as the program of an instance asks
// it about other instances: flow.start, and wait on what it gave.
type FlowHost interface {
	// StartInstance starts an instance under a name, its fields data
	// with their "$type": detached, it is no one's child. A name taken
	// gives the instance that has it.
	StartInstance(name string, fields []byte, detached bool) error
	// Ended gives what waits for an instance gets once it has ended, as
	// data: Ok with what its run returned, or Err with a Cancelled.
	Ended(name string) (result []byte, ended bool, err error)
	// Message gives the next message of an inbox of the instance, as
	// data, taking it or not: there is none while ok is false.
	Message(inbox string, take bool) (data []byte, ok bool, err error)
	// Cancelled gives why the instance is cancelled, taking it or not:
	// it is not, or was taken already, while ok is false.
	Cancelled(take bool) (reason string, ok bool)
	// Hook gives the address the world calls an inbox of the instance
	// at, made the first time with how many calls it takes and how long
	// it lasts, in milliseconds (0 for no end to either).
	Hook(inbox string, calls int, lasts int64) (url string, err error)
}

// Step is the step of a flow the natives run for, if they run for one:
// std.flow.key and attempt, and what a step of a queue is given (Given,
// nil for an argument that is not data).
type Step struct {
	Key   string
	Try   int
	Given [][]byte
}

// Context is what the natives of one program keep, and what its machine
// gives them. The machine sets what it has before the program runs, and
// Step before each call.
type Context struct {
	Out     io.Writer // where print writes; std.io.printError writes to os.Stderr
	In      *bufio.Reader
	Args    []string // std.os.args
	Program string   // std.os.program

	// Clock is the time, in milliseconds since 1970; nil for the
	// machine's
	Clock func() int64
	// Draw is given every value the program draws without a step, and
	// what it returns is what the program gets; nil to keep them
	Draw func(fresh Drawn) Drawn
	// Blocking waits for the world (a request, a row, a line) while the
	// other tasks of the program go on: wait must not touch the context.
	// It returns once the natives may again, or with why they may not.
	// Nil waits there and then.
	Blocking func(wait func()) error
	// Background is Blocking for what does not keep the program alive
	// (a signal): nil is Blocking
	Background func(wait func()) error
	// Done is closed when the program ends: what waits gives up
	Done <-chan struct{}

	// Engines is installed by the application runner, never by an instance or a draft.
	Engines Engines

	// For a program run for a flow
	// Served is the name a daemon serves the program under; "" elsewhere
	Served   string
	Store    func() (*sql.DB, sqldb.Kind, error)
	FlowHost FlowHost
	Step     Step

	inLock     sync.Mutex
	rng        *rand.Rand
	problemOf  string // why the last text, file or request was refused
	problem    string
	servers    map[int64]*httpServer
	lastServer int64
	mu         sync.Mutex            // guards streams
	streams    map[int64]*httpStream // the answers of std.http read as they come
	lastStream int64
	sqlState   *sqlState
	signals    *signalState
}

// NewContext is the context of a program that runs on its own.
func NewContext() *Context {
	return &Context{Out: os.Stdout}
}

func (c *Context) now() int64 {
	if c.Clock != nil {
		return c.Clock()
	}
	return nowMillis()
}

func (c *Context) draw(fresh Drawn) Drawn {
	if c.Draw == nil {
		return fresh
	}
	return c.Draw(fresh)
}

func (c *Context) blocking(wait func()) error {
	if c.Blocking == nil {
		wait()
		return nil
	}
	return c.Blocking(wait)
}

func (c *Context) background(wait func()) error {
	if c.Background == nil {
		return c.blocking(wait)
	}
	return c.Background(wait)
}

func (c *Context) input() *bufio.Reader {
	if c.In == nil {
		c.In = bufio.NewReader(os.Stdin)
	}
	return c.In
}

func (c *Context) random() *rand.Rand {
	if c.rng == nil {
		c.rng = rand.New(rand.NewSource(rand.Int63()))
	}
	return c.rng
}

func (c *Context) done() <-chan struct{} {
	if c.Done == nil {
		return make(chan struct{})
	}
	return c.Done
}

// refused records why a text could not be understood, for the Qoqi side
// to turn into an error value: where (a line and a column, or a kind) and
// the message.
func (c *Context) refused(where, message string) (Value, error) {
	c.problemOf, c.problem = where, message
	return nil, nil
}

// problemNative gives a module the reason of its last refusal.
var problemNative = Native{"problem", 0, func(c *Context, args []Value) (Value, error) {
	return Strings([]string{c.problemOf, c.problem}), nil
}}

// ---- Arguments ----

// TypeName names the type of a value, as failures say it.
func TypeName(v Value) string {
	switch v := v.(type) {
	case int64:
		return "Int"
	case bool:
		return "Bool"
	case nil:
		return "null"
	case float64:
		return "Float"
	case string:
		return "String"
	case *Array:
		return "array"
	case *Object:
		if v.Type != "" {
			return v.Type
		}
		return "struct"
	case *Func:
		return "function"
	case *Index:
		return "index"
	}
	return "unknown"
}

func argString(args []Value, i int) (string, error) {
	if s, ok := args[i].(string); ok {
		return s, nil
	}
	return "", fmt.Errorf("argument %d must be a String, got %s", i+1, TypeName(args[i]))
}

func argInt(args []Value, i int) (int64, error) {
	if n, ok := args[i].(int64); ok {
		return n, nil
	}
	return 0, fmt.Errorf("argument %d must be an Int, got %s", i+1, TypeName(args[i]))
}

func argFloat(args []Value, i int) (float64, error) {
	if x, ok := args[i].(float64); ok {
		return x, nil
	}
	return 0, fmt.Errorf("argument %d must be a Float, got %s", i+1, TypeName(args[i]))
}

func argBool(args []Value, i int) (bool, error) {
	if b, ok := args[i].(bool); ok {
		return b, nil
	}
	return false, fmt.Errorf("argument %d must be a Bool, got %s", i+1, TypeName(args[i]))
}

func argArray(args []Value, i int) (*Array, error) {
	if a, ok := args[i].(*Array); ok {
		return a, nil
	}
	return nil, fmt.Errorf("argument %d must be an array, got %s", i+1, TypeName(args[i]))
}

// argStrings reads an argument that is an array of strings.
func argStrings(args []Value, i int) ([]string, error) {
	arr, err := argArray(args, i)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(arr.Items))
	for j, item := range arr.Items {
		s, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("argument %d must be an array of Strings, element %d is %s", i+1, j, TypeName(item))
		}
		out[j] = s
	}
	return out, nil
}

func argInts(args []Value, i int) ([]int64, error) {
	arr, err := argArray(args, i)
	if err != nil {
		return nil, err
	}
	out := make([]int64, len(arr.Items))
	for j, item := range arr.Items {
		n, ok := item.(int64)
		if !ok {
			return nil, fmt.Errorf("argument %d must be an array of Ints, element %d is %s", i+1, j, TypeName(item))
		}
		out[j] = n
	}
	return out, nil
}

// argTable reads an argument that is an array of arrays of strings.
func argTable(args []Value, i int) ([][]string, error) {
	arr, err := argArray(args, i)
	if err != nil {
		return nil, err
	}
	rows := make([][]string, len(arr.Items))
	for j, item := range arr.Items {
		row, err := argStrings([]Value{item}, 0)
		if err != nil {
			return nil, fmt.Errorf("argument %d must be an array of arrays of Strings", i+1)
		}
		rows[j] = row
	}
	return rows, nil
}

// maxTextBytes is the longest a text may be.
const maxTextBytes = 1<<31 - 1

// roomForText refuses a text too long to be made.
func roomForText(size uint64) error {
	if size > maxTextBytes {
		return fmt.Errorf("out of memory: a text of %d bytes cannot be made", size)
	}
	return nil
}

var errNotData = errors.New("not data")

// Results, as the natives give them with an error.

func str(s string) (Value, error)           { return s, nil }
func strs(items []string) (Value, error)    { return Strings(items), nil }
func intArr(items []int64) (Value, error)   { return Ints(items), nil }
func arrOf(items []Value) (Value, error)    { return &Array{Items: items}, nil }
func table2(rows [][]string) (Value, error) { return Table(rows), nil }

// isTrue says whether a value is true: what is not a Bool is not.
func isTrue(v Value) bool {
	b, ok := v.(bool)
	return ok && b
}

func nowMillis() int64 { return time.Now().UnixMilli() }

// Args is how many arguments a native takes, and whether there is one of
// that name.
func Args(name string) (int, bool) {
	n, ok := table[name]
	return n.Args, ok
}

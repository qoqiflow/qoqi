package program

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/qoqiflow/qoqi/internal/ir"
)

// Manifest is what the runtime of flows, the lock and qoqi gen read of a
// program, whatever runs it: its functions that matter to flows (the
// steps, the runs of flows, the migrations), with the stages of each, and
// what the program tells of its types.
type Manifest struct {
	// Functions are the functions of the program that can run, by name
	Functions map[string]*Function

	// Of the types: see ir.Program
	Private map[string][]string
	Types   map[string]*ir.TypeDecl
	Held    map[string]*ir.HeldDecl
	Traits  map[string]string
}

// Function is a function of a program, as flows see it.
type Function struct {
	Name string

	// Signature is its type as a cast descriptor, "fn(int)->string";
	// Arity how many parameters it takes
	Signature string
	Arity     int

	// A step of a flow, one that returns a std.flow.Settled, one the
	// application carries out through its queue
	Step, Once, ByQueue bool

	// The run of a flow: its stages, its inboxes, and whether it waits
	// for its cancellation
	Stages  []Stage
	Inboxes []ir.Inbox
	Listens bool

	// A migration, and the names of its parameters after self
	Migrate bool
	Params  []string
}

// Stage is a stage of a flow: where an instance may be taken up from its
// variables alone.
type Stage struct {
	Name string
	// Vars are the variables alive there
	Vars []string
	// Shape is the type of each variable, and of each field of the flow
	// as "self.name": what a new version has to keep for an instance to
	// move to it there
	Shape map[string]string
}

// ManifestOf reads the manifest of an IR.
func ManifestOf(prog *ir.Program) *Manifest {
	m := &Manifest{
		Functions: map[string]*Function{},
		Private:   prog.Private,
		Types:     prog.Types,
		Held:      prog.Held,
		Traits:    prog.Traits,
	}
	for _, fn := range ir.Reachable(prog) {
		f := &Function{
			Name: fn.Name, Signature: fn.Signature, Arity: len(fn.Params),
			Step: fn.Step, Once: fn.Once, ByQueue: fn.ByQueue,
			Inboxes: fn.Inboxes, Listens: fn.Listens,
			Migrate: fn.Migrate, Params: fn.ParamNames,
		}
		for _, b := range fn.Blocks {
			for _, in := range b.Instructions {
				if in.Op != ir.OpStage {
					continue
				}
				name, _ := constant(in, 0).(string)
				shape, _ := constant(in, 1).(map[string]string)
				stage := Stage{Name: name, Shape: shape}
				for i := 2; i+1 < len(in.Operands); i += 2 {
					variable, _ := constant(in, i).(string)
					stage.Vars = append(stage.Vars, variable)
				}
				f.Stages = append(f.Stages, stage)
			}
		}
		m.Functions[fn.Name] = f
	}
	return m
}

func constant(in *ir.Instruction, i int) any {
	if c, ok := in.Operands[i].(ir.Constant); ok {
		return c.Val
	}
	return nil
}

// Function is a function of the program by name, nil for none.
func (m *Manifest) Function(name string) *Function {
	return m.Functions[name]
}

// Run is the run of a flow, nil for a flow the program has not.
func (m *Manifest) Run(flow string) *Function {
	return m.Functions[flow+".run"]
}

// Stage is a stage of a flow, nil for none.
func (m *Manifest) Stage(flow, stage string) *Stage {
	run := m.Run(flow)
	if run == nil {
		return nil
	}
	for i := range run.Stages {
		if run.Stages[i].Name == stage {
			return &run.Stages[i]
		}
	}
	return nil
}

// Fields are what the first stage of a flow has of the flow: "self" and
// "self.name" for each field, and their types; nil for a flow without
// stages.
func (m *Manifest) Fields(flow string) map[string]string {
	run := m.Run(flow)
	if run == nil || len(run.Stages) == 0 {
		return nil
	}
	fields := map[string]string{}
	for name, t := range run.Stages[0].Shape {
		if name == "self" || strings.HasPrefix(name, "self.") {
			fields[name] = t
		}
	}
	return fields
}

// SameStep says whether a step has the same signature in two programs.
func SameStep(old, newer *Manifest, step string) bool {
	a, b := old.Function(step), newer.Function(step)
	if a == nil || b == nil {
		return false
	}
	return b.Step && a.Signature == b.Signature && a.Arity == b.Arity
}

// StepShape is the shape of a step of a queue, as the daemon sends it and
// the application matches it: a hash of its name and signature.
func StepShape(name, signature string) string {
	shape := sha256.Sum256([]byte(name + signature))
	return hex.EncodeToString(shape[:8])
}

// QueueCopySuffix ends the name of the copy of an open step made for a
// queue as its carrier: shop.ship$std.flow.Queue.
const QueueCopySuffix = "$std.flow.Queue"

// WithoutCarrier is the signature of an open step as a queue sees it, the
// carrier its calls give it, its last parameter, left out: the same as the
// signature of the step declared with its queue, so that its shape is too.
func WithoutCarrier(signature string) string {
	if !strings.HasPrefix(signature, "fn(") {
		return signature
	}
	depth, last, end := 0, -1, -1
	for i := len("fn("); i < len(signature) && end < 0; i++ {
		switch signature[i] {
		case '(', '[', '{', '<':
			depth++
		case ']', '}':
			depth--
		case '>':
			if signature[i-1] != '-' {
				depth--
			}
		case ')':
			if depth == 0 {
				end = i
			} else {
				depth--
			}
		case ',':
			if depth == 0 {
				last = i
			}
		}
	}
	if end < 0 {
		return signature
	}
	if last < 0 {
		return "fn(" + signature[end:]
	}
	return signature[:last] + signature[end:]
}

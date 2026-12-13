package ir

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"

	"github.com/qoqiflow/qoqi/internal/token"
)

// Format is the version of the encoding of a program (Encode). It changes
// with any change of what the IR says: a program encoded under another
// one is refused, and compiled again from its source.
const Format = "qoqi.ir/1"

// Encode writes a program as it is deployed and stored: JSON, its maps in
// the order of their keys, so that the same program is always the same
// bytes. Operations are written by name and numbers exactly, a float by
// its bits.
func Encode(prog *Program) ([]byte, error) {
	return encode(prog, true)
}

// EncodeCode is Encode without the places of the instructions: what the
// program does, which a comment, moving lines, does not change.
func EncodeCode(prog *Program) ([]byte, error) {
	return encode(prog, false)
}

func encode(prog *Program, places bool) ([]byte, error) {
	out := encProgram{
		Format:  Format,
		Methods: prog.Methods,
		Private: prog.Private,
		Types:   prog.Types,
		Held:    prog.Held,
		Traits:  prog.Traits,
		Hosts:   prog.Hosts,
	}
	for _, fn := range prog.Functions {
		f, err := encodeFunction(fn, places)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", fn.Name, err)
		}
		out.Functions = append(out.Functions, f)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Decode reads what Encode wrote.
func Decode(data []byte) (*Program, error) {
	var in encProgram
	if err := json.Unmarshal(data, &in); err != nil {
		return nil, fmt.Errorf("not a program: %w", err)
	}
	if in.Format != Format {
		return nil, fmt.Errorf("a program encoded as %q, not %s: compile it again", in.Format, Format)
	}
	prog := &Program{Methods: in.Methods, Private: in.Private, Types: in.Types, Held: in.Held, Traits: in.Traits, Hosts: in.Hosts}
	for _, f := range in.Functions {
		fn, err := decodeFunction(f)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		}
		prog.Functions = append(prog.Functions, fn)
	}
	return prog, nil
}

type encProgram struct {
	Format    string               `json:"format"`
	Functions []encFunction        `json:"functions"`
	Methods   []Method             `json:"methods,omitempty"`
	Private   map[string][]string  `json:"private,omitempty"`
	Types     map[string]*TypeDecl `json:"types,omitempty"`
	Held      map[string]*HeldDecl `json:"held,omitempty"`
	Traits    map[string]string    `json:"traits,omitempty"`
	Hosts     []string             `json:"hosts,omitempty"`
}

type encFunction struct {
	Name         string         `json:"name"`
	Written      string         `json:"written,omitempty"`
	Params       []int          `json:"params,omitempty"`
	Blocks       []encBlock     `json:"blocks"`
	Entry        int            `json:"entry"`
	RegCount     int            `json:"regs"`
	UpvalueCount int            `json:"upvalues,omitempty"`
	Signature    string         `json:"signature,omitempty"`
	Step         bool           `json:"step,omitempty"`
	Once         bool           `json:"once,omitempty"`
	IsEntry      bool           `json:"isEntry,omitempty"`
	Migrate      bool           `json:"migrate,omitempty"`
	ParamNames   []string       `json:"paramNames,omitempty"`
	Inboxes      []Inbox        `json:"inboxes,omitempty"`
	Listens      bool           `json:"listens,omitempty"`
	ByQueue      bool           `json:"byQueue,omitempty"`
	Types        map[int]string `json:"types,omitempty"`
}

type encBlock struct {
	ID    int        `json:"id"`
	Preds []int      `json:"preds,omitempty"`
	Succs []int      `json:"succs,omitempty"`
	Code  []encInstr `json:"code"`
}

type encInstr struct {
	Op   string     `json:"op"`
	Dest *int       `json:"dest,omitempty"`
	Args []encValue `json:"args,omitempty"`
	Pos  *encPos    `json:"pos,omitempty"`
}

type encPos struct {
	File string `json:"f,omitempty"`
	Line int    `json:"l"`
	Col  int    `json:"c,omitempty"`
}

// encValue is a register (R), a block (L), or a constant of a type (T)
// holding one of a string (S), an integer (I, of the Go kind K when not int64), a float
// by its bits (F), a boolean (B), the shape of a stage (M), or nothing.
type encValue struct {
	R *int              `json:"r,omitempty"`
	P bool              `json:"p,omitempty"` // the register by pointer
	L *int              `json:"l,omitempty"` // a block, by its ID
	T string            `json:"t,omitempty"`
	S *string           `json:"s,omitempty"`
	I *int64            `json:"i,omitempty"`
	K string            `json:"k,omitempty"`
	F string            `json:"f,omitempty"`
	B *bool             `json:"b,omitempty"`
	M map[string]string `json:"m,omitempty"`
}

var opsByName = func() map[string]OpType {
	ops := map[string]OpType{}
	for op := OpType(0); ; op++ {
		name := op.String()
		if name == "UNKNOWN" {
			return ops
		}
		ops[name] = op
	}
}()

func encodeFunction(fn *Function, places bool) (encFunction, error) {
	f := encFunction{
		Name: fn.Name, Written: fn.Written, RegCount: fn.RegCount, UpvalueCount: fn.UpvalueCount,
		Signature: fn.Signature, Step: fn.Step, Once: fn.Once, IsEntry: fn.Entry, Migrate: fn.Migrate,
		ParamNames: fn.ParamNames, Inboxes: fn.Inboxes, Listens: fn.Listens, ByQueue: fn.ByQueue, Types: fn.Types,
		Entry: -1,
	}
	for _, p := range fn.Params {
		f.Params = append(f.Params, p.ID)
	}
	if fn.EntryBlock != nil {
		f.Entry = fn.EntryBlock.ID
	}
	for _, b := range fn.Blocks {
		eb := encBlock{ID: b.ID, Code: []encInstr{}}
		for _, p := range b.Predecessors {
			eb.Preds = append(eb.Preds, p.ID)
		}
		for _, s := range b.Successors {
			eb.Succs = append(eb.Succs, s.ID)
		}
		for _, in := range b.Instructions {
			name := in.Op.String()
			if name == "UNKNOWN" {
				return f, fmt.Errorf("an operation without a name: %d", in.Op)
			}
			ei := encInstr{Op: name}
			if in.Dest != nil {
				id := in.Dest.ID
				ei.Dest = &id
			}
			if places && in.Pos != (token.Position{}) {
				ei.Pos = &encPos{File: in.Pos.File, Line: in.Pos.Line, Col: in.Pos.Col}
			}
			for _, op := range in.Operands {
				v, err := encodeValue(op)
				if err != nil {
					return f, err
				}
				ei.Args = append(ei.Args, v)
			}
			eb.Code = append(eb.Code, ei)
		}
		f.Blocks = append(f.Blocks, eb)
	}
	return f, nil
}

func encodeValue(op Value) (encValue, error) {
	switch x := op.(type) {
	case Register:
		id := x.ID
		return encValue{R: &id}, nil
	case *Register:
		id := x.ID
		return encValue{R: &id, P: true}, nil
	case *BasicBlock:
		id := x.ID
		return encValue{L: &id}, nil
	case Constant:
		v := encValue{T: string(x.Type)}
		switch c := x.Val.(type) {
		case nil:
		case string:
			v.S = &c
		case bool:
			v.B = &c
		case int64:
			v.I = &c
		case int:
			n := int64(c)
			v.I, v.K = &n, "int"
		case int32:
			n := int64(c)
			v.I, v.K = &n, "int32"
		case uint16:
			n := int64(c)
			v.I, v.K = &n, "uint16"
		case float64:
			v.F = strconv.FormatUint(math.Float64bits(c), 16)
		case map[string]string:
			v.M = c
			if c == nil {
				v.M = map[string]string{}
			}
			v.K = "map"
		default:
			return v, fmt.Errorf("a constant of Go type %T", x.Val)
		}
		return v, nil
	}
	return encValue{}, fmt.Errorf("an operand of Go type %T", op)
}

func decodeFunction(f encFunction) (*Function, error) {
	fn := &Function{
		Name: f.Name, Written: f.Written, RegCount: f.RegCount, UpvalueCount: f.UpvalueCount,
		Signature: f.Signature, Step: f.Step, Once: f.Once, Entry: f.IsEntry, Migrate: f.Migrate,
		ParamNames: f.ParamNames, Inboxes: f.Inboxes, Listens: f.Listens, ByQueue: f.ByQueue, Types: f.Types,
	}
	for _, id := range f.Params {
		fn.Params = append(fn.Params, &Register{ID: id})
	}
	blocks := map[int]*BasicBlock{}
	for _, eb := range f.Blocks {
		b := &BasicBlock{ID: eb.ID}
		blocks[eb.ID] = b
		fn.Blocks = append(fn.Blocks, b)
	}
	link := func(ids []int) ([]*BasicBlock, error) {
		var out []*BasicBlock
		for _, id := range ids {
			b, ok := blocks[id]
			if !ok {
				return nil, fmt.Errorf("no block %d", id)
			}
			out = append(out, b)
		}
		return out, nil
	}
	for i, eb := range f.Blocks {
		b := fn.Blocks[i]
		var err error
		if b.Predecessors, err = link(eb.Preds); err != nil {
			return nil, err
		}
		if b.Successors, err = link(eb.Succs); err != nil {
			return nil, err
		}
		for _, ei := range eb.Code {
			op, ok := opsByName[ei.Op]
			if !ok {
				return nil, fmt.Errorf("no operation %s", ei.Op)
			}
			in := &Instruction{Op: op}
			if ei.Dest != nil {
				in.Dest = &Register{ID: *ei.Dest}
			}
			if ei.Pos != nil {
				in.Pos = token.Position{File: ei.Pos.File, Line: ei.Pos.Line, Col: ei.Pos.Col}
			}
			for _, a := range ei.Args {
				v, err := decodeValue(a, blocks)
				if err != nil {
					return nil, err
				}
				in.Operands = append(in.Operands, v)
			}
			b.Instructions = append(b.Instructions, in)
		}
	}
	if f.Entry >= 0 {
		fn.EntryBlock = blocks[f.Entry]
	}
	return fn, nil
}

func decodeValue(v encValue, blocks map[int]*BasicBlock) (Value, error) {
	if v.L != nil {
		b, ok := blocks[*v.L]
		if !ok {
			return nil, fmt.Errorf("no block %d", *v.L)
		}
		return b, nil
	}
	if v.R != nil && v.P {
		return &Register{ID: *v.R}, nil
	}
	if v.R != nil {
		return Register{ID: *v.R}, nil
	}
	c := Constant{Type: TypeRef(v.T)}
	switch {
	case v.S != nil:
		c.Val = *v.S
	case v.B != nil:
		c.Val = *v.B
	case v.I != nil:
		switch v.K {
		case "":
			c.Val = *v.I
		case "int":
			c.Val = int(*v.I)
		case "int32":
			c.Val = int32(*v.I)
		case "uint16":
			c.Val = uint16(*v.I)
		default:
			return nil, fmt.Errorf("an integer of kind %s", v.K)
		}
	case v.F != "":
		bits, err := strconv.ParseUint(v.F, 16, 64)
		if err != nil {
			return nil, err
		}
		c.Val = math.Float64frombits(bits)
	case v.K == "map":
		c.Val = v.M
	}
	return c, nil
}

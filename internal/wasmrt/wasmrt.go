// Package wasmrt runs a module made by wasmgen on wazero, and freezes and
// thaws it at its waits.
//
// PROOF OF CONCEPT: see docs/internals/wasm-poc.md.
//
// Every Run and Thaw makes a new wazero runtime: what a frozen program is
// lies entirely in what Freeze wrote, as it would when a flow is taken up
// on another machine.
package wasmrt

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"

	"github.com/qoqiflow/qoqi/internal/wasmgen"
)

// Format names what a frozen program is written as.
const Format = "qoqi.wasm/0"

// Host is what the host gives a program: its functions that return at
// once, and the names of those that wait.
type Host struct {
	Funcs map[string]func(args []int64) int64
	Waits map[string]bool
}

// Outcome is how a run ended: the program returned, or it waits.
type Outcome struct {
	Done   bool
	Result int64

	// Frozen is the program while it waits, for Thaw; Waiting the host
	// function it waits in, and Args what it was called with.
	Frozen  []byte
	Waiting string
	Args    []int64

	// StackBytes is how many bytes of frames the wait left.
	StackBytes int
}

// Run calls entry with args.
func Run(ctx context.Context, wasm []byte, host Host, entry string, args ...int64) (*Outcome, error) {
	return run(ctx, wasm, host, entry, nil, 0, args)
}

// Thaw takes up a frozen program: the wait it was in returns value.
func Thaw(ctx context.Context, wasm []byte, host Host, frozen []byte, value int64) (*Outcome, error) {
	return run(ctx, wasm, host, "", frozen, value, nil)
}

type session struct {
	host    Host
	resume  int64
	waiting string
	args    []int64
	err     error
}

func run(ctx context.Context, wasm []byte, host Host, entry string, frozen []byte, value int64, args []int64) (*Outcome, error) {
	var st *state
	if frozen != nil {
		var err error
		if st, err = decode(frozen); err != nil {
			return nil, err
		}
		if st.module != sha256.Sum256(wasm) {
			return nil, errors.New("the frozen program was made by another module: a program is taken up by the module that froze it")
		}
		entry = st.entry
	}

	r := wazero.NewRuntime(ctx)
	defer r.Close(ctx)

	compiled, err := r.CompileModule(ctx, wasm)
	if err != nil {
		return nil, fmt.Errorf("compiling the module: %w", err)
	}

	s := &session{host: host, resume: value}
	hb := r.NewHostModuleBuilder(wasmgen.ImportModule)
	for _, imp := range compiled.ImportedFunctions() {
		mod, name, _ := imp.Import()
		if mod != wasmgen.ImportModule {
			return nil, fmt.Errorf("the module imports %s.%s", mod, name)
		}
		params := imp.ParamTypes()
		fn, wait := host.Funcs[name], host.Waits[name]
		if fn == nil && !wait {
			return nil, fmt.Errorf("the host has no function %s", name)
		}
		hb.NewFunctionBuilder().WithGoModuleFunction(s.hostFunc(name, fn, wait), params, imp.ResultTypes()).Export(name)
	}
	if _, err := hb.Instantiate(ctx); err != nil {
		return nil, err
	}

	m, err := r.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().WithName("program"))
	if err != nil {
		return nil, err
	}
	mode := m.ExportedGlobal(wasmgen.ExportMode).(api.MutableGlobal)
	sp := m.ExportedGlobal(wasmgen.ExportSP).(api.MutableGlobal)
	fn := m.ExportedFunction(entry)
	if fn == nil {
		return nil, fmt.Errorf("the program has no function %s", entry)
	}
	if st != nil {
		if !m.Memory().Write(0, st.memory) {
			return nil, errors.New("the frozen memory does not fit the module's")
		}
		sp.Set(uint64(st.sp))
		mode.Set(wasmgen.ModeRewinding)
		args = make([]int64, len(fn.Definition().ParamTypes())) // the frames hold the real ones
	}

	params := make([]uint64, len(args))
	for i, a := range args {
		params[i] = uint64(a)
	}
	results, err := fn.Call(ctx, params...)
	if s.err != nil {
		return nil, s.err
	}
	if err != nil {
		return nil, err
	}

	if uint32(mode.Get()) != wasmgen.ModeUnwinding {
		var res int64
		if len(results) > 0 {
			res = int64(results[0])
		}
		return &Outcome{Done: true, Result: res}, nil
	}

	// The program waits: keep its memory
	mem, _ := m.Memory().Read(0, m.Memory().Size())
	top := uint32(sp.Get())
	frozenState := (&state{
		module: sha256.Sum256(wasm),
		entry:  entry,
		sp:     top,
		memory: append([]byte(nil), mem...),
	}).encode()
	return &Outcome{
		Frozen:     frozenState,
		Waiting:    s.waiting,
		Args:       s.args,
		StackBytes: int(top) - wasmgen.StackBase,
	}, nil
}

func (s *session) hostFunc(name string, fn func([]int64) int64, wait bool) api.GoModuleFunc {
	return func(ctx context.Context, m api.Module, stack []uint64) {
		args := make([]int64, 0, len(stack))
		for _, v := range stack {
			args = append(args, int64(v))
		}
		if !wait {
			r := fn(args)
			if len(stack) == 0 {
				return
			}
			stack[0] = uint64(r)
			return
		}
		mode := m.ExportedGlobal(wasmgen.ExportMode).(api.MutableGlobal)
		switch uint32(mode.Get()) {
		case wasmgen.ModeRewinding:
			// Back at the wait the program was frozen in: it returns
			mode.Set(wasmgen.ModeRunning)
			stack[0] = uint64(s.resume)
		case wasmgen.ModeRunning:
			s.waiting, s.args = name, args
			mode.Set(wasmgen.ModeUnwinding)
			stack[0] = 0
		default:
			s.err = fmt.Errorf("%s called while the program unwinds", name)
		}
	}
}

// state is a frozen program.
type state struct {
	module [32]byte
	entry  string
	sp     uint32
	memory []byte
}

func (s *state) encode() []byte {
	var b bytes.Buffer
	b.WriteString(Format)
	b.WriteByte(0)
	b.Write(s.module[:])
	binary.Write(&b, binary.LittleEndian, uint32(len(s.entry)))
	b.WriteString(s.entry)
	binary.Write(&b, binary.LittleEndian, s.sp)
	// Only what lies below the top of the stack: the PoC has no heap
	used := s.memory[:s.sp]
	binary.Write(&b, binary.LittleEndian, uint32(len(used)))
	b.Write(used)
	return b.Bytes()
}

func decode(data []byte) (*state, error) {
	bad := errors.New("not a frozen program (" + Format + ")")
	r := bytes.NewReader(data)
	head := make([]byte, len(Format)+1)
	if _, err := r.Read(head); err != nil || string(head[:len(Format)]) != Format {
		return nil, bad
	}
	s := &state{}
	if _, err := r.Read(s.module[:]); err != nil {
		return nil, bad
	}
	var n uint32
	if binary.Read(r, binary.LittleEndian, &n) != nil || int(n) > r.Len() {
		return nil, bad
	}
	entry := make([]byte, n)
	r.Read(entry)
	s.entry = string(entry)
	if binary.Read(r, binary.LittleEndian, &s.sp) != nil || binary.Read(r, binary.LittleEndian, &n) != nil || int(n) != r.Len() {
		return nil, bad
	}
	s.memory = make([]byte, n)
	r.Read(s.memory)
	return s, nil
}

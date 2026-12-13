package wasmgen_test

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/tetratelabs/wazero"

	"github.com/qoqiflow/qoqi/internal/compiler"
	"github.com/qoqiflow/qoqi/internal/errors"
	"github.com/qoqiflow/qoqi/internal/ir"
	"github.com/qoqiflow/qoqi/internal/wasmgen"
)

// The generator on its own: the module it makes and what it tells the
// host of it. What the programs do once run is tested where they run
// (internal/wasmrt, internal/compiler, internal/stdlib, test/e2e).

func irOf(t *testing.T, src string) *ir.Program {
	t.Helper()
	errs := errors.NewHandler()
	result := compiler.Compile(src, "test.qi", errs)
	if errs.HasErrors() {
		t.Fatalf("does not compile: %v", errs.Diagnostics)
	}
	return result.IR
}

func generate(t *testing.T, src string) *wasmgen.Result {
	t.Helper()
	res, err := wasmgen.Generate(irOf(t, src), wasmgen.Options{})
	if err != nil {
		t.Fatalf("generating: %v", err)
	}
	return res
}

func funcNamed(res *wasmgen.Result, name string) (wasmgen.FuncInfo, bool) {
	for _, f := range res.Funcs {
		if f.Name == name {
			return f, true
		}
	}
	return wasmgen.FuncInfo{}, false
}

const sample = `
import std.strings;
import std.task;

struct Point { x: Int; y: Int; }
enum Shape { Circle(Float), Square(Int) }
trait Sized { fn size() -> Int; }
impl Sized for Point { fn size() -> Int { return self.x * self.y; } }

fn area(s: Shape) -> Float {
    match s {
        case Shape.Circle(r): { return r * r * 3.0; }
        case Shape.Square(n): { return n.toFloat() * n.toFloat(); }
    }
}

fn unused(n: Int) -> Int { return n * 2; }

fn main() -> Int {
    let p = Point { x: 2, y: 3 };
    let s: Sized = p;
    let total = 0;
    for i in 0..10 {
        defer total += 1;
        if i % 2 == 0 { continue; }
        total += i;
    }
    let f = [65].map(strings.fromCode);
    let g = [66].map(strings.fromCode);
    let shown = [1, 2].map(toString);
    let t = task.start(fn() -> Int { task.pause(); return s.size(); });
    println(f, g, shown, area(Shape.Circle(1.5)), "${p}", wait t);
    return total;
}
`

// What the generator writes is a module WebAssembly accepts.
func TestTheModuleIsValid(t *testing.T) {
	for name, src := range map[string]string{
		"sample": sample,
		"empty":  "fn main() {}",
		"deep":   "fn f(n: Int) -> Int { if n == 0 { return 0; } return f(n - 1) + 1; }\nfn main() -> Int { return f(10); }",
	} {
		t.Run(name, func(t *testing.T) {
			res := generate(t, src)
			ctx := context.Background()
			rt := wazero.NewRuntime(ctx)
			defer rt.Close(ctx)
			if _, err := rt.CompileModule(ctx, res.Wasm); err != nil {
				t.Fatalf("wazero refuses the module: %v", err)
			}
		})
	}
}

// The same IR makes the same module, to the byte: a frozen program is
// taken up only on the module it was frozen on.
func TestTheSameProgramMakesTheSameModule(t *testing.T) {
	a, b := generate(t, sample), generate(t, sample)
	if !bytes.Equal(a.Wasm, b.Wasm) {
		t.Error("two modules of one program differ")
	}
	if !reflect.DeepEqual(a.Funcs, b.Funcs) || !reflect.DeepEqual(a.Places, b.Places) || !reflect.DeepEqual(a.Hosts, b.Hosts) {
		t.Error("what two modules of one program tell the host differs")
	}
}

// Only what main reaches is in the module.
func TestOnlyWhatIsReached(t *testing.T) {
	res := generate(t, sample)
	if _, ok := funcNamed(res, "unused"); ok {
		t.Error("a function nothing calls is in the module")
	}
	for _, name := range []string{"main", "area", "Point.size"} {
		if _, ok := funcNamed(res, name); !ok {
			t.Errorf("%s is not in the module", name)
		}
	}
}

// What the host is told of each function: its arity, whether it is the
// machinery's, and its type for the casts.
func TestWhatTheHostIsToldOfTheFunctions(t *testing.T) {
	res := generate(t, sample)
	area, _ := funcNamed(res, "area")
	if area.Arity != 1 || area.Helper || area.Signature == "" {
		t.Errorf("area: %+v", area)
	}
	for _, f := range res.Funcs {
		if strings.HasPrefix(f.Name, "$") != f.Helper {
			t.Errorf("%s: helper %v", f.Name, f.Helper)
		}
	}
	// toString as a value is the helper that writes a value as text
	text, ok := funcNamed(res, "$text")
	if !ok || text.Signature != "fn(any)->string" {
		t.Errorf("toString as a value: %+v", text)
	}
}

// A native held as a value is a function of the module that calls it:
// one, however many times it is taken.
func TestANativeAsAValue(t *testing.T) {
	res := generate(t, sample)
	n := 0
	for _, f := range res.Funcs {
		if f.Name == "$host std.strings.fromCode" {
			n++
			if f.Arity != 1 || !f.Helper {
				t.Errorf("the native as a value: %+v", f)
			}
		}
	}
	if n != 1 {
		t.Errorf("expected one function for the native as a value, got %d", n)
	}
	found := false
	for _, h := range res.Hosts {
		found = found || h.Name == "std.strings.fromCode"
	}
	if !found {
		t.Errorf("the native is not imported: %+v", res.Hosts)
	}
}

// A function of the host the machine does not have cannot be a value.
func TestAnUnknownHostFunctionAsAValue(t *testing.T) {
	ref := &ir.Register{ID: 1}
	b := &ir.BasicBlock{ID: 0, Instructions: []*ir.Instruction{
		{Op: ir.OpMov, Dest: ref, Operands: []ir.Value{ir.Constant{Val: "nowhere.at.all", Type: "FuncRef"}}},
		{Op: ir.OpRet, Operands: []ir.Value{*ref}},
	}}
	main := &ir.Function{Name: "main", Blocks: []*ir.BasicBlock{b}, EntryBlock: b, RegCount: 1}
	_, err := wasmgen.Generate(&ir.Program{Functions: []*ir.Function{main}}, wasmgen.Options{})
	if err == nil || !strings.Contains(err.Error(), "nowhere.at.all") {
		t.Errorf("expected the function to be named in a refusal, got %v", err)
	}
}

// The places of the calls say where they are written, for the trace of a
// failure.
func TestPlacesAreWhereTheCallsAre(t *testing.T) {
	res := generate(t, "fn f(n: Int) -> Int {\n    return n / 0;\n}\nfn main() -> Int {\n    return f(1);\n}\n")
	var lines []int
	for _, p := range res.Places {
		if p.Pos.File == "test.qi" && (p.Func == "f" || p.Func == "main") {
			lines = append(lines, p.Pos.Line)
		}
	}
	has := func(n int) bool {
		for _, l := range lines {
			if l == n {
				return true
			}
		}
		return false
	}
	if !has(2) || !has(5) {
		t.Errorf("expected places at lines 2 and 5 of test.qi, got %v", lines)
	}
}

// manyCalls is a program whose main makes n calls that can suspend, each
// leaving a value of its own, which only the first and the last outlive.
func manyCalls(n int) string {
	var sb strings.Builder
	sb.WriteString("fn main() -> Int {\n    let f = fn(i: Int) -> Int { return i + 1; };\n    let xs: [Int] = [];\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&sb, "    let v%d = f(%d);\n    xs.push(v%d);\n", i, i, i)
	}
	fmt.Fprintf(&sb, "    return xs.len() + v0 + v%d;\n}\n", n-1)
	return sb.String()
}

// A function grows with its calls, not with its calls times its locals:
// a suspension keeps the locals alive where it is, and leaves through one
// block. Keeping every local at every call made a main of 400 calls 7 MB
// of wasm, 3 GB for wazero to compile, and more machine code than arm64
// takes in one function.
func TestAFunctionGrowsWithItsCalls(t *testing.T) {
	small := len(generate(t, manyCalls(100)).Wasm)
	large := len(generate(t, manyCalls(400)).Wasm)
	if large > 6*small {
		t.Errorf("expected four times the calls to make about four times the module, got %d bytes for 100 and %d for 400", small, large)
	}
}

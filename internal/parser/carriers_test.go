package parser

import (
	"strings"
	"testing"

	"github.com/qoqiflow/qoqi/internal/ast"
	"github.com/qoqiflow/qoqi/internal/errors"
)

// parsed is the program of src, which has to parse without an error.
func parsed(t *testing.T, src string) *ast.Program {
	t.Helper()
	errs := errors.NewHandler()
	prog := Parse(src, "test.qi", errs)
	for _, d := range errs.Diagnostics {
		if d.Severity == errors.SeverityError {
			t.Fatalf("unexpected error: %s", d.Message)
		}
	}
	return prog
}

func fnNamed(prog *ast.Program, name string) *ast.FnDecl {
	for _, decl := range prog.Decls {
		if fn, ok := decl.(*ast.FnDecl); ok && fn.Name == name {
			return fn
		}
	}
	return nil
}

// A step with neither a body nor a queue is open: generic in its carrier,
// which it is given last, and made of a call of std.flow that the carrier
// carries out.
func TestParseAnOpenStep(t *testing.T) {
	prog := parsed(t, `step fn personalize(person: Person, tone: String) -> Push within 2.minutes();`)
	fn := fnNamed(prog, "personalize")
	if fn == nil || !fn.Open || !fn.Step {
		t.Fatalf("expected an open step, got %+v", fn)
	}
	if len(fn.TypeParams) != 1 || fn.TypeParams[0] != "Carrier" {
		t.Errorf("expected the type parameter Carrier, got %v", fn.TypeParams)
	}
	if n := len(fn.Params); n != 3 || fn.Params[2].Name != "by" {
		t.Errorf("expected the carrier as the last parameter, by, got %d parameters", n)
	}
	body := fn.Body.String()
	for _, want := range []string{"__std_flow.limit(", "by.carry(__std_flow.call<Push>(\"personalize\"", "__std_flow.arg(\"person\", person)", "__std_flow.answered<Push>(__answer, \"personalize\")"} {
		if !strings.Contains(body, want) {
			t.Errorf("expected the body to have %s, got:\n%s", want, body)
		}
	}
}

// `by` after a call gives its carrier, as its last argument: a name, a
// member, a call; a `?` after it is the call's.
func TestParseByAtTheCall(t *testing.T) {
	tests := []struct{ src, want string }{
		{`f(x) by haiku;`, `f(x, haiku);`},
		{`f(x) by llm.Model.Anthropic("m");`, `f(x, llm.Model.Anthropic("m"));`},
		{`f(x) by self.carrier;`, `f(x, self.carrier);`},
		{`f(x) by flow.queue("warehouse").within(5.seconds())?;`, `(f(x, flow.queue("warehouse").within(5.seconds()))?);`},
		{`let a = f(x) by haiku.short(800);`, `let a = f(x, haiku.short(800));`},
		// undo after the carrier: the queue told which step undoes the call
		{`f(x) by warehouse undo release?;`, `(f(x, __std_flow.undone(warehouse, release))?);`},
	}
	for _, tt := range tests {
		if got := writtenBody(t, tt.src); got != tt.want {
			t.Errorf("%s\n  want %s\n   got %s", tt.src, tt.want, got)
		}
	}
	errs := errors.NewHandler()
	prog := Parse("fn g() { f(x) by haiku; }", "test.qi", errs)
	call := prog.Decls[0].(*ast.FnDecl).Body.Stmts[0].(*ast.ExprStmt).Expr.(*ast.CallExpr)
	if call.By == nil || call.By != call.Args[len(call.Args)-1] {
		t.Errorf("expected By to be the last argument, got %v", call.By)
	}
}

// After `within` in a step's signature, `by` still names the queue.
func TestParseByAfterWithinIsAQueue(t *testing.T) {
	prog := parsed(t, `step fn wire(amount: Int) -> Int within 2.hours() by bank;`)
	fn := fnNamed(prog, "wire")
	if fn == nil || fn.Open || fn.Queue != "bank" {
		t.Fatalf("expected a step by the queue bank, got %+v", fn)
	}
}

// const fn, at the top and in an impl.
func TestParseConstFns(t *testing.T) {
	prog := parsed(t, `
const fn double(n: Int) -> Int { return n * 2; }
impl Model { const fn short(tokens: Int) -> Model { return Model.Short(self, tokens); } }
const extern fn upper(text: String) -> String;
impl Point { pub static const fn zero() -> Point { return Point { x: 0 }; } const static fn one() -> Point { return Point { x: 1 }; } }
`)
	points := prog.Decls[3].(*ast.ImplDecl)
	for _, method := range points.Methods {
		if !method.Static || !method.Const {
			t.Errorf("expected %s to be a static const fn", method.Name)
		}
	}
	if fn := fnNamed(prog, "upper"); fn == nil || !fn.Const || !fn.Extern {
		t.Errorf("expected upper to be a const extern fn")
	}
	if fn := fnNamed(prog, "double"); fn == nil || !fn.Const {
		t.Errorf("expected double to be a const fn")
	}
	impl := prog.Decls[1].(*ast.ImplDecl)
	if len(impl.Methods) != 1 || !impl.Methods[0].Const {
		t.Errorf("expected short to be a const fn")
	}
}

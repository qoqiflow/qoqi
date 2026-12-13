package wasmrt

import (
	"bytes"
	"context"
	"testing"

	"github.com/qoqiflow/qoqi/internal/compiler"
	"github.com/qoqiflow/qoqi/internal/errors"
	"github.com/qoqiflow/qoqi/internal/wasmgen"
)

// run compiles and runs a program, and gives what it printed.
func run(t testing.TB, src string) (string, error) {
	t.Helper()
	errs := errors.NewHandler()
	mod, err := Compile(src, "test.qi", compiler.Options{}, errs)
	if errs.HasErrors() {
		t.Fatalf("compiling: %v", errs.Diagnostics)
	}
	if err != nil {
		t.Fatalf("generating: %v", err)
	}
	var out bytes.Buffer
	_, err = RunMain(context.Background(), mod, Config{Out: &out, SourceLine: errs.SourceLine})
	return out.String(), err
}

func TestHello(t *testing.T) {
	out, err := run(t, `
fn fib(n: Int) -> Int {
    if n < 2 { return n; }
    return fib(n - 1) + fib(n - 2);
}

fn main() {
    println("hello", 42, 1.5, true, null);
    let total = 0;
    for i in 0..10 {
        total += i;
    }
    println("total", total, "fib", fib(20));
    let name = "world";
    println("hi ${name}, ${total * 2}");
}
`)
	if err != nil {
		t.Fatal(err)
	}
	want := "hello 42 1.5 true null\ntotal 45 fib 6765\nhi world, 90\n"
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

// Compile compiles a program's source to a module. Diagnostics go to
// errs; an error of the backend is returned.
func Compile(src, file string, opts compiler.Options, errs *errors.Handler) (*wasmgen.Result, error) {
	res := compiler.CompileOptions(src, file, opts, errs)
	if errs.HasErrors() || res.IR == nil {
		return nil, nil
	}
	return Generate(res.IR, nil)
}

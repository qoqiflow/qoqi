package wasmrt

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/tetratelabs/wazero"

	"github.com/qoqiflow/qoqi/internal/compiler"
	"github.com/qoqiflow/qoqi/internal/errors"
	"github.com/qoqiflow/qoqi/internal/vm"
	"github.com/qoqiflow/qoqi/internal/wasmgen"
)

// compile takes Qoqi source to a module; the names in waits are the host
// functions that wait, every other extern returns at once.
func compile(t testing.TB, src string, waits ...string) *wasmgen.Result {
	t.Helper()
	errs := errors.NewHandler()
	res := compiler.CompileOptions(src, "poc.qi", compiler.Options{Hosted: func(string) bool { return true }}, errs)
	if errs.HasErrors() || res.IR == nil {
		t.Fatalf("compiling: %v", errs)
	}
	w := map[string]bool{}
	for _, n := range waits {
		w[n] = true
	}
	out, err := wasmgen.Generate(res.IR, wasmgen.Options{Waits: func(n string) bool { return w[n] }})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

const ticks = `
extern fn pause(ms: Int) -> Int;
extern fn show(i: Int, total: Int);

fn fib(n: Int) -> Int {
    if n < 2 { return n; }
    return fib(n - 1) + fib(n - 2);
}

fn tick(i: Int) -> Int {
    let woke = pause(1000 + i);
    return fib(i + 10) + woke;
}

fn main() {
    let total = 0;
    for i in 0..5 {
        total = total + tick(i);
        show(i, total);
    }
}
`

func fib(n int64) int64 {
	if n < 2 {
		return n
	}
	return fib(n-1) + fib(n-2)
}

// Every wait freezes the program; each time it is taken up in a new
// runtime, from the bytes alone, and goes on where it was.
func TestFreezesAtEveryWaitAndThawsInANewRuntime(t *testing.T) {
	mod := compile(t, ticks, "pause")
	ctx := context.Background()

	var shown [][2]int64
	host := Host{
		Funcs: map[string]func([]int64) int64{
			"show": func(a []int64) int64 { shown = append(shown, [2]int64{a[0], a[1]}); return 0 },
		},
		Waits: map[string]bool{"pause": true},
	}

	out, err := Run(ctx, mod.Wasm, host, "main")
	if err != nil {
		t.Fatal(err)
	}
	waits := 0
	for !out.Done {
		if out.Waiting != "pause" || !reflect.DeepEqual(out.Args, []int64{int64(1000 + waits)}) {
			t.Fatalf("wait %d: in %s%v", waits, out.Waiting, out.Args)
		}
		frozen := append([]byte(nil), out.Frozen...) // nothing else survives
		out, err = Thaw(ctx, mod.Wasm, host, frozen, int64(100*waits))
		if err != nil {
			t.Fatalf("thawing wait %d: %v", waits, err)
		}
		waits++
	}

	var want [][2]int64
	total := int64(0)
	for i := int64(0); i < 5; i++ {
		total += fib(i+10) + 100*i
		want = append(want, [2]int64{i, total})
	}
	if waits != 5 || !reflect.DeepEqual(shown, want) {
		t.Fatalf("%d waits, shown %v, want %v", waits, shown, want)
	}
}

// Only what can reach a wait pays for frames: fib is ordinary code.
func TestOnlyWhatCanWaitHasFrames(t *testing.T) {
	mod := compile(t, ticks, "pause")
	got := strings.Join(mod.Waiting, ",")
	if got != "tick,main" && got != "main,tick" {
		t.Fatalf("functions compiled with frames: %s", got)
	}
}

// A wait deep in a recursion: every call on the way is a frame, and every
// one goes on with what its registers held.
func TestAWaitDeepInARecursion(t *testing.T) {
	mod := compile(t, `
extern fn pause(n: Int) -> Int;

fn down(n: Int, acc: Int) -> Int {
    if n == 0 {
        return acc * 1000 + pause(acc);
    }
    let here = n * n;
    return down(n - 1, acc + 1) + here;
}

fn main() -> Int {
    return down(20, 0);
}
`, "pause")
	ctx := context.Background()
	host := Host{Waits: map[string]bool{"pause": true}}
	out, err := Run(ctx, mod.Wasm, host, "main")
	if err != nil {
		t.Fatal(err)
	}
	if out.Done || out.Args[0] != 20 {
		t.Fatalf("did not wait at the bottom: %+v", out)
	}
	if out.StackBytes == 0 {
		t.Fatal("no frames kept")
	}
	t.Logf("21 frames: %d bytes of stack, %d bytes frozen", out.StackBytes, len(out.Frozen))
	out, err = Thaw(ctx, mod.Wasm, host, out.Frozen, 7)
	if err != nil {
		t.Fatal(err)
	}
	want := int64(20*1000 + 7)
	for n := int64(1); n <= 20; n++ {
		want += n * n
	}
	if !out.Done || out.Result != want {
		t.Fatalf("got %+v, want %d", out, want)
	}
}

// Branches, loops, booleans and arithmetic with no wait at all.
func TestOrdinaryCode(t *testing.T) {
	mod := compile(t, `
fn gcd(a: Int, b: Int) -> Int {
    while b != 0 {
        let t = a % b;
        a = b;
        b = t;
    }
    return a;
}

fn isPrime(n: Int) -> Bool {
    if n < 2 { return false; }
    let d = 2;
    while d * d <= n {
        if n % d == 0 { return false; }
        d = d + 1;
    }
    return true;
}

fn collatz(n: Int) -> Int {
    let steps = 0;
    while n != 1 {
        if n % 2 == 0 { n = n / 2; } else { n = 3 * n + 1; }
        steps = steps + 1;
    }
    return steps;
}

fn main() -> Int {
    let primes = 0;
    for i in 0..1000 {
        if isPrime(i) && !(i == 2) { primes = primes + 1; }
    }
    return gcd(1071, 462) * 1000000 + primes * 1000 + collatz(27);
}
`)
	out, err := Run(context.Background(), mod.Wasm, Host{}, "main")
	if err != nil {
		t.Fatal(err)
	}
	// gcd 21; 167 odd primes under 1000; 111 steps from 27
	if want := int64(21*1000000 + 167*1000 + 111); !out.Done || out.Result != want {
		t.Fatalf("got %+v, want %d", out, want)
	}
	if len(mod.Waiting) != 0 {
		t.Fatalf("frames in code that never waits: %v", mod.Waiting)
	}
}

// A program is taken up only by the module that froze it.
func TestAnotherModuleRefusesTheFrozenProgram(t *testing.T) {
	a := compile(t, ticks, "pause")
	b := compile(t, strings.Replace(ticks, "1000", "2000", 1), "pause")
	host := Host{Funcs: map[string]func([]int64) int64{"show": func([]int64) int64 { return 0 }}, Waits: map[string]bool{"pause": true}}
	out, err := Run(context.Background(), a.Wasm, host, "main")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Thaw(context.Background(), b.Wasm, host, out.Frozen, 0); err == nil || !strings.Contains(err.Error(), "another module") {
		t.Fatalf("thawed in another module: %v", err)
	}
}

// The cost of a call, on the virtual machine and on wasm: plain code, and
// the same code compiled as a state machine with frames (it could wait).
//
//	go test ./internal/wasmrt -run '^$' -bench .
const fibPlain = `
fn fib(n: Int) -> Int {
    if n < 2 { return n; }
    return fib(n - 1) + fib(n - 2);
}
fn main() -> Int { return fib(27); }
`

const fibWaiting = `
extern fn pause(n: Int) -> Int;
fn fib(n: Int) -> Int {
    if n < 0 { return pause(n); }
    if n < 2 { return n; }
    return fib(n - 1) + fib(n - 2);
}
fn main() -> Int { return fib(27); }
`

const fib27 = 196418

func BenchmarkFibVM(b *testing.B) {
	errs := errors.NewHandler()
	res := compiler.CompileOptions(fibPlain, "fib.qi", compiler.Options{}, errs)
	if errs.HasErrors() {
		b.Fatal(errs)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		machine := vm.NewVM()
		v, err := machine.Exec(res.Chunk)
		if err != nil || v.AsInt() != fib27 {
			b.Fatal(err, v)
		}
	}
}

func benchWasm(b *testing.B, src string, waits ...string) {
	mod := compile(b, src, waits...)
	ctx := context.Background()
	r := wazero.NewRuntime(ctx)
	defer r.Close(ctx)
	if len(waits) > 0 {
		r.NewHostModuleBuilder(wasmgen.ImportModule).NewFunctionBuilder().
			WithFunc(func(n int64) int64 { return n }).Export("pause").Instantiate(ctx)
	}
	m, err := r.Instantiate(ctx, mod.Wasm)
	if err != nil {
		b.Fatal(err)
	}
	fn := m.ExportedFunction("main")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := fn.Call(ctx)
		if err != nil || res[0] != fib27 {
			b.Fatal(err, res)
		}
	}
}

func BenchmarkFibWasm(b *testing.B)             { benchWasm(b, fibPlain) }
func BenchmarkFibWasmStateMachine(b *testing.B) { benchWasm(b, fibWaiting, "pause") }

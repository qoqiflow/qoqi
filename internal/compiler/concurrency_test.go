package compiler

import (
	"runtime/debug"
	"testing"
	"time"

	qe "github.com/qoqiflow/qoqi/internal/errors"
)

func TestConcurrentCompilesLeaveGCAlone(t *testing.T) {
	old := debug.SetGCPercent(100)
	defer debug.SetGCPercent(old)
	start := func() (chan struct{}, chan struct{}) {
		gate, ready, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			CompileWith("import demo; fn main(){}", "main.qi", func(path string) (string, error) {
				select {
				case <-ready:
				default:
					close(ready)
				}
				<-gate
				return "pub fn f(){}", nil
			}, qe.NewHandler())
		}()
		select {
		case <-ready:
		case <-time.After(3 * time.Second):
			t.Fatal("module not read")
		}
		return gate, done
	}
	a, x := start()
	b, y := start()
	close(a)
	<-x
	close(b)
	<-y
	if n := debug.SetGCPercent(100); n != 100 {
		t.Fatalf("GOGC now %d", n)
	}
}

func TestCapturedOperandsKeepTheirEvaluatedValues(t *testing.T) {
	expectOutput(t, "", `
   let i = 0;
   let xs = [1, 2];
   let bump = fn() -> Int { i = 1; return 5; };
   xs[i] += bump();
   println(xs);
   i = 0;
   println(i, i+0, bump(), i);
   i = 0;
   println(i + bump());
   i = 0;
   i += bump();
   println(i);
 `, "[6, 2]\n0 0 5 1\n5\n5\n")
}

func TestStructuralArraySnapshots(t *testing.T) {
	expectOutput(t, "", `
 let a = [1,2];
 let v: Any = a;
 let copy = v as [Any];
 copy[0] = "abc";
 if v is [Any] { let another = v; another[0] = "hello"; }
 println(a[0]+1);
 let xs: [Any] = [1];
 let x: Any = xs;
 if x is [Int] {
    let detached = x;
    xs[0] = "changed";
    println(detached[0]+1);
 }
 let raw: Any = [a,a];
 if raw is [[Any]] {
     let nested = raw;
     nested[0][0] = "detached";
     println(nested[1][0]);
     println(a[0]);
 }
 let empty: [Int] = [];
 let data: Any = empty;
 let wide = data as [Any];
 wide.push("text");
 println(empty.len());
 `, "2\n2\ndetached\n1\n0\n")
}

func TestStaleArrayFact(t *testing.T) {
	out, _, err := runProgram(t, `fn main() {
   let a: [Any] = [1]; let b: Any = a;
   if b is [Int] { a[0]="hello"; println(b[0]+1); }
 }`)
	if err == nil || out != "" {
		t.Fatalf("stale array read: %q, %v", out, err)
	}
}

func TestNarrowedScalarRead(t *testing.T) {
	expectOutput(t, "", `
 let a: [Any] = [1,2];
 let data: Any = a;
 let change = fn() -> Int {a[0]=4; return 0;};
 if data is [Int] {
    println(data[change()]);
    a[1]="changed";
    println(data[0], data.len());
 }
 `, "1\n4 2\n")
}

package flowtest

import "testing"

func TestStepThroughFunctionValue(t *testing.T) {
	out, err := run(t, `
import std.flow;
import std.flow.{Flow};

step fn read(i: Int) -> Int { return i + 1; }
fn double(i: Int) -> Int { return i * 2; }
fn apply(f: fn(Int) -> Int) -> Int { return f(1); }
struct Tool { invoke: fn(Int) -> Int; }
struct Probe {}
impl Flow<[Int]> for Probe {
    fn run() -> [Int] {
        let tools = [Tool { invoke: read }, Tool { invoke: double }];
        return [read(1), apply(read), apply(x -> read(x)),
            tools[0].invoke(1), tools[1].invoke(2)];
    }
}
fn main() {
    println(apply(read));
    let t = flow.test(Probe {});
    t.replace(read, fn(_i: Int) -> Int { return 42; });
    t.go();
    println(t.calls(read), t.result());
}
`)
	if err != nil || out != "2\n4 [42, 42, 42, 42, 4]\n" {
		t.Fatalf("unexpected calls: %v\n%s", err, out)
	}
}

// The callback is live across a wait. Its first call retries, and the
// second call runs inside a step, where the outer step owns the key.
func TestStepValueAcrossWaitAndRetry(t *testing.T) {
	out, err := run(t, `
import std.flow;
import std.flow.{Flow};
import std.runtime;
import std.time;

step fn read(prefix: String, i: Int) -> String {
    let s = runtime.context().step.expect("inside a step");
    if s.name == "read" && flow.attempt() == 1 { flow.retry("busy", 1.seconds()); }
    return "${prefix}${i}/${s.name}/${s.attempt}";
}
fn invoke(f: fn(String, Int) -> String) -> String {
    return f("item", 7);
}
step fn outer() -> String { return invoke(read); }
struct Probe {}
impl Flow<String> for Probe {
    fn run() -> String {
        let ops = [read];
        wait time.after(1.seconds());
        return invoke(ops[0]) + " " + outer();
    }
}
fn main() {
    let t = flow.test(Probe {});
    t.go().advance(1.seconds());
    println(t.status(), t.calls(read));
    t.advance(1.seconds());
    println(t.status(), t.calls(read), t.calls(outer), t.result());
}
`)
	const want = "waiting 1\ndone 2 1 item7/read/2 item7/outer/1\n"
	if err != nil || out != want {
		t.Fatalf("unexpected attempts: %v\n%s", err, out)
	}
}

func TestStepValueInTaskAndVoidCallback(t *testing.T) {
	out, err := run(t, `
import std.flow;
import std.flow.{Flow};
import std.task;

step fn load() -> Int { return 4; }
step fn save(n: Int) { println("saved", n); }
fn apply(f: fn(Int) -> Void, n: Int) { f(n); }
struct Probe {}
impl Flow<Int> for Probe {
    fn run() -> Int {
        let work = task.start(load);
        let n = (wait work).expect("load");
        apply(save, n);
        return n;
    }
}
fn main() {
    let t = flow.test(Probe {});
    t.replace(load, fn() -> Int { return 9; });
    t.go();
    println(t.status(), t.calls(load), t.calls(save), t.result());
}
`)
	if err != nil || out != "saved 9\ndone 1 1 9\n" {
		t.Fatalf("unexpected task or callback: %v\n%s", err, out)
	}
}

func TestQueuedStepValueAcrossCrashes(t *testing.T) {
	out, err := runQueued(t, `
import std.flow;
import std.flow.{Flow};
import std.time;

step fn charge(amount: Int) -> Result<String, String> within 2.hours() by billing;
fn pay(f: fn(Int) -> Result<String, String>) -> Result<String, String> {
    return f(42);
}
struct Probe {}
impl Flow<Result<String, String>> for Probe {
    fn run() -> Result<String, String> { return pay(charge); }
}
fn main() {
    let t = flow.test(Probe {});
    t.replace(charge, fn(amount: Int) -> Result<String, String> { return Ok("paid ${amount}"); });
    t.go();
    println(t.status(), t.calls(charge), t.result());
    t.everyCrash(fn(trial: flow.Trial<Result<String, String>>) { trial.go(); });
}
`)
	if err != nil || out != "done 1 Ok(\"paid 42\")\n" {
		t.Fatalf("unexpected queued step: %v\n%s", err, out)
	}
}

func TestGenericStepsInFlow(t *testing.T) {
	out, err := run(t, `
import std.flow;
import std.flow.{Flow};
import std.runtime;
step fn read<T>(v: T) -> Result<T, String> {
    println(runtime.context().step.expect("step").name);
    return Ok(v);
}
struct Probe {}
impl Flow<String> for Probe {
    fn run() -> String {
        let i = read(7).expect("int");
        let s = read<String>("ok").expect("string");
        return "${i}/${s}";
    }
}
fn main() {
    let t = flow.test(Probe {});
    t.go();
    println(t.result());
}
`)
	if err != nil || out != "read$Int\nread$String\n7/ok\n" {
		t.Fatalf("%v\n%s", err, out)
	}
}

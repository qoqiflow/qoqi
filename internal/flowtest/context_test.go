package flowtest

import "testing"

// The child is still alive at stage busy. The stage is visible after
// thaw even though it could not become a migration point.
func TestRuntimeContextAcrossWaitAndRetry(t *testing.T) {
	out, err := run(t, `
import std.flow;
import std.flow.{Flow};
import std.runtime;
import std.task;
import std.time;

struct Inspect {}
impl Flow<String> for Inspect {
    fn run() -> String {
        let initial = runtime.context();
        println(initial.flow?.id, initial.flow?.name, initial.flow?.stage, initial.flow?.pass, initial.step);
        stage ready;
        let child = task.start(fn() -> String {
            wait time.after(1.seconds());
            let ctx = runtime.context();
            return "${ctx.task.parent}/${ctx.flow?.stage}/${ctx.flow?.pass}";
        });
        stage busy;
        println((wait child).expect("child"));
        let answer = inspect();
        println(runtime.inFlow(), runtime.inStep(), runtime.context().step, initial.flow?.stage);
        return answer;
    }
}

step fn nested() -> String {
    let ctx = runtime.context();
    return "${ctx.step?.name}/${ctx.step?.attempt}/${ctx.flow?.stage}";
}

step fn inspect() -> String {
    let ctx = runtime.context();
    println(runtime.inFlow(), runtime.inStep(), ctx.step?.key == flow.key(), ctx.step?.attempt, ctx.caller?.function);
    if flow.attempt() == 1 { flow.retry("busy", 1.seconds()); }
    let child = task.start(fn() -> String { return nested(); });
    return (wait child).expect("step child");
}

fn main() {
    let trial = flow.test(Inspect {});
    trial.go().advance(3.seconds());
    println(trial.status(), trial.result(), runtime.inFlow(), runtime.inStep());
}
`)
	const want = `trial Inspect null 0 null
0/busy/2
true true true 1 inspect
true true true 2 inspect
true false null null
done inspect/2/busy false false
`
	if err != nil || out != want {
		t.Fatalf("unexpected context: %v\n%s", err, out)
	}
}

func TestRuntimeContextCancellationAndChildFlow(t *testing.T) {
	out, err := run(t, `
import std.flow;
import std.flow.{Flow};
import std.runtime;
import std.time;

struct Child {}
impl Flow<String> for Child {
    fn run() -> String {
        let ctx = runtime.context();
        return "${ctx.flow?.id}/${ctx.flow?.parent}";
    }
}
struct Parent {}
impl Flow<String> for Parent {
    fn run() -> String {
        let child = flow.start("child", Child {});
        let name = (wait child).expect("child");
        let ctx = runtime.context();
        let reason = wait match {
            case let why = flow.cancelled(): why;
            case time.after(2.days()): "expired";
        };
        let taken = runtime.context();
        wait time.after(1.seconds());
        return "${name} ${ctx.cancellation} ${reason} ${taken.cancellation} ${runtime.context().cancellation}";
    }
}
fn main() {
    let trial = flow.test(Parent {});
    trial.go().cancel("withdrawn").advance(2.seconds());
    println(trial.status(), trial.result(), trial.stopped());
}
`)
	if err != nil || out != "done child/trial null withdrawn withdrawn withdrawn null\n" {
		t.Fatalf("unexpected cancellation: %v\n%s", err, out)
	}
}

// Undo runs on a fresh machine, after the flow has stopped.
func TestRuntimeContextInUndo(t *testing.T) {
	out, err := run(t, `
import std.flow;
import std.flow.{Flow};
import std.runtime;
import std.time;

struct Hold {}
impl Flow<String> for Hold {
    fn run() -> String {
        flow.undo(release, "item");
        stage held;
        wait time.after(2.days());
        return "done";
    }
}
step fn release(item: String) -> Result<Void, String> {
    let ctx = runtime.context();
    println(item, ctx.flow?.id, ctx.flow?.stage, ctx.step?.name, ctx.step?.attempt, ctx.cancellation);
    return Ok(null);
}
fn main() {
    let trial = flow.test(Hold {});
    trial.go().cancel("withdrawn");
    println(trial.status(), trial.stopped());
}
`)
	if err != nil || out != "item trial held release 1 withdrawn\nfailed null\n" {
		t.Fatalf("unexpected undo: %v\n%s", err, out)
	}
}

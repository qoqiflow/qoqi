package flowtest

import "testing"

// Both a parent's scope and a child's scope survive suspension. A step
// runs in a task of its own, given the tenant explicitly on each attempt.
func TestScopedContextSurvivesEveryCrash(t *testing.T) {
	out, err := run(t, `
import std.context;
import std.flow;
import std.flow.{Flow};
import std.task;
import std.time;
struct Tenant { id: String; }
struct Job { id: String; }
fn who() -> String { return context.get<Tenant>()?.id ?? "empty"; }

impl Flow<String> for Job {
    fn run() -> String {
        stage begin;
        let result = context.with(Tenant { id: self.id }, fn() -> String {
            let child = task.start(fn() -> String {
                wait time.after(1.seconds());
                return who();
            });
            let first = (wait child).expect("child");
            let answer = check(context.get<Tenant>().expect("tenant"));
            wait time.after(1.seconds());
            return "${who()}:${first}:${answer}";
        });
        return "${result}:${who()}";
    }
}

step fn check(tenant: Tenant) -> String {
    if flow.attempt() == 1 { flow.retry("busy", 1.seconds()); }
    let initial = who();
    let scoped = context.with(tenant, who);
    return "${initial}/${scoped}/${who()}";
}

fn main() {
    let trial = flow.test(Job { id: "north" });
    trial.everyCrash(fn(t: flow.Trial<String>) {
        t.go().advance(5.seconds());
        if t.result() != "north:north:empty/north/empty:empty" {
            panic("unexpected scope", t.status(), t.stopped(), t.result());
        }
    });
    println(context.isEmpty());
}
`)
	if err != nil || out != "true\n" {
		t.Fatalf("unexpected scoped context: %v\n%s", err, out)
	}
}

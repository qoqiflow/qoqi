package stdlib_test

import "testing"

func TestContextScopes(t *testing.T) {
	expect(t, `
import std.context;
import std.result;
struct Tenant { id: String; }
fn who() -> String { return context.get<Tenant>()?.id ?? "missing"; }
fn reject() -> Result<Int, String> { return Err(who()); }
`, `
    println(context.isEmpty(), who());
    context.with(Tenant { id: "north" }, fn() {
        let before = context.current();
        let failed = result.guard(fn() {
            context.with(Tenant { id: "south" }, fn() {
                println(who(), before.get<Tenant>()?.id);
                panic("abort");
            });
        });
        println(failed?.message, who());
        let answer = context.with(Tenant { id: "east" }, reject);
        println(answer, who());
        println(context.empty().run(who), who());
    });
    println(context.isEmpty(), who());
`, "true missing", "south north", "abort north", `Err("east") north`, "missing north", "true missing")
}

func TestContextKeysAreExactTypes(t *testing.T) {
	expect(t, `
import std.context;
struct Tag<T> { value: T; }
fn read<T>(x: T) -> T {
    return context.with(x, fn() -> T { return context.get<T>().expect("bound"); });
}
`, `
    let original = context.empty().with(Tag<Int> { value: 20 });
    let both = original.with(Tag<String> { value: "north" });
    println(original.has<Tag<String>>(), both.has<Tag<Any>>());
    println(both.get<Tag<Int>>()?.value, both.get<Tag<String>>()?.value);
    let empty: [String] = [];
    let typed = both.with(empty).with<Any>(42).with(7).with<Int?>(null);
    println(typed.has<[String]>(), typed.has<[Int]>(), typed.has<[Any]>());
    println(typed.get<Any>(), typed.get<Int>(), typed.has<Int?>(), typed.get<Int?>());
    println(read(false), read(0), read("ok"));
    println(typed, context.empty(), context.isEmpty());
`, "false false", "20 north", "true false false", "42 7 true null", "false 0 ok", "Context { ... } Context {} true")
}

func TestContextBoundCallbacks(t *testing.T) {
	expect(t, `
import std.context;
fn tenant() -> String { return context.get<String>() ?? "empty"; }
`, `
    let outside = context.bind(tenant);
    let inside = context.with("first", () -> context.bind(tenant));
    context.with("second", fn() {
        println(outside(), inside(), tenant());
    });
    println(inside(), tenant());
`, "empty first second", "first empty")
}

func TestContextTaskInheritance(t *testing.T) {
	expect(t, `
import std.context;
import std.task;
fn read() -> String { return context.get<String>() ?? "empty"; }
fn startChild() -> task.Task<String> {
    return task.start(fn() -> String {
        let inner = context.with("child", fn() -> String {
            task.pause();
            return (wait task.start(read)).expect("grandchild");
        });
        return "${inner}/${read()}";
    });
}
`, `
    let first = context.with("first", startChild);
    let second = context.with("second", startChild);
    let outside = task.start(read);
    context.with("later", fn() {
        println((wait first).expect("first"), (wait second).expect("second"));
        println((wait outside).expect("outside"), read());
    });
    println(context.isEmpty());
`, "child/first child/second", "empty later", "true")
}

// More simultaneous scopes than fit in the small dictionary representation.
func TestContextInterleavedTasks(t *testing.T) {
	expect(t, `
import std.context;
import std.task;
fn verify(n: Int) -> Bool {
    let value = context.with(n, fn() -> Int {
        task.pause();
        return context.get<Int>() ?? -1;
    });
    return value == n && context.get<Int>() == 100;
}
`, `
    let numbers: [Int] = [];
    for i in 0..32 { numbers.push(i); }
    context.with(100, fn() {
        let pending = task.map(numbers, verify);
        let results = (wait pending).expect("tasks");
        println(results.len(), results.contains(false), context.get<Int>());
    });
    println(context.isEmpty());
`, "32 false 100", "true")
}

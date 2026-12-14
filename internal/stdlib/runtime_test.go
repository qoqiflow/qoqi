package stdlib_test

import "testing"

func TestRuntimeContext(t *testing.T) {
	expect(t, `import std.runtime;
import std.task;

step fn calledDirectly() {
    let here = runtime.context();
    println(here.inFlow(), here.inStep(), here.flow, here.step, here.cancellation);
    println(here.caller?.function, here.caller?.file, here.caller?.line);
    println(runtime.context(1).caller?.function, runtime.context(2).caller, runtime.context(-1).caller);
}
`, `
    let ctx = runtime.context();
    println(runtime.inFlow(), runtime.inStep(), ctx.task.id, ctx.task.parent, ctx.task.name);
    println(ctx.program.version?.startsWith("sha256:"));
    calledDirectly();
    let child = task.start(fn() -> Int {
        let info = runtime.context().task;
        println(info.id == task.current(), info.parent, info.name);
        return info.id;
    });
    println((wait child).expect("child"), runtime.context().task.parent);
`, "false false 0 null 0", "true", "false false null null null",
		"calledDirectly test.qi 5", "main null null", "true 0 0/task#1", "1 null")
}

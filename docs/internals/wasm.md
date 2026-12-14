# The WebAssembly backend

How a program runs: the IR is compiled to a WebAssembly module, which runs on [wazero](https://wazero.io) against a runtime written in C. It replaced the bytecode virtual machine, which is gone, and keeps what makes Qoqi Flow what it is: a flow that waits is kept as the state of its execution and taken up at the line it was at, with no replay ([faq](../faq.md)).

```text
qoqi run program.qi               # compiled, then run on a machine
qoqi test, qoqi fmt, qoqi lsp     # the tools written in Qoqi, and the tests, too
qoqi deploy examples/flows        # the program's IR, which the daemon compiles for its machine
```

| Package | |
|--|--|
| `internal/wasmgen` | IR → wasm: the lowering, the classes of functions, the control flow |
| `internal/wasmrt/runtime` | The runtime in the module: heap, collector, texts, arrays, objects, failures. C, built to `runtime.wasm`, which is committed |
| `internal/wasmrt` | The host: instantiates both modules, runs the collector, the natives, the tasks, makes failures what they are to the program and to the person: kind, message, trace |
| `internal/natives` | The natives of the standard library, on values of Go |
| `internal/core` | What the machine and the runtime of flows share: values, runtime errors and their kinds, the outcomes of steps |
| `internal/flowrt` | The runtime of flows, its machines wasm machines (`wasm.go`) |
| `internal/runtest` | Programs run in tests, on a machine set as the test asks |

## Status

Every program runs on wasm: `qoqi run`, `qoqi test` (with the trials of `flow.test`), the tools written in Qoqi, the instances of flows, the tests and the formatter of the daemon, and the sandbox of the fuzz tests.

### Limits

A machine is bounded (`wasmrt.Config`):

- **Depth**: a function that calls another, or loops, counts itself in a word of memory as it starts and out as it leaves; past `MaxDepth` the call fails as a stack overflow, with its trace (a recursion as "N times in a row"), which `attempt` catches.
- **Steps**: each turn of a loop, and each call of a function that calls or loops, burns a unit of fuel (`Steps`). Fuel comes in slices from the host (`host.refuel`): code compiled by wazero cannot be preempted, and a garbage collection of Go waits for every goroutine, so the program comes back into Go every 2^18 steps at most.
- **Interruption**: `Machine.Interrupt` (Ctrl-C, a context done) empties the fuel: a program that runs stops at its next loop or call, one that waits at once. Nothing catches either.
- **Memory**: past `HeapLimit`, the allocation that asked fails where it is, and `attempt` catches it. A collection that leaves less than a sixteenth of the limit free fails the allocation too, rather than collecting again and again for next to nothing. A text joined of others longer than the limit is refused as it is made.
- **Natives**: `Permit` says which the program may call; another fails where it is called.

Every case of `test/e2e/cases` passes (`TestCasesOnWasm`), as do every example project, and the tests of `flowrt`, `flowd` and `flowtest`, with the results the VM gave. A program can be frozen while it waits and thawed in a new machine; a daemon on wasm, killed, takes its instances up where they were.

The natives of the standard library are `internal/natives`: Go functions of values of Go, the program's copied out of its memory and their results copied back, with what they keep (the servers they opened, the databases, the signals listened for, the last refusal) in a `natives.Context` of the program, which the machine makes. `TestTheNativesAsTheVM` calls every one that is a function of its arguments with values of every kind in every place, and compares what each gives with what the VM gave, kept as a digest per native in `testdata/asthevm.txt`. Those that change what they are given (`std.arrays`, the index of `std.dict`) and the common ones of `std.strings` are in the runtime, the latter leaving to Go what its unicode package decides; `is` and `as` too. Those that wait for the world (`std.http`, `std.sql`, `std.io`, `std.os.execute`) let the other tasks go on, and a signal waited for does not keep a program alive.

### Speed

The programs of `test/bench`, each compiled beforehand, a machine made for every run, against the VM as it was before it went (`go test ./test/bench -run '^$' -bench Programs` measures the machine now):

| Program | VM | wasm | |
|--|--|--|--|
| calls | 36 ms | 7 ms | 5× faster |
| shapes | 16 ms | 8.6 ms | 1.9× faster |
| numbers | 91 ms | 49 ms | 1.8× faster |
| calculator | 38 ms | 21 ms | 1.8× faster |
| pipeline | 35 ms | 21 ms | 1.7× faster |
| bodies | 50 ms | 31 ms | 1.6× faster |
| sieve | 22 ms | 15 ms | 1.5× faster |
| words | 30 ms | 25 ms | 1.2× faster |

A text built a part at a time is joined as a rope: 200000 appends take 40 ms. An instance of a flow is a machine thawed, run to its next wait and frozen: 2000 of them take 1.5 s on wasm as on the VM (`TestAnAdvanceThatNeverSettles` of flowtest). `qoqi run` of a program compiled before starts in 7 ms (5 on the VM).

What makes it so:

- **The code**: a function is wasm's own loops, blocks and ifs (see [control flow](#control-flow)); arithmetic on what the checker knows are numbers is written in wasm, so is a comparison of two texts that are the same object, of other lengths or of one byte; arrays and fields are read and written in the code, a field through an inline cache (a shape and a slot, in the statics); a struct made where one was made before is made with the shape the first had once its fields were set, which the site keeps, each field written in its slot; a chain of `+` of texts is one join; a method of a trait is found in a table of its type's methods, by a number its name gets; `is Name` compares the name of the shape's type with the text the compiler made.
- **The runtime** is compiled as one unit, so its small functions are inlined; a text of 1 KB or more joined of two is the two (a rope) until its bytes are asked for.
- **The machines**: every machine of the process shares one wazero runtime, where each module is compiled once, and kept in the user's cache for the next process; the host functions find their machine in the context of the call. A machine closed leaves its instance to the next of the same program, which clears what the last one used and writes over it the memory the program starts with.

`QOQI_WASM_CALLS=1` counts the calls of every function inside the modules, which a profile of Go does not see, and prints the commonest when a machine closes.

## Two modules, one memory

The runtime is a module of its own (`rt`), which exports its memory and its functions; the program's module imports both. The memory is laid out:

```text
0      16 MODE  20 REASON              the words the generated code reads
1024   the runtime's data and stack
__heap_base   the statics: every text the compiler made, as objects
              the heap: objects one after the other, up to heap_top
```

A value is a NaN-boxed `i64`, as the VM's was; a heap value holds an address in memory. The objects are laid out in `runtime/rt.h`, which the host (`convert.go`) and the generator (`lower.go`, `emit.go`) follow.

## One way to interrupt anything: unwinding

A failure, a collection, a wait, a task giving the turn: each is the runtime or the host setting `MODE` to unwinding with a `REASON`, and returning. After every call that can lead there, the generated code looks at `MODE`:

- **a failure** (`R_THROW`): a function with a handler there (a `defer`, or `attempt`) goes on at it; the others tell the runtime where they were (`rt_trace`, which makes the stack of the failure) and return;
- **anything else** (`R_GC`, `R_WAIT`, ...): the function writes its registers and where it was into a frame, on a stack in memory, and returns. The host does what was asked, then calls the entry again with `MODE` set to rewinding: every function takes its frame back and makes the call it was in again; the last frame taken back sets `MODE` to running, and that call happens for real.

So a function can be taken up in its middle. What it pays depends on what it can do, worked out over the call graph:

| Class | Can | Pays |
|--|--|--|
| pure | neither fail nor be suspended | nothing: plain wasm |
| throw | fail | a test of `MODE` after the calls that can fail |
| suspend | also be collected around, wait, give the turn | that, and frames, written only while unwinding |

The IR knows what type the checker gave some registers (`ir.Function.Types`), so `a + b` on two Ints is written in wasm, the overflow included, with no call; a function of numbers is pure or throw.

### Control flow

A function is cut into cases: its blocks, and in a function that can be suspended, one more at every call that can suspend it, which rewinding makes again. Some cases are entries: the first, those a rewind comes back to, the handlers a failure goes to. The function is a loop around one block per entry, a `br_table` on the state (the entry's number) going to it; each entry starts a region, the cases it reaches without another entry, whose control flow is wasm's own, as Ramsey's "Beyond Relooper" (ICFP 2022) writes it from the dominator tree: a case a branch goes back to is a `loop`, one more than one branch comes to is written after a `block` that the case dominating it opens, one reached from one place is written there (`structure.go`). Only a branch to another entry goes back to the dispatch; one to the entry written next falls into it.

### The collector

Mark and sweep, objects never moved. It runs only when the program is unwound: a function that allocates asks for room first (`gc_room`), and when there is none it signals `R_GC` and returns without doing anything. Every function on the way keeps its frame, so every value the program holds is in memory; the host calls `rt_collect`, whose roots are the frames, the globals, what the runtime keeps, and the program goes on by rewinding, making the allocation again. Nothing ever needs to be pinned in the generated code, and no register of the machine can hold a pointer the collector does not see.

A host function that makes a result (a native) holds the collector off while it does (`rt_inhibit`): it never suspends the program, so it costs its callers no frames.

### Calling the program back

The runtime cannot call a function of the program: only generated code may, since the program may be suspended inside it. Where a native would call the program — a `show` while printing, an `==` of a type that implements `Equal`, `attempt` — the runtime stops at the value it needs a method for and says which; a helper written in the IR (`helpers.go`) calls it, hands its answer over, and asks again.

### Tasks

A task gives the turn by unwinding with `R_YIELD`: the host puts its frames aside in the runtime (`rt_task_save`), where the collector sees them, and rewinds the next task after taking its frames back (`rt_task_load`). The scheduler is the host's (`tasks.go`) and passes the turn in the order the VM did, so programs print the same things in the same order. A task starts at `$call0`, a helper that calls the function it runs.

### Go code that waits

A host function runs on the goroutine of the program: while it does, no task goes on. One that has to wait — a native for the world (a request, a row), a hook of the runtime of flows for a step to come back — runs on a goroutine of its own instead (`hooks.go`), and talks with the host function that started it. When it parks, the host function unwinds its task as `std.task` does, and the others go on; once the task may go on, it is rewound, the host function is called again and lets the goroutine go on. When it ends, the host function returns what it gave. The goroutine touches the machine only while the host function waits for it.

The natives that wait are compiled as functions that can suspend (`wasmrt.Waits`); they hand what they wait for to the machine (`natives.Context.Blocking`, `Background` for a signal, which does not keep the program alive).

### Flows

A step keeps its function index and metadata when passed as a value. Its WebAssembly table slot leads to a generated helper that uses the same step dispatch as a direct call. The named export still leads to the body, which lets the runtime execute a scheduled attempt without dispatching it again.

A call of a step asks the host first (`$step_ask`): the `OnStep` hook may answer it, with what the step returned once, or have the program call it. The hook may wait for the step to come back, or for the clock, on its goroutine. `stage name;` tells the `OnStage` hook (`$stage`), with the variables alive there; `StartAtStage` makes the frame the function has at that call (the generator says where each variable is, `wasmgen.StageInfo`) and rewinds it. A step runs in a task of its own (`RunStep`); in the newest version, when it has the step as it was, in a machine of that module. The runtime of flows is handed values of Go (`core.Value`), copied out of the machine's memory (`Machine.Out`).

`flowrt/wasm.go` gives the runtime of flows its machines. A version of a program is its IR (`internal/program`: the IR encoded as `qoqi.ir/1`, its manifest, the lines of source its places name), which is what is deployed and kept in the store; its fingerprint is the hash of its code. The module of a version is made of its IR where it runs, once (`wasmrt.ModuleOf`, kept with the program and, by fingerprint, for the few versions made last); a deploy compiles it first (`flowrt.Prepare`), and a program this daemon cannot compile is refused.

### Freezing

When no task can go on, every task is unwound: its registers and where it is are frames in memory, and the runtime keeps everything else in memory too. So a frozen program (`Machine.Freeze`, from the `OnIdle` hook) is the memory of the module up to the end of the heap — collected first, the collector zeroing what it frees, then the blocks of 1 KB that differ from the memory the program starts with, deflated when they are many — and what the scheduler knows of the tasks (`qoqi.wasm/1`). A task that waits in a hook is kept at the call, which it makes again once taken up; the tasks of steps under way are not kept. `flowrt.Where` reads where its tasks are. `Thaw` makes a new machine of it on the same module (`ModuleID`: the runtime and the program), and `Resume` goes on: each task, rewound when its turn comes, finds the function it waited in returning. An instance frozen by a qoqi whose module was another (its runtime or its generator changed since) is not thawed: the runtime of flows plays it again from its last stage, in the newest version, as an instance that moves to a new version is (`replayElsewhere`), its steps found by their keys; one that cannot be is stopped (`F0104`).

## Checks

- **`runtime.wasm` is committed**, so that building qoqi needs no C compiler. The CI builds it again from `runtime/` with clang 18 and fails if it differs: run `make` in `internal/wasmrt/runtime` after changing the sources, and commit what it builds.
- **`wasmgen` is tested on its own** (`gen_test.go`): the module it makes is valid, the same for the same program, holds what main reaches, and tells the host what it has to know. What the programs do is tested where they run.

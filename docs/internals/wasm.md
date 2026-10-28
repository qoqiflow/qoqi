# The WebAssembly backend

A second way to run a program, beside the virtual machine: the IR is compiled to a WebAssembly module, which runs on [wazero](https://wazero.io) against a runtime written in C. It is meant to replace the virtual machine, and keeps what makes Qoqi Flow what it is: a flow that waits is kept as the state of its execution and taken up at the line it was at, with no replay ([faq](../faq.md)).

```text
qoqi run --wasm program.qi        # or QOQI_BACKEND=wasm qoqi run program.qi
qoqi serve --wasm                 # the instances of flows on wasm
qoqi deploy --wasm examples/flows # each program's module sent with its bytecode
```

| Package | |
|--|--|
| `internal/wasmgen` | IR → wasm: the lowering, the classes of functions, the state machines |
| `internal/wasmrt/runtime` | The runtime in the module: heap, collector, texts, arrays, objects, failures. C, built to `runtime.wasm`, which is committed |
| `internal/wasmrt` | The host: instantiates both modules, runs the collector, the natives, the tasks, makes failures what the VM's are |
| `internal/flowwasm` | The runtime of flows (`flowrt.Machine`) on wasm machines |

## Status

Every case of `test/e2e/cases` passes (`TestCasesOnWasm`), as do every example project, and the tests of `flowrt`, `flowd` and `flowtest` with `QOQI_BACKEND=wasm`, with the same results as on the VM. A program can be frozen while it waits and thawed in a new machine; a daemon on wasm, killed, takes its instances up where they were.

Most natives of the standard library run on a VM of their own, their arguments copied there and their results copied back. Those that change what they are given (`std.arrays`, the index of `std.dict`) and the common ones of `std.strings` are in the runtime, the latter leaving to the host what Go's unicode package decides; `is` and `as` too. Those that wait for the world (`std.http`, `std.sql`, `std.io`, `std.os.execute`) let the other tasks go on, as on the VM.

### Speed

`go test ./internal/wasmrt -run '^$' -bench Programs`, the programs of `test/bench`, each compiled beforehand, a machine made for every run:

| Program | VM | wasm | |
|--|--|--|--|
| calls | 36 ms | 10 ms | 3.7× faster |
| numbers | 93 ms | 72 ms | 1.3× faster |
| shapes | 17 ms | 16 ms | the same |
| calculator | 45 ms | 47 ms | about the same |
| pipeline | 39 ms | 42 ms | about the same |
| bodies | 51 ms | 54 ms | 1.05× slower |
| words | 35 ms | 39 ms | 1.1× slower |
| sieve | 24 ms | 29 ms | 1.2× slower |

An instance of a flow is a machine thawed, run to its next wait and frozen: 2.8 ms on wasm, 0.7 ms on the VM (`TestAnAdvanceThatNeverSettles` of flowtest, 2000 times).

What makes it so: arithmetic on what the checker knows are numbers is written in wasm; arrays and fields are read and written in the code, a field through an inline cache (a shape and a slot, in the statics); a method of a trait is found in a table of its type's methods, by a number its name gets; `is Name` compares the name of the shape's type with the text the compiler made, which it makes once; the runtime is compiled as one unit, so its small functions are inlined; every machine of the process shares one wazero runtime, where each module is compiled once (the host functions find their machine in the context of the call), and instantiates its modules under names of its own. What would make it faster: structured control flow in place of the dispatch loop (sieve is that), objects made with their final shape, texts joined without copying.

## Two modules, one memory

The runtime is a module of its own (`rt`), which exports its memory and its functions; the program's module imports both. The memory is laid out:

```text
0      16 MODE  20 REASON              the words the generated code reads
1024   the runtime's data and stack
__heap_base   the statics: every text the compiler made, as objects
              the heap: objects one after the other, up to heap_top
```

A value is a NaN-boxed `i64`, exactly as the VM's (`internal/vm/value.go`); a heap value holds an address in memory. The objects are laid out in `runtime/rt.h`, which the host (`convert.go`) and the generator (`lower.go`, `emit.go`) follow.

## One way to interrupt anything: unwinding

A failure, a collection, a wait, a task giving the turn: each is the runtime or the host setting `MODE` to unwinding with a `REASON`, and returning. After every call that can lead there, the generated code looks at `MODE`:

- **a failure** (`R_THROW`): a function with a handler there (a `defer`, or `attempt`) goes on at it; the others tell the runtime where they were (`rt_trace`, which makes the stack of the failure) and return;
- **anything else** (`R_GC`, `R_WAIT`, ...): the function writes its registers and where it was into a frame, on a stack in memory, and returns. The host does what was asked, then calls the entry again with `MODE` set to rewinding: every function takes its frame back and makes the call it was in again; the last frame taken back sets `MODE` to running, and that call happens for real.

So a function is a state machine: its blocks, and one more case after every call that can suspend it, are the cases of a loop a `br_table` dispatches. What it pays depends on what it can do, worked out over the call graph:

| Class | Can | Pays |
|--|--|--|
| pure | neither fail nor be suspended | nothing: plain wasm |
| throw | fail | a test of `MODE` after the calls that can fail |
| suspend | also be collected around, wait, give the turn | that, and frames, written only while unwinding |

The IR knows what type the checker gave some registers (`ir.Function.Types`), so `a + b` on two Ints is written in wasm, the overflow included, with no call; a function of numbers is pure or throw.

### The collector

Mark and sweep, objects never moved. It runs only when the program is unwound: a function that allocates asks for room first (`gc_room`), and when there is none it signals `R_GC` and returns without doing anything. Every function on the way keeps its frame, so every value the program holds is in memory; the host calls `rt_collect`, whose roots are the frames, the globals, what the runtime keeps, and the program goes on by rewinding, making the allocation again. Nothing ever needs to be pinned in the generated code, and no register of the machine can hold a pointer the collector does not see.

A host function that makes a result (a native) holds the collector off while it does (`rt_inhibit`): it never suspends the program, so it costs its callers no frames.

### Calling the program back

The runtime cannot call a function of the program: only generated code may, since the program may be suspended inside it. Where the VM calls the program from a native — a `show` while printing, an `==` of a type that implements `Equal`, `attempt` — the runtime stops at the value it needs a method for and says which; a helper written in the IR (`helpers.go`) calls it, hands its answer over, and asks again.

### Tasks

A task gives the turn by unwinding with `R_YIELD`: the host puts its frames aside in the runtime (`rt_task_save`), where the collector sees them, and rewinds the next task after taking its frames back (`rt_task_load`). The scheduler is the host's (`tasks.go`) and passes the turn in the order the VM does, so programs print the same things in the same order. A task starts at `$call0`, a helper that calls the function it runs.

### Go code that waits

A host function runs on the goroutine of the program: while it does, no task goes on. One that has to wait — a native for the world (a request, a row), a hook of the runtime of flows for a step to come back — runs on a goroutine of its own instead (`hooks.go`), and talks with the host function that started it. When it parks, the host function unwinds its task as `std.task` does, and the others go on; once the task may go on, it is rewound, the host function is called again and lets the goroutine go on. When it ends, the host function returns what it gave. The goroutine touches the machine only while the host function waits for it.

The natives that wait are compiled as functions that can suspend (`wasmrt.Waits`); the VM they run on hands what it waits for to the host (`vm.SetBlocking`).

### Flows

A call of a step asks the host first (`$step_ask`): the `OnStep` hook may answer it, with what the step returned once, or have the program call it. The hook may wait for the step to come back, or for the clock, on its goroutine. `stage name;` tells the `OnStage` hook (`$stage`), with the variables alive there; `StartAtStage` makes the frame the function has at that call (the generator says where each variable is, `wasmgen.StageInfo`) and rewinds it. A step runs in a task of its own (`RunStep`); in the newest version, when it has the step as it was, in a machine of that module. The runtime of flows is handed values of a VM, copies kept for as long as the machine (`Machine.Out`).

`flowwasm` gives `flowrt` its machines. The runtime names a program by its bytecode; the module of a chunk is made from the IR the compiler kept for it (`compiler.Compiled`), or came with the version deployed (`Package.Wasm`, made for one runtime: `wasmrt.Pack`). A version with neither, and an instance the VM froze, run on the VM.

### Freezing

When no task can go on, every task is unwound: its registers and where it is are frames in memory, and the runtime keeps everything else in memory too. So a frozen program (`Machine.Freeze`, from the `OnIdle` hook) is the memory of the module up to the end of the heap — the blocks of it that are not zeros, deflated — and what the scheduler knows of the tasks (`qoqi.wasm/1`). A task that waits in a hook is kept at the call, which it makes again once taken up; the tasks of steps under way are not kept. `vm.Where` reads where its tasks are, as it does for the VM's. `Thaw` makes a new machine of it on the same module (`ModuleID`: the runtime and the program), and `Resume` goes on: each task, rewound when its turn comes, finds the function it waited in returning. A program frozen by the VM (`qoqi.vm/2`) cannot be taken up here.

## What is left

- **The natives in the runtime or the host directly**, without a VM to run on; then `internal/vm` goes. The runtime of flows is handed values of a VM too (`flowrt.Machine`), which would become data.
- **Speed**: structured control flow in place of the dispatch loop (sieve is that), objects made with their final shape, texts joined without copying; a thaw without growing the memory twice.
- **A version deployed without its module**, read back from a store by an older daemon, runs on the VM: an instance wasm froze in it cannot be taken up there.
- **A step run in the newest version** runs while the other tasks wait.

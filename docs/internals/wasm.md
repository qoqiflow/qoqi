# The WebAssembly backend

A second way to run a program, beside the virtual machine: the IR is compiled to a WebAssembly module, which runs on [wazero](https://wazero.io) against a runtime written in C. It is meant to replace the virtual machine, and keeps what makes Qoqi Flow what it is: a flow that waits is kept as the state of its execution and taken up at the line it was at, with no replay ([faq](../faq.md)).

```text
qoqi run --wasm program.qi        # or QOQI_BACKEND=wasm qoqi run program.qi
```

| Package | |
|--|--|
| `internal/wasmgen` | IR → wasm: the lowering, the classes of functions, the state machines |
| `internal/wasmrt/runtime` | The runtime in the module: heap, collector, texts, arrays, objects, failures. C, built to `runtime.wasm`, which is committed |
| `internal/wasmrt` | The host: instantiates both modules, runs the collector, the natives, makes failures what the VM's are |

## Status

Every case of `test/e2e/cases` passes (`TestCasesOnWasm`), and every example project but `flows`, which needs the runtime of flows: that is what is left (see [what is left](#what-is-left)). A program can be frozen while it waits and thawed in a new machine.

Most natives of the standard library run on a VM of their own, their arguments copied there and their results copied back. Those that change what they are given (`std.arrays`, the index of `std.dict`) and the common ones of `std.strings` are in the runtime, the latter leaving to the host what Go's unicode package decides; `is` and `as` too.

### Speed

`go test ./internal/wasmrt -run '^$' -bench Programs`, the programs of `test/bench`, each compiled beforehand, a machine made for every run (about 2 ms):

| Program | VM | wasm | |
|--|--|--|--|
| calls | 36 ms | 11 ms | 3.3× faster |
| calculator | 38–60 ms | 41 ms | about the same |
| numbers | 91 ms | 79 ms | 1.15× faster |
| pipeline | 40 ms | 39 ms | the same |
| bodies | 49 ms | 53 ms | 1.1× slower |
| shapes | 16 ms | 24 ms | 1.5× slower |
| sieve | 22 ms | 35 ms | 1.6× slower |
| words | 32 ms | 45 ms | 1.4× slower |

What makes it so: arithmetic on what the checker knows are numbers is written in wasm; arrays and fields are read and written in the code, a field through an inline cache (a shape and a slot, in the statics); a method of a trait is found in a table of its type's methods, by a number its name gets; `is Name` compares the name of the shape's type with the text the compiler made, which it makes once; the runtime is compiled as one unit, so its small functions are inlined; compiled modules are kept for the life of the process. What would make it faster: structured control flow in place of the dispatch loop (sieve is that), objects made with their final shape, texts joined without copying.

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

A task gives the turn by unwinding with `R_YIELD`: the host puts its frames aside in the runtime (`rt_task_save`), where the collector sees them, and rewinds the next task after taking its frames back (`rt_task_load`). The scheduler is the host's (`tasks.go`) and passes the turn in the order the VM does, so programs print the same things in the same order. A task starts at `$call0`, a helper that calls the function it runs. While a native blocks (reading a file, the network), the other tasks do not go on, unlike on the VM.

### Freezing

When no task can go on, every task is unwound: its registers and where it is are frames in memory, and the runtime keeps everything else in memory too. So a frozen program (`Machine.Freeze`, from the `OnIdle` hook) is the memory of the module up to the end of the heap, deflated, and what the scheduler knows of the tasks (`qoqi.wasm/1`). `Thaw` makes a new machine of it on the same module (`ModuleID`: the runtime and the program), and `Resume` goes on: each task, rewound when its turn comes, finds the function it waited in returning. A program frozen by the VM (`qoqi.vm/2`) cannot be taken up here.

## What is left

- **Flows**: `flowrt` drives the VM directly (`vm.Chunk` is the deployed program, the hooks `OnStep`, `OnIdle`, `OnStage` block in a task's goroutine, `vm.Freeze`). It needs to drive a machine it does not know the kind of, and the wasm machine to do what the VM does there: steps as host functions that wait, `StartAtStage` as a frame made at the stage and rewound, the natives of `std.flow`.
- **Speed**: see above.
- **The natives in the runtime or the host directly**, without a VM to run on; then `internal/vm` goes.
- **A native that blocks** (a file, the network) holds every task until it returns; on the VM the others go on meanwhile.

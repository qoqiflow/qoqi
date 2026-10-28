# WebAssembly backend: proof of concept

Whether the custom virtual machine can give way to WebAssembly without giving up what makes Qoqi Flow what it is: a flow that waits is kept as the state of its execution, and taken up at the line it was at, with no replay ([faq](../faq.md)). WebAssembly's own stack cannot be read or written, so the compiler makes the stack something the module keeps in its memory.

This is a proof of concept, not a backend: `internal/wasmgen` (IR to wasm) and `internal/wasmrt` (the host, on [wazero](https://wazero.io)), beside the virtual machine, used by nothing but their tests.

```text
go test ./internal/wasmrt -v
go test ./internal/wasmrt -run '^$' -bench .
```

## What it shows

| | |
|--|--|
| A program frozen at each of its waits, and every time taken up in a **new** wazero runtime from the frozen bytes alone, goes on exactly where it was | `TestFreezesAtEveryWaitAndThawsInANewRuntime` |
| A wait 21 calls deep in a recursion: every frame comes back with its registers (2.7 KB of frames) | `TestAWaitDeepInARecursion` |
| Only the functions that can reach a wait are compiled with frames; the others are ordinary wasm | `TestOnlyWhatCanWaitHasFrames`, `TestOrdinaryCode` |
| A frozen program is refused by any module but the one that froze it | `TestAnotherModuleRefusesTheFrozenProgram` |

## How it works

**A function is a state machine.** Its IR blocks, and one more case after every call that can wait, are the cases of a loop that a `br_table` dispatches:

```text
loop
  block ... block
    br_table state        ;; jump to the case the state names
  end  <case 0>           ;; a case falls into the next, or sets the state and goes back to the loop
  ...
end  <case n-1>
```

**Which functions can wait** is worked out from the call graph: the host's functions that wait (here, every `extern fn` the host says waits), then every function that calls one, to a fixed point. The compiler already knows which calls reach the world ([steps](../concepts/steps.md)); this is the same kind of knowledge.

**Waiting unwinds.** Two globals of the module: `qoqi_mode` (running, unwinding, rewinding) and `qoqi_sp`, the top of a stack of frames in the linear memory. A host function that waits sets the mode to unwinding and returns. Each function on the way sees it after its call, writes its registers and its state into a frame, pushes it, and returns. The host then keeps the memory and `qoqi_sp`: that is the program while it waits (`qoqi.wasm/0`).

**Thawing rewinds.** The host writes the memory into a new instance, sets the mode to rewinding and calls the entry. Each function sees it on entry, pops its frame (the outermost function was pushed last, so it pops first) and jumps to the case of the call it was in, which makes the call again; at the bottom, the host function that waited sets the mode back to running and returns the value of the wait.

## What it costs

`fib(27)`, the worst case for frames: nothing but calls. Xeon, 2 cores.

| | time | |
|--|--|--|
| Virtual machine | 17.0 ms | |
| wasm, ordinary code | 2.2 ms | 7.6× faster |
| wasm, compiled with frames | 4.2 ms | 1.9× the ordinary code, 4× faster than the VM |

Honest reading: the wasm numbers are flattered. The PoC's values are raw `i64`, with no tag and no overflow check, where the VM checks every operation (48-bit ints, `integer overflow`). A real backend pays for those checks too. The cost of frames, by contrast, is overstated: nothing here keeps only the live registers, and the state machine is a plain dispatch loop rather than structured control flow.

## What it leaves out

Everything a real backend needs, in roughly the order it would be built:

- **Values.** Only `Int` and `Bool`, as raw `i64`. Next: the VM's NaN-boxing (`internal/vm/value.go`) in `i64`, overflow checks, floats.
- **A heap and its collector** in the linear memory, with the frames as its roots: structs, enums, arrays, strings, maps. The frozen state then holds the live heap (a collection before freezing), not just the stack.
- **Closures, methods of traits, `OpGetMethod`**: calls to a value. The analysis of what can wait must then follow types, or assume the worst.
- **Exceptions, `defer`, tasks**: `OpTry`, unwinding through `defer`, several tasks each with its own stack of frames.
- **The natives** (`internal/vm/native_*.go`) as host functions, and the steps and waits of `std.flow` as the functions that wait.
- **Freezing only the live registers**, and **structured control flow** in place of the dispatch loop (a relooper), so ordinary code costs what plain wasm costs.
- **flowrt**: freeze and thaw through `wasmrt` instead of `vm.Freeze`. A flow frozen as `qoqi.vm/2` cannot be taken up as `qoqi.wasm/0`.

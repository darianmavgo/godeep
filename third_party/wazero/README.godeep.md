# wazero, as godeep uses it

[wazero](https://github.com/tetratelabs/wazero) v1.12.0 (Apache 2.0, see LICENSE),
copied in 2026-12-24 and used through a `replace` in godeep's go.mod. Only the
packages that godeep builds with are here, without their tests.

Compiled WebAssembly can't be preempted by Go. An endless loop would hold its
processor for good, and stop the whole program at the next garbage collection,
which waits for every goroutine. Upstream's `WithCloseOnContextDone` has each turn
of a loop go through Go, and starts a goroutine for each call. godeep's way:

| Change | Why |
|---|---|
| `frontend/lower.go` `burnFuel` | Each turn of a loop, and each call of a function that calls others, takes one from a number in the execution context. Go is asked only when it is used up: every 16384 (`wazevoapi.Fuel`) |
| `ssa` `OpcodeBurnFuel`, `backend/isa/amd64` `burnFuel`, `CompileBurntSequence` | On amd64 that is one instruction, a jump and a call that is rarely made and saves all registers, so the code around it stays as good as without. On arm64 it is made of ordinary instructions, which cost more; its speed is not measured |
| `internal/engine/interpreter` `burnFuel` | The same count in the interpreter, at each turn of a loop and each call. Upstream looks at loops only, so a tree of calls went on to its end. wazero makes no machine code for GOOS=godeep: on GoDeep all WebAssembly runs here, and the arm64 row above is only for other systems on arm64 |
| `internal/wasm` `Code.Calls` | Which functions call others |
| `call_engine.go` | Go then asks the context itself (`ctx.Err()`), on the goroutine of the call. A module that was stopped stays open, as in V8 |
| `wazevoapi/offsetdata.go`, `module_engine.go` | The place of that number and its first value |
| `experimental/memory.go` `WithSharedMemory`, `Waits`, `SharedMemory`; `internal/wasm/memory.go`, `store.go` | Workers of a page have a runtime each and share one memory. Scripts change its bytes and wait at its addresses too (`pkg/web/v8/wasmshare.go`), and a wait ends with its call's context |
| `experimental/frames.go`, `internal/expctxkeys/places.go`, `frames.go` of both engines, `internal/wasm` `Module.Places`, `runtime.go`, `interpreter/compiler.go`, `interpreter.go`, `wazevo/engine.go`, `call_engine.go` | A module compiled with `experimental.WithPlaces` keeps the place in the file of each instruction that calls or traps, and `experimental.Walker` tells which functions of modules are running in a call, or were when it trapped. The stacks of errors and the developer tools show them (`pkg/web/v8/wasmscript.go`) |
| `internal/wasm/store.go` `hidden` | What a module doesn't export has a name too (`\0#3`), for the developer tools (`wasmbin.HiddenName`) |
| `internal/platform/time.go`, `crypto.go`, `internal/sys/sys.go` | Programs that are given no clock or source of random numbers have the real ones, not made-up values |

Cost in eight WebAssembly programs of JetStream 3: between 4% less and 6% more time on an Intel or AMD
processor, and a loop of two instructions takes twice as long. The machine code of
scripts (`pkg/web/v8/native`) is compiled without it, as it has a count of its own.

Tests: `pkg/web/v8` `TestEndlessWasm` (compiled and interpreted), and `wasmstop test` in godeep's shell on the machine
itself. `wasmstop off` runs the WebAssembly of pages without the check. Upgrading: copy the new version over this
one, then put back the rows above.

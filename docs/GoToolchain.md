# Running the Go Toolchain Inside `godeep`

This document describes what each tool in the Go toolchain needs in order to run natively inside `godeep` (`GOOS=godeep GOARCH=arm64`), and what modifications are required in the `goos-godeep-goarch-arm64` toolchain fork to make self-hosting possible.

---

## 1. Per-Tool Dependencies Inside `godeep`

Every tool in `cmd/*` is written in pure Go (no `cgo` required when `CGO_ENABLED=0`), so the blockers are **OS/stdlib interfaces** (`os`, `os/exec`, `syscall`, `runtime`), not C libraries.

| Tool (`cmd/...`) | Pure Go? | Filesystem / VFS Needs | Process / IPC Needs | Notes for Running Inside `godeep` |
|---|---|---|---|---|
| **`cmd/gofmt`** | Yes | Read/write `.go` files, `os.Stat`, `os.ReadDir`, atomic rename (`-w`) | None (single process, stdin/stdout) | Easiest first tool. Only needs `os` file I/O bridged to `*vfs.NS`. |
| **`cmd/doc`** | Yes | Read `GOROOT/src` + module source tree | None | Needs read-only `os.Open`/`os.ReadDir` over `GODEEPDATA:/goroot` or `host:`. |
| **`cmd/vet`** | Yes | Read `.go` sources + build cache / export data | Invoked by `cmd/go` (or standalone via `go/analysis`) | Standalone `unitchecker` needs `os` file I/O; `go vet` also needs `cmd/go` action graph. |
| **`cmd/asm`** | Yes | Read `.s` + `go_asm.h` + `textflag.h`, write `.o` archive | None (single process) | Pure Go (`cmd/internal/obj`). Only needs `os` file I/O + ~64–128 MB heap. |
| **`cmd/compile`** | Yes | Read `.go` sources + imported `.a` export data, write `.o` | None (single process; uses goroutines internally for `-c=N`) | Pure Go (`cmd/compile/internal/*`). Needs `os` file I/O, `os.CreateTemp`, and ~256–512 MB RAM for large packages. |
| **`cmd/link`** | Yes | Read `.a`/`.o` archives, write ELF binary | None (single process; uses `mmap` optionally, falls back to `Read`/`Write`) | Pure Go (`cmd/link/internal/*`). Needs `os` file I/O, `os.Chmod` (no-op on FAT32), and ~256–512 MB RAM. |
| **`cmd/go`** | Yes | Full read/write `GOROOT`, `GOPATH`, `GOCACHE`, `TMPDIR`, `os.Getwd`/`Chdir`, `os.MkdirAll`, `os.RemoveAll`, file locking (no-op or mutex) | **Spawns** `compile`, `asm`, `link`, `vet`, `test` binaries via `os/exec`; captures stdout/stderr via `os.Pipe` | Biggest hurdle: `cmd/go` orchestrates tools via `os/exec.Command`. In `godeep`, this must dispatch to in-process `proc.Spawn` (or compiled tool entrypoints) using `io.Pipe`. |
| **`cmd/go test`** | Yes | Same as `cmd/go` + writes test binary | Compiles & **executes** the generated test binary | Requires either an in-kernel ELF loader / JIT or dynamic `yaegi`/interpreter for running newly compiled test code in `godeep`'s single address space. |
| **`cmd/pprof`** | Yes | Read profile files (`ram:/cpu.pprof`) | Optional (`dot`/`graphviz` not needed for `top`/`list`/`traces`) | Text modes (`top`, `peek`, `traces`) are pure Go and work with `os` file I/O. |

---

## 2. Required Modifications in `goos-godeep-goarch-arm64`

To run the Go stdlib (`os`, `os/exec`, `io/fs`) and `cmd/*` tools directly inside `godeep`, the custom Go fork (`goos-godeep-goarch-arm64`) needs the following changes:

### A. `syscall` & `internal/syscall/godeep` — Pluggable Kernel Hooks
Currently `GOOS=godeep` stubs out file, pipe, and process syscalls with `ENOSYS` (`not implemented on godeep`). Add a small set of linknamed/registered kernel hooks (similar to `runtime/goos`) that `kernel.Boot` wires to the current `Proc`'s capabilities:
- **Filesystem (`vfs.NS`)**: `Open`, `Read`, `Write`, `Seek`, `Stat`, `Lstat`, `ReadDir`, `Mkdir`, `Remove`, `Rename`, `Truncate`, `Getwd`, `Chdir`.
  - Resolve POSIX paths (`/GODEEPDATA/...`, `/ram/...`) and relative paths against the `Proc`'s `Cwd`.
  - `Chmod` / `Chown` / `Utimes` / `Fsync`: succeed as no-ops on FAT32/memfs.
- **Pipes (`os.Pipe`)**: Back `os.Pipe()` with an in-memory `io.Pipe()` / ring-buffer file descriptor in `syscall` so `os/exec`, `cmd/go`, and `mvdan.cc/sh/v3` pipelines work natively on `GOOS=godeep`.
- **Standard I/O FDs (`0`, `1`, `2`)**: Route `os.Stdin`, `os.Stdout`, `os.Stderr` to the current `proc.Proc`'s `Stdin`/`Stdout`/`Stderr` (keyed by goroutine/proc context or per-Proc FD table).

### B. `os/exec` — In-Process Tool Dispatch (`proc.Spawn`)
`godeep` has no `fork`/`exec` or MMU process isolation:
- Intercept `os/exec.Cmd.Start()` / `Wait()` on `GOOS=godeep`.
- When `cmd/go` invokes `$GOROOT/pkg/tool/godeep_arm64/{compile,asm,link,vet}`:
  - Dispatch directly to the compiled-in `main()` entrypoint (registered via `prog.Register` or a `toolRegistry` map) inside a supervised `proc.Spawn` goroutine with its own `os.Args`, `Env`, `Dir`, `Stdin`, `Stdout`, and `Stderr` pipes.
- Isolate package-level globals in `cmd/compile`, `cmd/asm`, and `cmd/link` (or serialize invocations with a mutex) because upstream Go compiler/linker packages assume a fresh OS process per invocation and keep global state.

### C. `runtime` & Build Constraints
- **Build tags**: Ensure `godeep` is recognized alongside `unix`/`wasip1` where appropriate in `src/go/build/syslist.go` and `src/cmd/dist`, with `CGO_ENABLED=0` forced by default.
- **`mmap` fallback**: `cmd/link` and `cmd/go` check for `mmap`; on `GOOS=godeep` they should use the standard `io.ReadAll` / `os.ReadFile` fallback (already present for `plan9`/`wasip1`).
- **Preemption & SMP**: Keep goroutine preemption and SMP wake-ups working under heavy allocations (`cmd/compile` and `cmd/link` allocate hundreds of megabytes and spawn `GOMAXPROCS` workers).
- **Exit handling (`os.Exit`)**: In-process tool invocations must NOT halt the kernel when a tool calls `os.Exit(code)`; instead, `os.Exit` inside a spawned tool `Proc` should unwind via a sentinel panic caught by `proc.Spawn` and converted into `exec.ExitError{ExitCode: code}`.

### D. Running Newly Compiled Binaries (Self-Hosting Execution)
Once `cmd/go build` produces an ARM64 binary on `GODEEPDATA:`:
1. **Kernel self-rebuild (`kexec`)**: `cmd/go build ./cmd/godeep` + `mkimage` produces a new `godeep.img` that can be booted directly via `kexec` or installed to the ESP.
2. **User programs inside `godeep`**: Because `godeep` runs in a single address space, running an arbitrary freshly compiled Go binary without rebooting requires one of:
   - **Option 1 (simplest)**: Rebuild the `godeep` image and `kexec` into it.
   - **Option 2 (dynamic execution)**: An in-kernel ARM64 ELF/relocatable loader (mapping a new Go binary into a reserved VA/JIT region with a shared syscall/capability jump table), or a pure-Go interpreter (`yaegi`) for fast scripting/REPL without invoking `cmd/link`.

---

## 3. What Breaks If We Don't Port `cmd/link`

`cmd/compile` and `cmd/asm` only produce intermediate `.o`/`.a` object archives; **`cmd/link` is the step that turns those archives into an executable binary**. If we skip porting `cmd/link` to run inside `godeep`:

### What breaks
- **`go build` for any `main` package**: Cannot produce an executable ELF or `godeep.img` — including self-rebuilding `./cmd/godeep` on-device for `kexec` or ESP install. You remain dependent on a host macOS/Linux machine to link.
- **`go run` and `go test`**: Both compile packages and then invoke `cmd/link` to build the temporary binary/test binary before executing it, so neither can run.
- **Runtime metadata & symbol resolution**: `cmd/link` is responsible for resolving `//go:linkname` hooks, wiring `init()` call chains, dead-code elimination, ARM64 relocations, and generating `pclntab` (which `runtime.Stack`, panics, and `pprof` rely on). None of that happens without `cmd/link`.
- **Single-address-space kernel updates**: Without `cmd/link` (and `tools/mkimage`), `godeep` cannot rebuild itself or produce standalone binaries to load.

### What still works without `cmd/link`
- **Editing, formatting, and checking code**: `gofmt`, `go doc`, `go vet`, and `cmd/compile` / `cmd/asm` (syntax, type-checking, and compiling library `.a` packages) all work without `cmd/link`.
- **Interpreted Go (`yaegi`)**: Running Go scripts/programs via a pure-Go interpreter bypasses `cmd/compile` and `cmd/link` altogether, though at interpreted speed and without producing standalone binaries.

---

## 4. Recommended Bring-Up Order

1. **Wire `os` file I/O + `os.Pipe` in `goos-godeep-goarch-arm64`** → unlocks `gofmt`, `doc`, `pprof`, and `mvdan` pipelines natively.
2. **Register `cmd/gofmt`, `cmd/asm`, `cmd/compile`, `cmd/link` as in-process tools** with `os.Exit` panic containment and serialized/reset global state.
3. **Wire `os/exec` → `proc.Spawn`** → unlocks `go build` and `go vet` inside `godeep` against `GODEEPDATA:/goroot`.
4. **Ship `GOROOT/src` + `go.mod` cache on `GODEEPDATA:`** → self-host `go build ./cmd/godeep` on-device.

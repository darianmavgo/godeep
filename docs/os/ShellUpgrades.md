# Shell Upgrades for `godeep`

An assessment of existing shells and shell libraries written in Go as potential upgrades to `godeep`'s current custom shell ([`apps/sh/`](../../apps/sh/)).

---

## 1. Current State & `godeep` Constraints

As of 2026-12-09 the shell in [`apps/sh/`](../../apps/sh/) (console, desktop terminals and `sshd`) runs ordinary lines through [`mvdan.cc/sh/v3`](https://pkg.go.dev/mvdan.cc/sh/v3) (`apps/sh/mvdan.go`, `runLine` in `script.go`). Job control (`&`, `jobs`, `fg`, `wait`), `restrict`, and a few builtins the library also claims (`enable`) still take the older runner. `git` is a builtin (`apps/sh/gitcmd.go`, go-git on the shell's volumes), not an external binary. The constraints below are unchanged.

Any Go shell upgrade must work within **`godeep`'s bare-metal kernel constraints**:
1. **No `os/exec` or `fork`/`exec`:** Commands run in-process as supervised goroutine groups (`proc.Spawn` / `proc.Proc`), not external POSIX binaries.
2. **Pure Go (`CGO_ENABLED=0`):** Must build for `GOOS=godeep GOARCH=arm64` with zero `cgo`.
3. **Capability-based VFS & I/O:** Must plug into `*vfs.NS` (`VOLUME:PATH`), `cap.Net`, and `kernel/tty` instead of assuming global `os.Stdin`/`os.Stdout`/`os.Open`/`syscall`.
4. **Cooperative `context.Context` cancellation:** `^C` and `kill` cancel `ctx`; shell execution must respect `ctx.Done()`.

---

## 2. Candidate Go Shells & Libraries

| Project | Strengths | Fit with `godeep` Constraints | Verdict |
|---|---|---|---|
| **`mvdan.cc/sh/v3`** (`syntax` + `interp`) | Full POSIX + Bash parser & pure-Go interpreter; designed for embedding (`ExecHandlers`, `OpenHandler`, `ReadDirHandler`, `StdIO`, `context.Context`). | **Excellent.** Zero `cgo`, no `os/exec` required when custom `ExecHandler` routes to `proc.Spawn` and `OpenHandler` routes to `*vfs.NS`. | **Best upgrade path** |
| **Elvish** (`src.elv.sh`) | Structured data pipelines (maps, lists, typed values), great interactive editor, syntax highlighting, completions. | **Hard.** Deeply tied to Unix `os`/`syscall`/`os/exec`; large codebase and binary size. | Great inspiration, too heavy to embed directly |
| **Murex** (`lmorg/murex`) | Typed pipelines (JSON/CSV/tables), rich builtins, interactive autocomplete. | **Hard.** Assumes POSIX host (`os/exec`, `syscall`, host FS) and carries many dependencies. | Too host-coupled |
| **u-root `gosh` / `rush`** | Built for Go-only Linux initramfs/boot environments. | **Good reference.** `gosh` itself is a thin wrapper around `mvdan.cc/sh/v3/interp`. | Validates `mvdan.cc/sh/v3` |
| **Oh** (`michaelmacinnis/oh`) | Pure Go, Lisp/Scheme-inspired with first-class channels and closures. | **Moderate.** Niche syntax (not POSIX/Bash), smaller ecosystem. | Interesting, but non-standard UX |

---

## 3. Deep Dive: Why `mvdan.cc/sh/v3` Stands Out

`mvdan.cc/sh/v3` is the de-facto standard pure-Go shell parser and interpreter (used by `u-root`'s `gosh`, `task`, `shfmt`, and dozens of embedded Go tools).

### What `godeep` gains immediately
- **Real POSIX / Bash compatibility:** Command substitution `$(...)`, arithmetic `$((1+2))`, arrays, parameter expansion (`${VAR:-default}`), heredocs (`<<EOF`), subshells, `trap`, `local`, functions, and proper quoting/escaping.
- **Clean capability hooks (no `os/exec` needed):**
  - `interp.ExecHandlers(...)` → dispatch commands to `apps/sh` builtins and `prog.Lookup` via `proc.Spawn(ctx, ...)`.
  - `interp.OpenHandler(...)` & `interp.ReadDirHandler(...)` → route file redirections and globs directly through `env.FS` (`*vfs.NS`).
  - `interp.StdIO(in, out, err)` → bind directly to `p.Stdin` / `p.Stdout` / `env.TTY` (per-`Proc`, no global `os.Stdin`).
  - `runner.Run(ctx, file)` → native `context.Context` cancellation for `^C` and `kill`.
- **Small footprint:** Pure Go, zero `cgo`, ~1–2 MB binary impact (smaller than the `wazero` dependency we just removed).

### Caveats to watch for
- A few default `interp` builtins (like `cd` or `stat`) fall back to `os.*` unless overridden via `interp.CallHandler` / `interp.StatHandler` — so `godeep` should provide a thin `vfs` adapter for those handlers.
- `mvdan.cc/sh/v3` is an **interpreter, not a line editor** — interactive features (tab completion, `Ctrl-R` history search, autosuggestions) still live in [`kernel/tty/`](../../kernel/tty/).

---

## 4. Recommended Phased Upgrade Plan

### Phase 1: Interactive UX in `kernel/tty` + `apps/sh` (Zero new deps)
- **Tab completion:** Complete builtin/program names and `VOLUME:PATH` filenames from `*vfs.NS`.
- **History search (`Ctrl-R`):** Incremental reverse search over `kernel/tty`'s 100-line history.
- **Aliases & prompt customization:** Support `alias` and `PS1` in `apps/sh`.

### Phase 2: Replace the parser/interpreter with `mvdan.cc/sh/v3`
- Wire `mvdan.cc/sh/v3/syntax` + `mvdan.cc/sh/v3/interp` into `apps/sh`, keeping all existing `godeep` builtins (`ps`, `lsdev`, `desktop`, `pbcopy`, `pbpaste`, `adt`, `enable`, etc.).
- Route `ExecHandler` → `proc.Spawn`, `OpenHandler`/`ReadDirHandler` → `*vfs.NS`, and `StdIO` → `Proc` stdio.
- Unlock full POSIX/Bash scripting (`$(...)`, `$((...))`, heredocs, functions, globs) across both the desktop terminals and `sshd`.

### Phase 3 (Optional Go-Native Superpower): Typed Object Pipelines
- Take inspiration from **Elvish** / **Murex**: because every command in `godeep` is a Go goroutine in the same address space, builtins can optionally pass **typed Go values over channels** (e.g., `ps | where cpu > 10` or `lsdev | select name state`) without serializing to/from text, while remaining 100% compatible with standard byte-stream pipes.

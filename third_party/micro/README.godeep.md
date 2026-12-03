# micro, vendored for godeep

[micro](https://github.com/micro-editor/micro) (MIT) at commit 6897560, with
its terminal library [tcell](https://github.com/micro-editor/tcell) v2.0.13
(Apache-2.0) in `../tcell`. Tools, assets, CI files and the upstream tests are
left out. `go.mod` at the repo root replaces both modules with these
directories. The shell builtin is `micro VOLUME:PATH...` (`apps/sh/microcmd.go`).

## Why it needs changes

GOOS=godeep has no ttys, signals, `os/exec` or processes, and runs micro
inside the kernel, more than once, next to everything else. The changes:

- **tcell** `tty_embed.go`: a `TTY` interface (read, write, start/stop, size,
  resize notification) and `NewTerminfoScreenFromTTY`; `tscreen.go` uses it
  when set. `tscreen_stub.go` builds for godeep. `simulation.go` (a simulated
  screen for tests) is deleted: godeep's no-fakes rule.
- **cmd/micro → `godeep/`** (package `micro`): `Run(ctx, Options)` runs one
  editor session at a time (`ErrBusy` otherwise) on a `tcell.TTY`, with flags
  in a per-run `FlagSet`, output to `Options.Out`, goroutines started with
  `Options.Go` (the shell's `Proc.Go`), and `os.Exit` replaced by
  `runtime.Goexit` after cleanup. ctx cancellation quits the editor.
- **Package state reset per run** (`reset_godeep.go` in `action`, `config`,
  `screen`; a fresh Lua state in `initlua.go`; `buffer.OpenBuffers`), so a
  second run doesn't inherit key bindings or buffers.
- **Background goroutines start once**: the buffer saver (`save.go`,
  `startSaver`) and autosave.
- **Logging** goes to `internal/mlog` (discarded by default), not the global
  `log` package the kernel uses.
- **Syntax headers** are built from the embedded YAML at start-up
  (`config/rtheaders_godeep.go`) because the generated `.hdr` files are a
  build step upstream.
- **Removed**: the terminal pane (`term` command, `termpane.go`,
  `display/termwindow.go`, `shell/terminal.go`): it runs a shell in a pty.
  `RunTermEmulator` in Lua is gone and `TermEmuSupported` is false. Suspend
  (^Z) is off (`actions_other.go` builds for godeep).
- **Renamed**: `screen.UseFake` → `UseDrawnCursor` (it's a cursor micro
  draws itself, not a fake; the old name tripped godeep's no-fakes check);
  `InitSimScreen` is removed with tcell's simulation screen.

## Using it

The builtin copies each file into a scratch tree in godeep's in-memory `os`
filesystem, runs micro on it, and writes changed files back to their volume
every half second and on exit. micro's title bar shows the scratch path.
Over SSH everything works; the hosted console (cooked mode) loses ^S/^Q to
the host terminal's flow control.

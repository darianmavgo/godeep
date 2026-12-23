# mvdan.cc/sh, vendored for godeep

[mvdan.cc/sh](https://github.com/mvdan/sh) (BSD-3-Clause) v3.14.1, the POSIX
shell interpreter that runs godeep's shell lines and scripts
(`apps/sh/mvdan.go`). `cmd/`, the upstream tests and testdata are left out.
`go.mod` at the repo root replaces the module with this directory.

## Change 1: pipes in memory

Upstream, a pipeline (`a | b`), a here-document or here-string and a
command substitution go through `os.Pipe`, because on Unix their ends are
inherited by subprocesses as file descriptors. godeep has no subprocesses
and no file descriptors: every command is a shell builtin or a Proc in the
same address space, handed its stdin and stdout as Go values. GOOS=godeep's
`os.Pipe` returns ENOSYS, so `dmesg | grep dcp` failed on the Mac.

Upstream already has an in-process variant for js/wasm (`io.Pipe`, any
reader as stdin). It is now the only one:

- `interp/stdin_js.go` → `interp/stdin_inproc.go`, no build tag
- `interp/stdin_os.go` deleted

Every build (bare-metal and hosted) runs the same path, so host tests cover
what the Mac runs. Cost, as on js/wasm: `SetReadDeadline` is a no-op, so a
`read` builtin blocked on an empty pipe wakes on the next write rather than
on cancellation.

## Change 2: slash paths on every host

godeep's paths always use `/` (`/Volumes/GODEEPDATA/godeep`). Upstream
resolves folders and globs with `path/filepath`, so on Windows `/ram` was
not an absolute path: `cd sub` failed and `echo /Volumes/*` matched
nothing. `absPath` (`interp/builtin.go`) and the globbing in
`expand/expand.go` use `path` instead. On Unix and godeep nothing changes.

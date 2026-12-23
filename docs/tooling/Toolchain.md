# The toolchain on GODEEPDATA

`make toolchain-sync` (alias `make toolchain`) writes what the go command in the kernel (`apps/gocmd`)
needs to build godeep itself onto GODEEPDATA, under `go/`:

| Path | What |
|---|---|
| `go/root` | GOROOT: the fork's `src` (no `_test.go`, no `testdata`), `pkg/include`, `VERSION`, `go.env`. About 5,800 files, 88 MB |
| `go/godeep` | the godeep module: every file `go build ./cmd/godeep` reads for either board, its modules in `vendor/` with `vendor/modules.txt`, and the `-overlay` files written in place. About 4,550 files, 59 MB |

`go/godeep` builds offline: `-mod=vendor`, no module cache and no network.
The tool binaries come from the kernel, not from `go/root` (there is no
`pkg/tool`).

- Where: `TOOLCHAIN_DIR`, by default `go/` on GODEEPDATA when it is mounted
  on this host (`GODEEPDATA_MNT`, or `/mnt/godeepdata` on Omarchy).
- Again: only changed files are written; files no longer in the tree are
  removed. A second run writes nothing.
- FAT: names FAT can't hold, and paths that differ only in case, stop the
  run before anything is written.
- API keys are not copied: `apps/sh/secrets/secrets.json` is written as
  `{}`. A kernel built from this tree seeds no secrets; the running
  machine's godeep.db already has them. The sshd keys and the Mac's Wi-Fi
  and Bluetooth firmware are copied, because the kernel embeds them.

In godeep, `go` mounts the shell's volumes under `/mnt` while it runs, and
uses `/mnt/GODEEPDATA/go/root` as GOROOT when it is there and GOROOT is not
set (otherwise the small GOROOT embedded in the kernel, `apps/gocmd/goroot.zip`).

Status (2026-12-10): written to this Mac's GODEEPDATA from Omarchy. On the
host, both kernels built from a copy of the tree with an empty module cache
and GOPROXY=off. Not yet built from inside godeep: that needs a boot (and
the Parallels data disk is 128 MiB, too small for the tree).

## `build` in godeep's shell

`build image` runs the kernel's own go command on `GODEEPDATA:/go/godeep`
with the arguments a host uses (`internal/kernelbuild`, shared with
`cmd/godev`) and writes `GODEEPDATA:/go/out/godeep-applem1.img`. The build cache is
`GODEEPDATA:/go/cache`. `build install` then has the next restart start it, once
(`godeep/try/Image.gz` and `godeep/try_once`, which GoBoot removes before it
starts that kernel): the restart after that is the installed version again.
`build push` sends it to the peer. `make toolchain-sync` writes the commit it copied to
`go/godeep/COMMIT`, which is the commit such a kernel shows.

With `TOOLCHAIN_DIR=PATH/src.zip` it writes both trees as one uncompressed
archive instead (about 200 MB, 11,800 files). Copied to
`GODEEPDATA:/go/src.zip`, `build` reads it in place (`fs/zipfs`), so the FAT
holds one file. The archive wins over the directories when both are there.
`make toolchain-push ADDR=HOST:5640` writes the archive and sends it there: how
to refresh the source from a dev station.

A dev cycle on GoDeep, in a checkout on GODEEPDATA (`git clone`): edit, `build test
PACKAGE...`, `build image` or `build install`, then `godev progress set ...`,
`git add PATH...`, `godev progress commit` and `git push`, as on a host. After a
merge, `godev progress md` writes docs/Progress.md again.

The tools run one at a time, whatever `-p` is: their packages hold one run's
state (`cmd/go/inproc`). While it builds, `build` prints the kernel's memory
every 30 seconds. The link needs the most, about 1.3 GB: every package is read
into memory. Packages already compiled are in `GODEEPDATA:/go/cache`, so a
build that was stopped carries on from them.

In a checkout (`git clone` onto a volume, then `cd` into it), `build` builds
that checkout, its own Go library included, and takes from the archive only
what git doesn't have: the modules, and the files listed in its `EXTRAS`
(keys, firmware, generated sources). A module the checkout needs and the
archive lacks stops the build: write the archive again. `build test
./fs/fat ...` runs `go test` on the same source, as WebAssembly. The archive
always holds the library of the checkout it was written from, never another
toolchain's.

Status (2026-12-23): compiles into the Mac kernel. Not run on the Mac:
needs a boot of that kernel and the tree on GODEEPDATA.

## `go test` and `go run` in godeep's shell

Both build WebAssembly (`GOOS=wasip1 GOARCH=wasm`, unless the caller sets
GOOS or GOARCH) and run the result in wazero, one Proc per program
(`docs/tooling/DevTools.md` §2.2).

Status (2026-12-23): the go command with these changes ran on Windows with
its tools in-process and wazero's interpreter: passing and failing tests, a
test stopped by `-timeout`, and `go run`. In godeep itself it is not run
yet: that needs a boot and `selftest TestGoTest`. Of the 188 packages with
tests, 148 pass as WebAssembly on Windows with wazero's compiler (`-short`).

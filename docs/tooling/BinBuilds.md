# What's in `bin/`

`bin/` has one folder per build target, named `GOOS-GOARCH`:

| Folder | What's in it | Made by |
|---|---|---|
| `bin/darwin-arm64/` (this Mac) | `godeep-hosted`, `GoDeep.app`, `gofar`, and the host tools below | `make macapp`, `make gofar`, `go build -o bin/darwin-arm64/ ./...` |
| `bin/godeep-arm64/` (bare metal) | `godeep-virt.elf`/`.img` (Parallels), `godeep-applem1.elf`/`.img` (this Mac, booted by m1n1) | `make image`, `make image BOARD=applem1` |
| `bin/<os>-<arch>/` for every other 64-bit target | `godeep-hosted` (`.exe` on Windows, `.wasm` for `js/wasm` and `wasip1/wasm`), and `gofar` for the five `make gofar-all` targets | `make everywhere64` |

`bin/parallels/` (the VM's boot disk, DTB, serial socket, screenshots), `bin/ssh/` (dev keys, written out from godeep.db by `godev keys`) and `bin/dist/` (flat-named release files for GitHub releases: `make debug-dist`, `make gooutside-dist`) hold state and release files, not per-target builds.

## `make everywhere64`

Builds `godeep-hosted` (the whole kernel as an ordinary process, `board/hosted`) for every 64-bit `GOOS/GOARCH` in `go tool dist list` (32 with Go 1.27: amd64, arm64, loong64, mips64(le), ppc64(le), riscv64, s390x and wasm on aix, android, darwin, dragonfly, freebsd, illumos, ios, js, linux, netbsd, openbsd, plan9, solaris, wasip1 and windows), in parallel (one `go build` per core, `cmd/godev` build.go), with `CGO_ENABLED=0`, and prints an ok/skip/FAIL line per target. Then it builds both bare-metal images. It takes about 90 s from a cold cache on a 10-core arm64 host.

`android/amd64`, `ios/amd64` and `ios/arm64` link only through cgo, so they're skipped with a note unless you run it with `CGO_ENABLED=1` and a `CC` for them (the Android NDK's clang, or Xcode's iOS SDK). That leaves 29 hosted builds, plus the 2 images; all 29 build (2026-12-04). Getting there took one SQLite driver (`ncruces/go-sqlite3`, WASM-based, builds everywhere; `modernc.org/sqlite`'s libc doesn't build on aix, dragonfly, js, mips64, plan9, solaris or wasip1), the shell's `git` left out on aix, plan9 and wasip1 (go-git doesn't build there); micro, which needed terminal stubs on js and wasip1, was removed 2026-12-11.

The targets compile and link. Only `darwin-arm64` is run regularly. `js/wasm` needs Node and `wasm_exec.js`, and `wasip1/wasm` needs a WASI runtime (wasmtime, wazero).

## `go build -o bin/darwin-arm64/ ./...`

This builds every `package main` in the module **for the host**, writing one executable per package, named after the package's last path element. It produces **15 binaries**: two programs from `cmd/` and thirteen host tools from `tools/`. None of them is the bare-metal kernel (every file in `cmd/godeep` has `//go:build godeep`, so the host build skips it), and `bin/parallels/BOOTAA64.EFI` is C (`tools/efiboot`, clang + lld-link, built by `make parallels`). GoOutside is the `gooutside` subcommand of `godeep-hosted`, not its own binary.

`godev` usually runs the tools with `go run ./tools/<name>` rather than from `bin/`, so these binaries are a convenience. They do not drive any `make` target.

## The binaries

### Programs (`cmd/`)

| Binary | Source | What it is |
|---|---|---|
| `godeep-hosted` | `cmd/godeep-hosted` | The whole godeep kernel (procs, shell, sshd, vfs, net, …) running as an ordinary macOS process on `board/hosted`. Same as `make macapp`. Use it for fast development, `make ssh`, and Delve (`dlv debug ./cmd/godeep-hosted`). `godeep-hosted gooutside` is the GoOutside client (remote shell, logs, screenshots, push) and does not boot the kernel. |
| `gofar` | `cmd/gofar` | GoFar, the standalone pure-Go web browser and file renderer. With no arguments or `--gui` it opens a tabbed window, and when given paths or URLs it renders them to stdout. See `docs/os/gofar.md`. |

### Building and booting images

| Binary | Source | What it does | Used by |
|---|---|---|---|
| `mkimage` | `tools/mkimage` | Turns the godeep arm64 ELF into a raw arm64 Linux `Image`, the format that efiboot, m1n1 and U-Boot load. | `make image` |
| `mkdtb` | `tools/efiboot/mkdtb` | Writes the device tree that efiboot hands to godeep on Parallels (GIC, PSCI, timer, PL011, PCIe ECAM, transcribed from Parallels' ACPI), with `-cpus`/`-mem`/`-bootargs` set. | `make parallels` |
| `m1n1boot` | `tools/m1n1boot` | Rewrites an Asahi `m1n1/boot.bin` so that m1n1 boots godeep directly instead of U-Boot. `-info` inspects an existing one. | `make native` / `make install` (via `tools/godeep-partition.sh`) |
| `gorootzip` | `tools/gorootzip` | Packs the std-lib sources that `go test` needs, and the assembler's headers (`pkg/include`), from the godeep toolchain into `apps/gocmd/goroot.zip`, which the kernel embeds and unpacks at `/goroot`. | `make kernel` |
| `agxlayout` | `tools/agxlayout` | Generates `drivers/apple/agx/fw/layout_gen.go` (Apple GPU firmware struct layouts) from Asahi's `drm/asahi` Rust source. Run it by hand only when you re-port the GPU firmware structs. | manual |

### Disks and filesystems

| Binary | Source | What it does | Used by |
|---|---|---|---|
| `mkdisk` | `tools/mkdisk` | Builds a GPT test disk with FAT32 and ext4 partitions from `fs/testdata`, so that `lsblk`, `ls` and `cat` have something to read. | `make parallels` (`bin/parallels/data.img`) |
| `fsckpart` | `tools/fsckpart` | `fsckpart IMAGE N` extracts partition N and runs the host's `e2fsck -fn` or `fsck_msdos -n` on it, to check what godeep wrote. | manual  |
| `ninepd` | `tools/ninepd` | Serves a host directory over 9P2000.L on TCP, jailed with `os.Root`. godeep mounts it with `mount9p HOST:PORT NAME`. | manual |

### Talking to a running godeep

| Binary | Source | What it does | Used by |
|---|---|---|---|
| `logrecv` | `tools/logrecv` | Receives logs, goroutine stacks and MJPEG screen frames from godeep's `debugd` (ingest :5642), saves them under `bin/debug-logs/<timestamp>/`, and serves a live dashboard (:5643). | `make logrecv` |
| `clipd` | `tools/clipd` | Bridges the macOS clipboard (`pbcopy`/`pbpaste`) over HTTP (`GET`/`POST /clip`, :5641) for godeep in Parallels. | `make clipd`, `make hot` |

### Parallels testing

| Binary | Source | What it does | Used by |
|---|---|---|---|
| `tests/parallels` | `tests/parallels` (go test) | Headless integration test. It types commands on the VM's serial socket and waits for the expected text. `load:CMD=>N` steps also measure host CPU use. | `make check-parallels` |
| `pdlook` | `tools/pdlook` | Visual check. It plays a `.look` scenario on the desktop, captures each step both from Parallels and from the guest (`look png`), flags visual bugs, and writes a report to `bin/parallels/look/`. | `make parallels` (LOOK≠0), the `look` skill |
| `pngpix` | `tools/pngpix` | Prints `#rrggbb` at given pixels of a PNG (`-bars N` samples test-pattern bars). Used to check screenshots pixel by pixel. | manual / scripts |

## Notes

- Because `go build -o DIR/ ./...` writes into one folder, two main packages with the same last path element would collide, and `go build` would refuse. The names are unique today, so keep them unique when adding a tool.
- These binaries are host builds. `ninepd`, `godeep-hosted` and `logrecv` can also run on another computer (e.g. `logrecv` for `godeep.debughost`, `godeep-hosted gooutside` for the peer client). Cross-build `logrecv` and `godeep-hosted` with `make debug-dist` (into `bin/dist/`).
- To list the set yourself, run `go list -f '{{if eq .Name "main"}}{{.ImportPath}}{{end}}' ./...`.

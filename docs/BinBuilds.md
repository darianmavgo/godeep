# What `go build -o ./bin ./...` puts in `bin/`

`go build -o ./bin ./...` builds every `package main` in the module **for the host** (macOS/arm64 here, using the Homebrew `go`) and writes one executable per package into `bin/`, named after the package's last path element. Non-main packages are compiled to check them, and then the result is thrown away.

It produces **16 binaries**: two programs from `cmd/` and fourteen host tools from `tools/`. None of them is the bare-metal kernel.

## What it does *not* build

| Missing | Why | Build it with |
|---|---|---|
| `bin/godeep-$(BOARD).elf` (the real kernel) | every file in `cmd/godeep` has `//go:build godeep`, so the host build skips the package | `make kernel` (uses the `goos-godeep-goarch-arm64` toolchain with `GOOS=godeep GOARCH=arm64`) |
| `bin/godeep-$(BOARD).img` | a boot Image is converted from the ELF, not compiled | `make image` (runs `tools/mkimage`) |
| `bin/parallels/BOOTAA64.EFI` | `tools/efiboot` is C, a UEFI app built with clang + lld-link | `make parallels` |
| `gofar-<os>-<arch>`, `bin/dist/*` | cross-compiled variants | `make gofar-all`, `make debug-dist` |

The Makefile usually runs the tools with `go run ./tools/<name>` rather than from `bin/`, so these binaries are a convenience. They do not drive any `make` target, and rebuilding `bin/` has no effect on what `make` does.

## The binaries

### Programs (`cmd/`)

| Binary | Source | What it is |
|---|---|---|
| `godeep-hosted` | `cmd/godeep-hosted` | The whole godeep kernel (procs, shell, sshd, vfs, net, …) running as an ordinary macOS process on `board/hosted`. Same as `make macapp`. Use it for fast development, `make ssh`, and Delve (`dlv debug ./cmd/godeep-hosted`). |
| `gofar` | `cmd/gofar` | GoFar, the standalone pure-Go web browser and file renderer. With no arguments or `--gui` it opens a tabbed window, and when given paths or URLs it renders them to stdout. See `docs/gofar.md`. |

### Building and booting images

| Binary | Source | What it does | Used by |
|---|---|---|---|
| `mkimage` | `tools/mkimage` | Turns the godeep arm64 ELF into a raw arm64 Linux `Image`, the format that efiboot, m1n1 and U-Boot load. | `make image` |
| `mkdtb` | `tools/efiboot/mkdtb` | Writes the device tree that efiboot hands to godeep on Parallels (GIC, PSCI, timer, PL011, PCIe ECAM, transcribed from Parallels' ACPI), with `-cpus`/`-mem`/`-bootargs` set. | `make parallels` |
| `m1n1boot` | `tools/m1n1boot` | Rewrites an Asahi `m1n1/boot.bin` so that m1n1 boots godeep directly instead of U-Boot. `-info` inspects an existing one. | `make native` / `make install` (via `tools/godeep-partition.sh`) |
| `gorootzip` | `tools/gorootzip` | Packs the std-lib sources that `go test` needs from the godeep toolchain into `programs/gocmd/goroot.zip`, which the kernel embeds at `/goroot/src`. | `make kernel` |
| `agxlayout` | `tools/agxlayout` | Generates `drivers/apple/agx/fw/layout_gen.go` (Apple GPU firmware struct layouts) from Asahi's `drm/asahi` Rust source. Run it by hand only when you re-port the GPU firmware structs. | manual |

### Disks and filesystems

| Binary | Source | What it does | Used by |
|---|---|---|---|
| `mkdisk` | `tools/mkdisk` | Builds a GPT test disk with FAT32 and ext4 partitions from `fs/testdata`, so that `lsblk`, `ls` and `cat` have something to read. | `make parallels` (`bin/parallels/data.img`) |
| `fsckpart` | `tools/fsckpart` | `fsckpart IMAGE N` extracts partition N and runs the host's `e2fsck -fn` or `fsck_msdos -n` on it, to check what godeep wrote. | manual (its doc mentions a `make check-virt` target, which no longer exists) |
| `ninepd` | `tools/ninepd` | Serves a host directory over 9P2000.L on TCP, jailed with `os.Root`. godeep mounts it with `mount9p HOST:PORT NAME`. | manual |

### Talking to a running godeep

| Binary | Source | What it does | Used by |
|---|---|---|---|
| `qlink` | `tools/qlink` | QUIC client for godeep's `qlinkd` (:5640). Subcommands: `exec "cmd"`, `logs`, `shot FILE.jpg`, `view`, `demo`. | `make qlink`, `qlink-view`, `qlink-demo` |
| `logrecv` | `tools/logrecv` | Receives logs, goroutine stacks and MJPEG screen frames from godeep's `debugd` (ingest :5642), saves them under `bin/debug-logs/<timestamp>/`, and serves a live dashboard (:5643). | `make logrecv` |
| `clipd` | `tools/clipd` | Bridges the macOS clipboard (`pbcopy`/`pbpaste`) over HTTP (`GET`/`POST /clip`, :5641) for godeep in Parallels. | `make clipd`, `make hot` |

### Parallels testing

| Binary | Source | What it does | Used by |
|---|---|---|---|
| `pdcheck` | `tools/pdcheck` | Headless integration test. It types commands on the VM's serial socket and waits for the expected text. `load:CMD=>N` steps also measure host CPU use. | `make check-parallels` |
| `pdlook` | `tools/pdlook` | Visual check. It plays a `.look` scenario on the desktop, captures each step both from Parallels and from the guest (`look png`), flags visual bugs, and writes a report to `bin/parallels/look/`. | `make parallels` (LOOK≠0), the `look` skill |
| `pngpix` | `tools/pngpix` | Prints `#rrggbb` at given pixels of a PNG (`-bars N` samples test-pattern bars). Used to check screenshots pixel by pixel. | manual / scripts |

## Notes

- Because `bin/` is flat, two main packages with the same last path element would collide, and `go build` would refuse. The names are unique today, so keep them unique when adding a tool.
- These binaries are host builds. `ninepd`, `qlink` and `logrecv` can also run on the other machine in a two-computer setup (`docs/Using2Computers.md`). Cross-build them with `make debug-dist`.
- To list the set yourself, run `go list -f '{{if eq .Name "main"}}{{.ImportPath}}{{end}}' ./...`.

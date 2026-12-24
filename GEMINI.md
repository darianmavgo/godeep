# GEMINI.md — godeep

`godeep` is a bare-metal kernel and OS written in Go where **Go's concurrency model is the process model**. Everything runs in a single address space with no OS context switches; Go's memory safety and capability passing replace the MMU and file descriptor tables.

| Classic OS | godeep |
|---|---|
| Process | `proc.Proc`: PID, root `context.Context`, supervised goroutine group, capabilities, stdio, accounting |
| `fork`/`exec` | `proc.Spawn(ctx, parentPID, spec)` |
| `kill` / signals | Context cancellation (cooperative; see Constraints) |
| Scheduler | Go runtime scheduler (GMP) with SMP (`GOOS=godeep GOARCH=arm64`); kernel adds accounting via pprof goroutine labels (`pid`/`proc`) |
| Syscalls | Ordinary Go method calls on capability interfaces (`cap.Net`, `vfs.NS`, …) |
| IPC / pipes | Go channels / `io.Pipe` |
| Drivers | Supervised `drv/<name>` processes under `devmgr`; one goroutine owns each device; IRQs delivered via channels |
| Programs | Built-in via `prog.Register` in `init()` and shell builtins (`apps/sh`) |

The same portable core builds for:
- **Bare metal (`GOOS=godeep GOARCH=arm64`)** via our custom Go 1.27.4 fork (`goos-godeep-goarch-arm64`, with SMP support):
  - `board/virt` (`arm64`, default): Parallels Desktop ARM64 VM (8 cores via PSCI, UEFI `tools/efiboot` + DTB)
  - `board/applem1` (`arm64` + `applem1` tag): Apple M1 Pro MacBook Pro (`J316sAP`), booted directly via m1n1 (`make native` / `make native deploy`)
- **Hosted (`!godeep`)**: `board/hosted` running as a normal macOS/Linux process for fast development and unit testing.

---

## Toolchain & Commands

### One-time Setup
- **Host Go**: `brew install go` (matches `go.mod`: Go 1.27.x)
- **Bare-metal Go (`GOOS=godeep GOARCH=arm64`)**:
  ```sh
  make toolchain-godeep   # alias: make goos-godeep-goarch-arm64; source is in the repo (goos-godeep-goarch-arm64/)
  ```
- **UEFI bootloader tools (Parallels)**: `brew install lld` (for `tools/efiboot`)
- **Git hooks** (enforces append-only `docs/TargetMyMacProgress.log`):
  ```sh
  make hooks   # tools/githooks + sqldiff diff/merge for *.db (needs sqldiff on PATH)
  ```
- **Optional (filesystem test images)**: `brew install e2fsprogs dosfstools mtools` for `tools/mktestfs.sh`.

### Build, Test & Run
Override defaults with `BOARD=virt|applem1`, `SSH_PORT=2222`, `DRY=1`.

```sh
make test            # go vet ./... && go test ./... (host-buildable core)
go test -race -count=50 ./<pkg>   # required stress check for new/modified kernel & driver code
make hosted-run      # run the kernel as an ordinary program (alias: make macapp; sshd on 127.0.0.1:2222; Ctrl-D exits)
make everywhere64    # godeep-hosted for every 64-bit GOOS/GOARCH (bin/<os>-<arch>/) + both bare-metal images
make kernel          # build bin/godeep-arm64/godeep-$(BOARD).elf with GOOS=godeep GOARCH=arm64
make image           # build arm64 Linux-style Image (bin/godeep-arm64/godeep-$(BOARD).img) via tools/mkimage
make godeep-native   # print + run exact go build for Apple Silicon OS (board/applem1); not GoBoot
make deploy          # send Image to a boot slot: ADDR=… goboot push / mounted BOOTGODEEP* / ESP (CONFIRM=1 writes slot modes)
make parallels       # the only Parallels boot: build + boot the GoDeep VM at its max, then a visual check (bin/parallels/look/latest/report.md)
make parallels-hot   # auto-rebuild & reboot Parallels VM on .go/.s changes (alias: make hot; starts tools/clipd)
make clipd           # run macOS clipboard bridge (pbcopy/pbpaste <-> godeep on :5641)
make ssh-parallels   # ssh into godeep running in Parallels
make check             # list the check-* targets
make check-parallels   # Parallels tests: go test -tags parallels ./tests/parallels/ (boots the VM; REUSE=1, LOOK=0)
make check-omarchy     # on Omarchy (Asahi on this Mac): go test -tags omarchy ./tests/omarchy/
make check-native      # after a native boot: go test -tags native ./tests/native/ (its log.txt, or LOG=FILE)
make native          # host tests + Mac image + deploy to Mac ESP (no prompts)
make native deploy   # same as make native (single deploy, no confirmations)
make keys            # generate/copy dev SSH keys into apps/sshd/keys/ (gitignored)
make ssh             # interactive ssh into godeep: the macapp if running, else the Parallels VM
make clean           # remove bin/
```

---

## Repository Layout

- `cmd/godeep/`: bare-metal entry (`//go:build godeep`) with board selectors (`board/virt`, `board/applem1`).
- `cmd/godeep-hosted/`: hosted entry (`!godeep`).
- `kernel/`: **portable core — must never import `board/*` and must stay host-buildable**.
  - `kernel.go`, `net.go`, `inputd.go`, `clip.go`, `logd.go`, `conf.go`: boot orchestration (`kernel.Boot`), `netd` (DHCP + renewal + fallback), `inputd` (fans input events to `Console.Input`), `clipd` (bidirectional host clipboard bridge), `logd` + auto-mount of `GODEEPDATA`, `confd`.
  - `proc/`: process table, `Spawn`, `Kill`, `p.Go` (panic containment), `Kthread`, `Snapshot()` (parses Go 1.27 `runtime.Stack` pprof labels for `ps`).
  - `tty/`: console line discipline (`New` as Kthread, `NewFor` scoped to a `Proc` for SSH), echo, cursor editing, 100-line history, typeahead, `^C` → `Interrupts()`.
  - `prog/`: built-in program registry (`prog.Register` from `init()`).
  - `dev/`: device manager (`devmgr`, supervised `drv/<name>` processes, `Needs` ordering, `Ready`/`Get`, backoff restart up to `MaxRestarts`, dynamic `d.Add` for bus drivers, `Node.Config`).
  - `irq/`: oneshot interrupt bridge (`Dispatch` masks until `line.Done()`), stats, latency probe support.
  - `dma/`: allocator outside Go heap (128 B min alignment, 16 KB for Apple DART), `PixelBuffer`, `IOMMU` interface.
  - `mmio/`: `Regs` / `ByteRegs` interfaces (`Window` on bare metal; there is no fake: see No fake hardware).
  - `fdt/`, `adt/`: device-tree parsers (`ranges`, GIC interrupt cells, phandles, Apple Device Tree).
  - `pgtable/`: allocation-free 4-level 48-bit ARM64 page tables (runs before Go runtime).
  - `block/`: `block.Device`, `block.Writer`, GPT/MBR partitioning, write fence (`BasicDataFAT32("GODEEPDATA")`).
  - `vfs/`: per-Proc volume namespace (`VOLUME:PATH` or POSIX `/VOLUME/PATH`): `ram:` (`memfs`), `proc:`, `sys:`, `GODEEPDATA:` (auto-mounted when present), named device volumes (`host:` via 9P), block disks/partitions (FAT/ext4).
  - `cap/`: capability interfaces (`cap.Net`, `cap.Resolver`, `cap.PendingNet`).
  - `netdev/`: `NIC` interface and `ErrDown`.
  - `input/`: input events (`KeyDown/Up`, `Motion`, `Button`, `Touch`, `Wheel`), non-blocking `Broadcaster`, HID `Keyboard` decoder, keymaps (`us`, `uk`, `dvorak`, `colemak`).
  - `font/`: anti-aliased Go Mono / Go Regular TrueType rasterizer + built-in color UTF-8 emoji rendering (`emoji.go`).
  - `gpu/`, `vt/`, `wm/`: 2D display/surface interfaces, VT100 terminal emulator, Omarchy Tokyo Night tiling window manager + Waybar top bar (backed by `pkg/ca` + `pkg/compositor`).
  - `klog/`, `pstore/`, `ipc/`, `rtkit/`: 64 KB ring buffer (`dmesg`), persistent crash log, named IPC ports, Apple RTKit protocol.
- `pkg/`: **Core Animation & compositor stack**:
  - `pkg/ca/`: retained layer tree (Model / Presentation / Render trees, transactions, animations, `Pixels`/`Backing` support).
  - `pkg/compositor/`: hybrid hardware/software plane planner (`DisplayBackend`, `GPUDisplayBackend` for single-plane `gpu.Display`, multi-plane promotion for Apple DCP).
- `drivers/`: **portable drivers taking `mmio.Regs` (no build tags)**, tested on Parallels or the Mac only.
  - `arm/{pl011,pl031,pl061,smmuv3}`: UART, RTC, GPIO power button, SMMUv3.
  - `virtio/{mmio,pci,net,rng,p9,gpu}`: virtio-mmio & virtio-pci transports, NIC, RNG, 9P, 2D GPU.
  - `pci/`, `nvme/`, `sdhci/`: ECAM host bridge, polled NVMe (read & write), SDHCI.
  - `usb/`, `usb/xhci/`: polled xHCI host, HID keyboard/mouse, hubs, BOT/SCSI mass storage (`usbdisk<N>`), CDC-ECM Ethernet (`usbnet<N>`).
  - `simplefb/`: firmware framebuffer text console, 2000-line scrollback, gpm-style pointer/select/paste + `Cmd+C`/`Cmd+V` clipboard bridge, allocation-free `Early` boot painter.
  - `apple/{agx,aic,ans,asc,dart,dcp,dwc3,fpwm,gpio,i2c,pcie,pmgr,sart,smc,spi,spihid,spmi,wdt}`: Apple Silicon drivers (M1 Pro).
- `fs/`: `memfs`, `procfs`, `fat` (FAT12/16/32 read + FAT16/32 write), `ext4` (ext2/3/4 read + extents write), `ninep` (9P2000.L), `rofs`, `synth`, `testdata/`.
- `net/`: `netstack` (gVisor `pkg/tcpip` + `gonet`, DHCP with renewal, DNS), `hostnet` (hosted `cap.Net` on `127.0.0.1`).
- `apps/`: `initd` (PID 1 — launches `desktop` by default when a `gpu.Display` is present, falls through to `sh`), `sh` (`mvdan.cc/sh/v3` POSIX/Bash shell with `cd`/`pwd`/`ls` over `/` VFS, `desktop`, `ssh` client, `curl`, `nc`, `ping`, `pbcopy`/`pbpaste`, `edit`, `ps`, `kill`, `lsdev`, `lsblk`, `df`, `dmesg`, `pprof`, `reboot`, `halt`, etc.), `sshd` (`x/crypto/ssh` + SFTP v3), `edit`, `coreutils`, `hello`.
- `board/`: platform code behind build tags (`virt`, `applem1`, `hosted`).
- `tools/`: `mkimage`, `mkdisk`, `efiboot`, `m1n1boot`, `clipd`, `ninepd`, `godeep-partition.sh`, `mktestfs.sh`, `parallels/GoDeep.config.pvs`, `githooks/pre-commit`.
- `docs/`: design & hardware docs (see `docs/README.md`).

---

## Rules & Conventions

1. **Context first, cancel promptly**: Every blocking kernel/driver API takes `context.Context` first and must return promptly on `ctx.Done()`. Kill is cooperative — a goroutine that ignores `ctx` cannot be killed.
2. **Never use bare `go` in kernel or program code**: Spawn goroutines with `p.Go(fn)` (or `proc.Kthread` for kernel threads) so they are attributed to a PID and panics kill only that Proc.
   - *Accepted exception*: trusted third-party libraries (`gVisor`, `x/crypto/ssh`, `mvdan.cc/sh/v3`) spawn internal goroutines. Always invoke them from a Proc and fuzz untrusted inputs (e.g., `FuzzPreAuth`).
3. **Capabilities, no global mutable state**: Pass capabilities (`cap.Net`, `*vfs.NS`, `*klog.Log`, etc.) into Procs; do not add global registries or mutable namespaces (exception: read-only `prog.Register` and `dev.Register` during `init()`).
4. **Ownership & channels over shared mutexes**: One goroutine owns each hardware device and mutable resource; transfer ownership (e.g., `*dma.Buffer`) over channels rather than sharing memory under locks.
5. **Strict platform separation**: Platform-specific code lives exclusively in `board/*` behind `//go:build godeep` / `!godeep`. `kernel/*` must never import `board/*`. Core packages and `drivers/*` must compile and pass tests on the host.
5a. **One app, one name, one database**: Every app is a godeep program with the same name on every target; there are no hosted apps. All app logic and state live in godeep and godeep.db; the native UIs (`mac-app`, `windows-app`, `linux-app`, `ios-app`) keep no state and no logic of their own (no SQLite, UserDefaults, QSettings, registry or files) and know only what godeep publishes to their components and what the user sends back. Skill `one-app` (`.agents/skills/one-app/SKILL.md`).
5b. **Kill wait times**: No waiting for shell or terminal. Execute steps with double time backoff do 3 rounds and then declare failure if the step still has not succeeded. Skill `kill-wait` (`.agents/skills/kill-wait/SKILL.md`).
6. **Memory safety & `unsafe`**: No `unsafe` outside `board/*`, `kernel/dev`, `kernel/mmio`, and `kernel/dma` atomic word accessors.
7. **Driver contract**:
   - Place portable drivers in `drivers/<vendor>/<device>` taking `func(base uint64) mmio.Regs`.
   - Register via `dev.Register` in board `init()`; implement `Run(ctx, *dev.Device)`; call `d.Ready(svc)` when operational.
   - Service interrupts via `<-line.C` followed by `line.Done()` (oneshot).
   - Use single 32-bit/64-bit atomic MMIO accesses (`mmio.Window` / `atomic.LoadUint32` / `StoreUint32`); never read-modify-write write-1-to-set/clear (W1S/W1C) registers.
   - Put FDT/ADT resolution helpers in the driver package, and pass results (or resolution errors) through `dev.Node.Config`.
8. **No fake hardware**: Never write, keep or use anything that stands in for hardware: register models (no `mmio.Fake`, it's deleted), device or firmware models, simulated coprocessors, mailboxes, buses, NICs, disks, RAM disks, disk images or in-memory/generated disks used as disks (e.g. `fat.Format`, `block.MakeGPT`, in-memory `io.ReaderAt`/`io.WriterAt` disk builders), invented IOMMU/DART address-translation callbacks (`DARTLookup`), displays, framebuffers, physical memory, fake `/proc` or `/sys` trees, test-only roots, mocking libraries, replays of recorded traffic standing in for the other side, or tests that replay saved hardware/boot-status databases (`hardware.db` / `StatusConfirmed`) as passing tests instead of checking a real boot log. Real environments are the test environments: **Parallels counts as real** (`make parallels`, `make check-parallels`), so does the Mac (`make native`) and the host OS. Code that no real environment can run yet is written without a stand-in, and its untested state is said plainly in its status doc (`docs/mac/NativeMac.md` for the Mac) and the progress table's notes (`godev progress set`): "not tested against real X; needs Y". Never call fake-backed results "tested". Pure logic (parsers, encoders, protocol arithmetic, algorithms on plain data) may have host tests, which still run 50× under the race detector. Enforced: `go run ./cmd/godeep nofakes` runs first in `make test` and in the pre-commit hook; a software-only double of godeep's own software goes in `tools/nofakes/allow.txt` with its reason, and only the user adds entries. The procedure for finding and removing fakes: skill `no-fakes`.
9. **Testing**:
   - Run `make test` (`go run ./tools/nofakes`, `go vet ./...`, `go test ./...`).
   - Stress-test pure-logic and concurrency changes with `go test -race -count=50 ./<pkg>`; hardware-facing code is tested on Parallels or the Mac only.
   - Verify bare-metal regressions with `make check-parallels` (Parallels, `tests/parallels`); on Omarchy `make check-omarchy`; after a native boot `make check-native`. `make check` lists them. Which tests run where: `docs/Testing.md`.
10. **Progress table**: record progress only with `godev progress set` (see "Progress table" below) and commit each dev cycle with `godev progress commit`. `docs/TargetMyMacProgress.log` is frozen history: never edit, rename, or delete it.
11. **Parallels `prlctl` operations**: All Parallels Desktop `prlctl` operations (`list`, `set`, `start`, `stop`, `resume`, `capture`, device add/set/del, etc.) are explicitly allowed for configuring, booting, and testing the `GoDeep` VM (`make parallels`, `make check-parallels`). The sanitized VM configuration template lives at `tools/parallels/GoDeep.config.pvs`.

---

## Progress table: update it and commit after every dev cycle

Progress is kept as rows in **`docs/progress.db`** (SQLite, in git): one row per driver or subsystem (`drivers/apple/dcp`, `kernel/wm`) and capability (`brightness`), with three milestones: **started**, **parallels** (first seen working on Parallels) and **native** (confirmed by a native boot of the Mac). `docs/Progress.md` is generated from it; never edit that file by hand. The old `docs/TargetMyMacProgress.log` is frozen history (still guarded by the pre-commit hook; `godev progress "entry"` now refuses).

A dev cycle is one piece of work that builds and passes its tests. At the end of **every** one:

1. Update the rows it touched, as `gemini`:
   ```
   go run ./cmd/godeep godev progress set DRIVER "CAPABILITY" --agent gemini [--started now] [--parallels now|DATE|n/a] [--native "YYYY-MM-DD HH:MM"|n/a] --notes "evidence; what's left"
   ```
   A new capability is a new row. `--parallels` only when you saw it work on Parallels; `--native` only from a native boot's evidence (log, photo, ssh), with that boot's time. Built-but-not-run is said in `--notes` ("not tested against real X; needs Y"), never as a date. `godev progress ls [DRIVER]` shows rows.
2. Stage the files of this cycle by name (`git add PATH...`; never `git add -A`, never secrets), then commit with the message the table makes:
   ```
   go run ./cmd/godeep godev progress message                      # preview
   go run ./cmd/godeep godev progress commit --trailer "Co-Authored-By: Gemini <noreply@google.com>"
   ```
   `progress commit` stages `docs/progress.db` and `docs/Progress.md`, writes the subject from the changed rows (milestones first, then the notes' first sentence) and a body per row, and commits what is staged. If the commit fails, the changes stay pending.

This is standing permission to commit and deploy at the end of each dev cycle, and only then: **always push changes to GitHub (`git push origin main`) and deploy + reboot GoDeep (`REBOOT=1 go run ./cmd/godeep godev push`, or `gooutside <HOST>:5640 push bin/godeep-arm64/godeep-applem1.img -reboot` over LAN if USB-C is not attached, then verify `godev check-native-link`) without asking** — the user will explicitly say if deployment needs to be interrupted. Never commit someone else's unstaged work.

---

## Platform Constraints & Known Gotchas

### `GOOS=godeep GOARCH=arm64` General
- No `cgo`, no `plugin`, no `os/exec`, no `os.Pipe()` (use `io.Pipe()` in pure Go; pass `nil` stdin to `mvdan` `interp.StdIO` unless it is an `*os.File`).
- SMP is supported on `board/virt` (Parallels, 8 cores via PSCI).

### arm64 / `board/virt` (Parallels Desktop)
- **UEFI boot**: Loaded by `tools/efiboot` (`BOOTAA64.EFI`) with a DTB from `tools/efiboot/mkdtb`.
- **Clipboard bridge**: `tools/clipd` on macOS (`10.211.55.2:5641`) bridges `Cmd+C`/`Cmd+V` and `pbcopy`/`pbpaste` in both `simplefb` console and `desktop`.
- **Entry assembly**: `entry_arm64.s` must stay position-independent until self-relocation completes (`IMAGE_BASE` must equal `TEXT_START - 0x1000` in `Makefile`).

### arm64 / `board/applem1` (Apple M1 Pro)
- **1 TB DRAM base**: M1 DRAM starts at `0x100_0000_0000` (1 TB), mapped via `kernel/pgtable` (4-level, 48-bit VA).
- **EL2 VHE drop**: Apple cores force `HCR_EL2.E2H=1`; `entry_arm64.s` checks `E2H` before configuring `CPTR_EL2`/`CNTHCTL_EL2` and drops to EL1.
- **Watchdog & early fault screen**: 30 s watchdog is armed and petted every 10 s; `goos.Exit` and `lateFault` stop it so halt/fault screens stay readable. Early boot draws numbered stage squares (1–4) and a red fault screen (`ESR`/`ELR`/`FAR`) via `//go:nosplit` `simplefb.Early`.
- **DMA alignment**: Apple DART requires 16 KB-aligned buffers (`dma.Alloc(size, 16384)`).
- **SSD write fence**: Writes to the Mac's NVMe SSD are fenced strictly to the `GODEEPDATA` FAT32 partition (`block.BasicDataFAT32("GODEEPDATA")`).

---

## Documentation Index

- `README.md`: Getting-started tutorial and shell walkthrough.
- `CLAUDE.md`, `GROK.md`, `board/virt/CLAUDE.md`: Agent instructions and `board/virt` HVF/SMP constraints.
- `docs/README.md`: Full documentation index (including component READMEs).
- `docs/Testing.md`: **No fake hardware** policy and real-environment test coverage (Host, Parallels, Omarchy, Native Mac).
- `docs/os/Layout.md`: Full package, driver, and tool tour.
- `docs/os/architecture.md`: Current phase status and original Phase-0 design proposal.
- `docs/os/DriverModel.md`: Driver rules, DMA, IRQ bridge, device manager, RTKit, and hardware bugs found.
- `docs/os/UnderstandingGoRoutineFailure.md`: Which goroutine failures kill one process vs. stop the machine.
- `docs/os/ProcessesvsGoRoutines.md`: Processes and threads in Linux/macOS vs. goroutines.
- `docs/os/GUI.md`, `docs/os/GUIProgress.md`, `docs/os/StyleSheets.md`: Core Animation (`pkg/ca`), `pkg/compositor`, `.gss` style sheets, and Omarchy desktop design.
- `docs/os/SSHServer.md`: `sshd`, networking, SFTP, and SSH client.
- `docs/os/ShellUpgrades.md` & `docs/os/gomium.md`: Shell (`mvdan.cc/sh/v3`, POSIX paths) and Gomium pure-Go browser (`apps/gomium/README.md`).
- `docs/parallels/TargetParallels.md` & `docs/parallels/Parallels.md`: Parallels Desktop ARM64 VM hardware inventory, workflow, and native parity (`godeep.native`).
- `docs/mac/NativeMac.md`: Native Mac status and the plan to finish it.
- `docs/mac/DevStation.md` & `docs/mac/DriverDevLoop.md`: Dev station (USB-C CDC-NCM GoOutside), `stable`/`latest` boot slots, and the driver dev loop.
- `docs/mac/UseOmarchy.md` & `docs/mac/LinuxCoverage.md`: Omarchy reference captures, RTKit trace diffing, and Linux vs. godeep driver coverage.
- `docs/mac/TargetMyMac.md`: M1 Pro hardware inventory, Go driver coverage, native boot status, and milestones.
- `docs/mac/PartitioningMac.md`: macOS partitioning runbook, ESP install, and boot/fault diagnostics.
- `docs/mac/AGX.md`, `docs/mac/WiFi.md`, `docs/mac/SMPComparison.md`, `docs/mac/SQLiteFileSystemForAppleSilicon.md`: GPU, BCM4387 Wi-Fi, SMP, and raw SQLite filesystem docs.
- `docs/tooling/BinBuilds.md`, `docs/tooling/DevTools.md`, `docs/tooling/GoToolchain.md`: `bin/` layout, Delve/debugging, and self-hosting Go toolchain.
- `docs/research/GoDeepQandA.md`, `docs/research/ReUsingGVisor.md`, `docs/research/TinyGoAssessment.md`, `docs/research/XNUPort.md`: Research assessments and Q&A.

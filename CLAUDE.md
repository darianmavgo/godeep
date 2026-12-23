# godeep

godeep is a kernel and OS written in Go where **Go's concurrency model is the process model**. It has no separate address spaces and no OS context switches:

| Classic OS | godeep |
|---|---|
| Process | `proc.Proc`: PID, root `context.Context`, a supervised goroutine group, capability table, stdio channels, accounting |
| fork/exec | `proc.Spawn(ctx, prog, args, caps)` |
| kill / signals | context cancel + `Signals` channel (cooperative, see Constraints) |
| Scheduler | the Go runtime scheduler (GMP); the kernel only adds policy and accounting |
| Syscalls | ordinary method calls on capability interfaces (`cap.File`, `cap.Net`, …) |
| IPC / pipes | typed channels; `ipc.Port` for named request/reply services |
| File descriptors | capability handles (unforgeable Go values that are passed in) |
| Drivers | one goroutine owns each device; IRQs are delivered as channel sends |
| Programs | compiled into the image and registered via `init()` and shell builtins (`apps/sh`) |

Isolation comes from the language: everything runs in one address space, and Go's memory safety stands in for the MMU. The kernel runs bare-metal on **`GOOS=godeep GOARCH=arm64`** (custom Go 1.27.4 fork in `goos-godeep-goarch-arm64`, with SMP support), with two bare-metal board targets:
- **arm64 on Parallels Desktop (`board/virt`, default)** — 8 cores via PSCI, UEFI `tools/efiboot` + DTB
- **arm64 on Apple M1 Pro (`board/applem1`)**, booted directly via m1n1 (`make native` / `make native deploy`)

The same core also builds as a **hosted** binary (`!godeep`) for macOS/Linux, which is used for fast development and tests.

Native Mac status and plan: `docs/mac/NativeMac.md`. Which tests run where (host, Parallels, Omarchy, native): `docs/Testing.md`. Original design: `docs/os/architecture.md`.

## Toolchain setup (one time)

- Host Go: `brew install go`
- Bare-metal Go (`GOOS=godeep GOARCH=arm64`): `make toolchain-godeep` (alias `make goos-godeep-goarch-arm64`; the fork's source is in this repo, `goos-godeep-goarch-arm64/`; change the runtime there and commit it with the kernel)
- UEFI bootloader tools (Parallels): `brew install lld`

## Build

The build is Go: `cmd/godev` does every target, and the Makefile only forwards to it (`make X VAR=v` = `go run ./cmd/godev X VAR=v`). Variables come from arguments, then the environment, then the host's godeep.db (`godev config set PD_CPUS 4`; `make vars` lists them and where each came from), then defaults. New build steps go in `cmd/godev`, not in shell or the Makefile; only OS-bound tools stay external (prlctl, diskutil, asahi-bless, clang for efiboot; `docs/tooling/BuildTool.md`).

```
make test              # host tests: tools/nofakes, go vet ./... && go test ./... (pure logic; core packages must stay host-buildable)
make hosted-run        # run the kernel as a normal process (alias: make macapp). make hosted builds the binary and stops
make everywhere64      # godeep-hosted for every 64-bit GOOS/GOARCH (bin/<os>-<arch>/) + both bare-metal images
make kernel            # build bin/godeep-arm64/godeep-$(BOARD).elf with GOOS=godeep GOARCH=arm64
make image             # arm64 Linux-style Image (bin/godeep-arm64/godeep-$(BOARD).img) for Parallels efiboot / m1n1
make godeep-native     # print and run the exact go build for GoDeep on Apple Silicon (board/applem1 → bin/godeep-arm64/godeep-applem1.img); not GoBoot. NOFW=1 skips embedded Wi-Fi/BT firmware
make deploy            # send that Image to a boot slot: ADDR=host:5650 → `godeep goboot push` (SLOT=1|2 or inactive; CONFIRM=1 to write); mounted BOOTGODEEP1|2 → local Image.gz copy; else ESP GoBoot pack (MODE=esp). Slot net/local dry-run unless CONFIRM=1 or DRY=0
make parallels         # the only Parallels boot: build, boot the GoDeep VM at its max (host cores - 2, ~62% RAM, Retina, virtio-gpu that follows the window size: docs/parallels/Parallels.md, faster-vm/PMU), then a visual check: screenshots + bug report in bin/parallels/look/latest/ (LOOK=0 skips; skill: look)
make parallels-hot     # air (go tool air, .air.toml): rebuild and reboot the Parallels VM on .go/.s changes (starts tools/clipd; alias: make hot). hosted-hot, gofar-hot, linux-hot, macos-hot, win11-hot, gooutside-hot: the same shape (docs/MigratingAir.md)
make vars | make config # godev's variables; config set/get/unset keeps one in godeep.db (dev.build)
make launch linux      # the native app under air (.air.linux.toml; also macos, win11): build, stop older godeep and windows, start the new ones, again on every change (HOT=0: once = make linux-run)
make macos             # macOS menu bar app mac-app/build/GoDeep.app (Swift, from sqlswift) + godeep --tray inside it; macos-run, macos-test, macos-shots (docs/mac/TargetMacUI.md)
make clipd             # macOS clipboard bridge (pbcopy/pbpaste <-> godeep on :5641)
make ssh-parallels     # ssh into godeep running in Parallels
make check             # list the check-* targets. VAR=0 turns a flag off (make help says which)
make check-parallels   # Parallels tests: go test -tags parallels ./tests/parallels/ (boots the VM; REUSE=1, LOOK=0)
make check-omarchy     # on Omarchy (Asahi on this Mac): go test -tags omarchy ./tests/omarchy/
make check-native      # after a native boot: go test -tags native ./tests/native/ (its log.txt, or LOG=FILE)
make native            # host tests + Mac image + deploy to Mac ESP (no prompts; DRY=1 to preview); on Omarchy it runs tools/omarchy/native.sh (REBOOT=1 reboots into godeep)
make native deploy     # same as make native (single deploy, no confirmations)
make slots             # the Mac's boot slots: stable (kernel in m1n1/boot.bin) and latest (on GODEEPDATA); make native deploys latest (STABLE=1: stable)
make slot SLOT=stable  # switch slots from Omarchy (make promote: latest -> stable); docs/mac/DevStation.md
make goboot            # build the boot image and stop: bin/goboot/goboot.bin and bin/godeep-arm64/godeep-applem1.img. No deploy, no reboot
make goboot deploy     # build that image and deploy it in the latest boot slot (REBOOT=1 reboots; DRY=1 previews)
make push              # from a dev station: build, push into the Mac's latest slot over USB-C (GoOutside), reboot it
make keys              # dev SSH keys, kept in godeep.db (dev.ssh), written out to bin/ssh and apps/sshd/keys/ (gitignored)
make ssh               # interactive ssh into godeep: the macapp if running, else the Parallels VM (CMD='ps' runs one command)
```

## Layout

Full package/driver/tool tour: **`docs/os/Layout.md`** (read it before working in an unfamiliar subsystem). Quick map:

- `cmd/godeep/` bare-metal entry, `cmd/godeep-hosted/` host entry
- `kernel/…` portable core, **no board imports** (`proc`, `tty`, `ipc`, `dev`, `irq`, `dma`, `vfs`, `cap`, `klog`, `pstore`, `wm`, `vt`, …)
- `drivers/<vendor>/<device>` portable drivers on `mmio.Regs` (see `docs/os/DriverModel.md`); tested on Parallels or the Mac, never against fake hardware
- `fs/…` filesystems as `io/fs.FS`; `net/…` gVisor netstack + hosted net
- `apps/…` `initd`, `sh` (+ builtins, desktop), `sshd`, `coreutils`, `gofar`
- `pkg/…` `ca`, `compositor`, `gooutside`, `settings` (**godeep.db**, see the SQLite rule below), `sqlvfs` (SQLite on godeep volumes), `sqlraw` (SQLite on a raw partition; `fs/sqlfs` is a filesystem on it)
- `board/*` the only platform code: `board/virt` (Parallels, constraints in `board/virt/CLAUDE.md`), `board/applem1` (this Mac), `board/hosted`
- `tools/…` host tools (mkimage, efiboot, pdlook, m1n1boot, omarchy + linuxref for the Mac: `docs/mac/UseOmarchy.md`, …)
- `docs/progress.db` (generated view `docs/Progress.md`): the progress table, one row per driver and capability; see "Progress table" below. `docs/TargetMyMacProgress.log` (then `.2.log`, …): the old progress log, frozen 2026-12-09: **never edit, rename or delete a part** (the pre-commit hook refuses commits that do)

## Progress table: update it and commit after every dev cycle

Progress is kept as rows in **`docs/progress.db`** (SQLite, in git): one row per driver or subsystem (`drivers/apple/dcp`, `kernel/wm`) and capability (`brightness`), with three milestones: **started**, **parallels** (first seen working on Parallels) and **native** (confirmed by a native boot of the Mac). `docs/Progress.md` is generated from it; never edit that file by hand. The old `docs/TargetMyMacProgress.log` is frozen history (still guarded by the pre-commit hook; `godev progress "entry"` now refuses).

A dev cycle is one piece of work that builds and passes its tests. At the end of **every** one:

1. Update the rows it touched, as `claude`:
   ```
   go run ./cmd/godeep godev progress set DRIVER "CAPABILITY" --agent claude [--started now] [--parallels now|DATE|n/a] [--native "YYYY-MM-DD HH:MM"|n/a] --notes "evidence; what's left"
   ```
   A new capability is a new row. `--parallels` only when you saw it work on Parallels; `--native` only from a native boot's evidence (log, photo, ssh), with that boot's time. Built-but-not-run is said in `--notes` ("not tested against real X; needs Y"), never as a date. `godev progress ls [DRIVER]` shows rows.
2. Stage the files of this cycle by name (`git add PATH...`; never `git add -A`, never secrets), then commit with the message the table makes:
   ```
   go run ./cmd/godeep godev progress message                      # preview
   go run ./cmd/godeep godev progress commit --trailer "Co-Authored-By: Claude <noreply@anthropic.com>"
   ```
   `progress commit` stages `docs/progress.db` and `docs/Progress.md`, writes the subject from the changed rows (milestones first, then the notes' first sentence) and a body per row, and commits what is staged. If the commit fails, the changes stay pending.

This is standing permission to commit and deploy at the end of each dev cycle, and only then: **always push changes to GitHub (`git push origin main`) and deploy + reboot GoDeep (`REBOOT=1 go run ./cmd/godeep godev push`, or `gooutside <HOST>:5640 push bin/godeep-arm64/godeep-applem1.img -reboot` over LAN if USB-C is not attached, then verify `godev check-native-link`) without asking** — the user will explicitly say if deployment needs to be interrupted. Never commit someone else's unstaged work.

## Rules

- Every kernel API takes `context.Context` first and **must return promptly when it is cancelled**. This is what makes kill work.
- Never use a bare `go` statement in kernel or program code. Start goroutines with `p.Go(fn)` so they are accounted to a Proc and their panics are contained (a panic kills the proc, not the kernel). Exception we accept: libraries (gVisor, `x/crypto/ssh`) start their own goroutines. They inherit the caller's pprof labels (so `ps` attributes them), but their panics stop the kernel: call them from a Proc, and fuzz untrusted input (`apps/sshd` `FuzzPreAuth`).
- There are no global mutable namespaces. Authority comes only from capabilities passed to a Proc.
- Prefer channels and ownership (one goroutine owns the state) over shared memory with mutexes.
- **Everything kept between boots goes in SQLite**: one database, `GODEEPDATA:godeep/godeep.db` (`pkg/settings`; `docs/os/Settings.md`). That covers Wi-Fi networks (`wifi.networks`), Bluetooth bonds (`bluetooth.bonds`), environment variables (`env`, shell `setenv`), config files (`config.files`: `godeep.conf`, `rc`), any package's own state (`settings.ForPackage[T](st, "<import path>")`), the dev tool's variables and keys (`dev.build`, `dev.ssh`), API keys and tokens (`secrets`, by env var name: shell `secrets`, `make secrets`; `docs/os/Secrets.md`) and caches of files an app can fetch again (the `cache` table: `st.Cache(ns)`, gofar's HTTP cache). On a host the database is in `fs/hostdir.UserData()`. Never add a JSON, ini or dot file to keep state: add a namespace, and a view in a new migration if people will read it. Older files go in once with `Store.ImportFile`. Inspect it with shell `settings` / `settings sql`, or `sqlite3 /mnt/godeepdata/godeep/godeep.db` on Omarchy. The file is as cross-platform as the Go toolchain (`docs/os/Settings.md` "Compatibility", tests in `pkg/settings/compat_test.go`): migrations only add (the core tables are frozen), a newer file never locks out an older build, and a value for one platform goes in `settings_for` with its target (`PutFor`, a scoped namespace, `settings -for`), never into the shared row
- Platform-specific code lives only in `board/*`, behind `//go:build godeep` / `!godeep`.
- **One app, one name, one database.** Every app is a godeep program with the same name on every target; there are no hosted apps. All app logic and state live in godeep and godeep.db; the native UIs (`mac-app`, `windows-app`, `linux-app`, `ios-app`) keep no state and no logic of their own (no SQLite, UserDefaults, QSettings, registry or files) and know only what godeep publishes to their components and what the user sends back. Skill `one-app` (`.claude/skills/one-app`, `.agents/skills/one-app`).
- **Kill wait times.** No waiting for shell or terminal. Execute steps with double time backoff do 3 rounds and then declare failure if the step still has not succeeded. Skill `kill-wait` (`.claude/skills/kill-wait`, `.agents/skills/kill-wait`, `.cursor/skills/kill-wait`).
- **No fake hardware.** Never write, keep or use anything that stands in for hardware: register models (no `mmio.Fake`, it's deleted), device or firmware models, simulated coprocessors, mailboxes, buses, NICs, disks, RAM disks, disk images or in-memory/generated disks used as disks (e.g. `fat.Format`, `block.MakeGPT`, in-memory `io.ReaderAt`/`io.WriterAt` disk builders), invented IOMMU/DART address-translation callbacks (`DARTLookup`), displays, framebuffers, physical memory, fake `/proc` or `/sys` trees, test-only roots, mocking libraries, replays of recorded traffic standing in for the other side, or tests that replay saved hardware/boot-status databases (`hardware.db` / `StatusConfirmed`) as passing tests instead of checking a real boot log. Real environments are the test environments: **Parallels counts as real** (`make parallels`, `make check-parallels`), so does the Mac (`make native`) and the host OS. Code that no real environment can run yet is written without a stand-in, and its untested state is said plainly in its status doc (`docs/mac/NativeMac.md` for the Mac) and the progress table's notes (`godev progress set`): "not tested against real X; needs Y". Never call fake-backed results "tested". Pure logic (parsers, encoders, protocol arithmetic, algorithms on plain data) may have host tests, which still run 50× under the race detector. Enforced: `go run ./cmd/godeep nofakes` runs first in `make test` and in the pre-commit hook; a software-only double of godeep's own software goes in `tools/nofakes/allow.txt` with its reason, and only the user adds entries. The procedure for finding and removing fakes: skill `no-fakes`.
- Pure-logic code gets host unit tests, run repeatedly with the race detector (`go test -race -count=50`). Repetition found most of the bugs so far. Hardware-facing code is tested only on Parallels or the Mac.
- Drivers: one goroutine owns the device; register with `dev.Register` from `init()`; implement `Run(ctx, d)`; call `d.Ready(svc)`; service interrupts with `<-line.C` then `line.Done()`.
- Device registers: single 32-bit `atomic.Load/StoreUint32` accesses (HVF can't decode paired MMIO). Never read-modify-write a write-1-to-set/clear register.

## Constraints to remember

Board-specific constraints: `board/virt/CLAUDE.md`.

- **Scheduling (godeep runtime, `goos-godeep-goarch-arm64/src/runtime/*_godeep*`):** there is no sysmon; preemption is a per-core 10 ms timeslice checked from the timer IRQ (`preempt_godeep.go`), so a CPU-bound loop no longer owns its core forever, but it still delays timers on that core by up to a slice. The Mac has timer interrupts and WFI idle since the 2026-12-15 19:45 boot (`board/applem1/irq.go`); its kernels still build with `GOEXPERIMENT=preemptibleloops` (a preemption check on every loop back-edge) and each idle core calls `godeep.Retake` (the runtime's lock-free timeslice check), so stop-the-world and the slice still reach a busy core. Idle Ms sleep in the board's `godeep.Idle` (board/virt `idle.go`, `maxIdle` 1 s) and `semawakeup` wakes them with `godeep.Wake` (an SGI). Fine-grained cross-core hand-offs (pipes of small writes) cost a wake-up each, so they are slower with several cores than on one

- **CPU faults are panics:** page 0 is unmapped (`pgtable.NilGuard`), and a synchronous fault in Go code goes vector → `faultPanic` (`arch/arm64/cpu_arm64.s`, board sets `arm64.FaultPanics`) → `runtime·godeepFault` → `runtime.sigpanic` (`sigpanic_godeep.go`), so it kills only its Proc, any number of times. SError, hangs, throws and memory corruption remain machine-wide: `docs/os/UnderstandingGoRoutineFailure.md`. `crash` (coreutils) faults on purpose
- **Kill is cooperative.** Go cannot preempt-kill a goroutine. A cancelled Proc dies at its next blocking kernel call.
- `GOOS=godeep` has no cgo, no `plugin` and no `os/exec`. Every program is compiled into the image; there is no dynamic loading (the WASM runtime was removed 2026-11-28).
- Single address space means trust: only memory-safe Go (no `unsafe` outside `board/*`, `kernel/dev`, `kernel/mmio` and `kernel/dma`'s word accessors).

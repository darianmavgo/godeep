# godeep documentation index

Start with [`README.md`](../README.md) for the hands-on tutorial, or [`CLAUDE.md`](../CLAUDE.md) / [`GEMINI.md`](../GEMINI.md) for the rules, build commands and constraints. Package tour: [`Layout.md`](Layout.md).

## The Mac (native)

| Document | What it covers |
|---|---|
| [`NativeMac.md`](NativeMac.md) | **Start here.** Every native boot so far, the status of each subsystem with evidence, what "complete" means, and the phased plan |
| [`TargetMyMac.md`](TargetMyMac.md) | Reference: the M1 Pro's hardware, which Go package drives each block and what it was ported from, the driver foundation, the boot path |
| [`PartitioningMac.md`](PartitioningMac.md) | Runbook: the godeep boot entry and `GODEEPDATA` partition next to macOS and Omarchy, `make native`, boot stages and the fault screen |
| [`TargetMyMacProgress.log`](TargetMyMacProgress.log) | Append-only dated log of native work. **Never edit**: append with `tools/progress-log.sh` (enforced by `tools/githooks/pre-commit`) |
| [`AGX.md`](AGX.md) | The GPU driver: how AGX works, stages, status |
| [`WiFi.md`](WiFi.md) | BCM4387 Wi-Fi bring-up (W0–W5) |
| [`SMPComparison.md`](SMPComparison.md) | How m1n1, Asahi Linux and XNU start cores, send IPIs and idle |
| [`godeep_on_apple_m1_pro_targetmymac_md_reference.html`](godeep_on_apple_m1_pro_targetmymac_md_reference.html) | Visual reference and acronym glossary for the Mac's hardware |

## Parallels, building, tools

| Document | What it covers |
|---|---|
| [`Parallels.md`](Parallels.md) | The GoDeep VM: `tools/efiboot`, `make parallels`, `make hot`, `godeep.native`, virtio-gpu, the clipboard bridge |
| [`BinBuilds.md`](BinBuilds.md) | The `bin/` layout and every host binary |
| [`DevTools.md`](DevTools.md) | Assessment: Delve, `go test` and the `go` command for godeep |
| [`GoToolchain.md`](GoToolchain.md) | What it takes to run the Go toolchain inside godeep |

## The OS

| Document | What it covers |
|---|---|
| [`DriverModel.md`](DriverModel.md) | Driver rules, `kernel/dma`, `kernel/irq`, `kernel/dev`, `kernel/rtkit`, portable `drivers/*`, hardware bugs met |
| [`UnderstandingGoRoutineFailure.md`](UnderstandingGoRoutineFailure.md) | Which goroutine failures kill one process and which stop the machine |
| [`ProcessesvsGoRoutines.md`](ProcessesvsGoRoutines.md) | Processes and threads in Linux/macOS vs goroutines |
| [`SSHServer.md`](SSHServer.md) | `apps/sshd` (SSH + SFTP v3), the `ssh` client, networking and 9P |
| [`SQLiteFileSystemForAppleSilicon.md`](SQLiteFileSystemForAppleSilicon.md) | sqlfs: a filesystem in SQLite on a raw partition (design defaults, and how godeep implements them) |
| [`ShellUpgrades.md`](ShellUpgrades.md) | The shell: `mvdan.cc/sh/v3`, POSIX paths |
| [`GUI.md`](GUI.md) | The plan for an Omarchy-caliber desktop |
| [`GUIProgress.md`](GUIProgress.md) | Graphics layer by layer, with timestamps on Parallels and the Mac |
| [`gofar.md`](gofar.md) | GoFar, the pure-Go web browser |
| [`architecture.md`](architecture.md) | The original Phase-0 design, with a status note |

## Assessments (background reading)

| Document | What it covers |
|---|---|
| [`ReUsingGVisor.md`](ReUsingGVisor.md) | What godeep reuses from gVisor (the netstack) and which "syscalls" are worth building |
| [`GoDeepQandA.md`](GoDeepQandA.md) | Q&A: Apple Silicon firmware and RTKit, scheduling, self-hosting Go |
| [`TinyGoAssessment.md`](TinyGoAssessment.md) | The godeep Go fork vs TinyGo |
| [`XNUPort.md`](XNUPort.md) | What would differ had godeep started as an XNU-to-Go port |
| [`storage-safety-layers.html`](storage-safety-layers.html) | Storage safety layers across OS and runtime stacks |

Removed 2026-12-01 as obsolete (in git history): `GoGpuSupport.md` (QEMU-era display options; see `GUI.md`, `GUIProgress.md`, `AGX.md`), `ParallelsImitateNative.md` (now `Parallels.md`), `Using2Computers.md` (the tethered two-machine workflow, dropped), `GUI_ideas.md` (a stub).

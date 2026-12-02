# godeep documentation index

Start with [`README.md`](../README.md) for the hands-on tutorial, or [`CLAUDE.md`](../CLAUDE.md) / [`GEMINI.md`](../GEMINI.md) for the rules, build commands and constraints. Package tour: [`os/Layout.md`](os/Layout.md).

## The Mac (native) — `docs/mac/`

| Document | What it covers |
|---|---|
| [`mac/NativeMac.md`](mac/NativeMac.md) | **Start here.** Every native boot so far, the status of each subsystem with evidence, what "complete" means, and the phased plan |
| [`mac/UseOmarchy.md`](mac/UseOmarchy.md) | Omarchy (Asahi Linux on this Mac) as the reference: record what working drivers do, import it, replay it in tests, diff godeep against it |
| [`mac/TargetMyMac.md`](mac/TargetMyMac.md) | Reference: the M1 Pro's hardware, which Go package drives each block and what it was ported from, the driver foundation, the boot path |
| [`mac/PartitioningMac.md`](mac/PartitioningMac.md) | Runbook: the godeep boot entry and `GODEEPDATA` partition next to macOS and Omarchy, `make native`, boot stages and the fault screen |
| [`TargetMyMacProgress.log`](TargetMyMacProgress.log) | Append-only dated log of native work. **Never edit**: append with `tools/progress-log.sh` (enforced by `tools/githooks/pre-commit`) |
| [`mac/AGX.md`](mac/AGX.md) | The GPU driver: how AGX works, stages, status |
| [`mac/WiFi.md`](mac/WiFi.md) | BCM4387 Wi-Fi bring-up (W0–W5) |
| [`mac/SMPComparison.md`](mac/SMPComparison.md) | How m1n1, Asahi Linux and XNU start cores, send IPIs and idle |
| [`mac/SQLiteFileSystemForAppleSilicon.md`](mac/SQLiteFileSystemForAppleSilicon.md) | Raw SQLite filesystem design for Apple Silicon (`pkg/sqlraw`, `fs/sqlfs`) |
| [`mac/m1-pro-reference.html`](mac/m1-pro-reference.html) | Visual reference and acronym glossary for the Mac's hardware |

## Parallels Desktop (VM) — `docs/parallels/`

| Document | What it covers |
|---|---|
| [`parallels/TargetParallels.md`](parallels/TargetParallels.md) | **Start here.** Parallels Desktop 27 ARM64 VM (`board/virt`) hardware inventory, Go driver coverage, status, and remaining gaps |
| [`parallels/Parallels.md`](parallels/Parallels.md) | The GoDeep VM runbook: `tools/efiboot`, `make parallels`, `make hot`, `godeep.native`, virtio-gpu, the clipboard bridge, and gotchas |

## Building & tools — `docs/tooling/`

| Document | What it covers |
|---|---|
| [`tooling/BinBuilds.md`](tooling/BinBuilds.md) | The `bin/` layout and every host binary |
| [`tooling/DevTools.md`](tooling/DevTools.md) | Assessment: Delve, `go test` and the `go` command for godeep |
| [`tooling/GoToolchain.md`](tooling/GoToolchain.md) | What it takes to run the Go toolchain inside godeep |

## The OS — `docs/os/`

| Document | What it covers |
|---|---|
| [`Testing.md`](Testing.md) | **No fake hardware**: where each package is tested for real (Parallels, the Mac, pure logic on the host) and what is not tested against real hardware |
| [`os/DriverModel.md`](os/DriverModel.md) | Driver rules, `kernel/dma`, `kernel/irq`, `kernel/dev`, `kernel/rtkit`, portable `drivers/*`, hardware bugs met |
| [`os/UnderstandingGoRoutineFailure.md`](os/UnderstandingGoRoutineFailure.md) | Which goroutine failures kill one process and which stop the machine |
| [`os/ProcessesvsGoRoutines.md`](os/ProcessesvsGoRoutines.md) | Processes and threads in Linux/macOS vs goroutines |
| [`os/SSHServer.md`](os/SSHServer.md) | `apps/sshd` (SSH + SFTP v3), the `ssh` client, networking and 9P |
| [`os/ShellUpgrades.md`](os/ShellUpgrades.md) | The shell: `mvdan.cc/sh/v3`, POSIX paths |
| [`os/GUI.md`](os/GUI.md) | The plan for an Omarchy-caliber desktop |
| [`os/GUIProgress.md`](os/GUIProgress.md) | Graphics layer by layer, with timestamps on Parallels and the Mac |
| [`os/gofar.md`](os/gofar.md) | GoFar, the pure-Go web browser |
| [`os/architecture.md`](os/architecture.md) | The original Phase-0 design, with a status note |

## Assessments (background reading) — `docs/research/`

| Document | What it covers |
|---|---|
| [`research/ReUsingGVisor.md`](research/ReUsingGVisor.md) | What godeep reuses from gVisor (the netstack) and which "syscalls" are worth building |
| [`research/GoDeepQandA.md`](research/GoDeepQandA.md) | Q&A: Apple Silicon firmware and RTKit, scheduling, self-hosting Go |
| [`research/TinyGoAssessment.md`](research/TinyGoAssessment.md) | The godeep Go fork vs TinyGo |
| [`research/XNUPort.md`](research/XNUPort.md) | What would differ had godeep started as an XNU-to-Go port |
| [`research/storage-safety-layers.html`](research/storage-safety-layers.html) | Storage safety layers across OS and runtime stacks |

Removed 2026-12-01 as obsolete (in git history): `GoGpuSupport.md` (QEMU-era display options; see `os/GUI.md`, `os/GUIProgress.md`, `mac/AGX.md`), `ParallelsImitateNative.md` (now `tooling/Parallels.md`), `Using2Computers.md` (the tethered two-machine workflow, dropped), `GUI_ideas.md` (a stub).

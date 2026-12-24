# godeep documentation index

Start with [`README.md`](../README.md) for the hands-on tutorial, or [`CLAUDE.md`](../CLAUDE.md) / [`GEMINI.md`](../GEMINI.md) / [`GROK.md`](../GROK.md) for the rules, build commands and constraints. Package tour: [`os/Layout.md`](os/Layout.md).

## The Mac (native) — `docs/mac/`

| Document | What it covers |
|---|---|
| [`mac/NativeMac.md`](mac/NativeMac.md) | **Start here.** Every native boot so far, the status of each subsystem with evidence, what "complete" means, and the phased plan |
| [`mac/MacOSParity.md`](mac/MacOSParity.md) | **Daily-driver feature parity vs. macOS**: Hardware, Desktop/WM, Gomium Web Browser (Chromium oracle metrics), Software Dev, and remaining gaps |
| [`mac/Hardware.md`](mac/Hardware.md) | **1-to-1 built-in M1 Pro hardware table** generated from SQLite (`docs/mac/hardware.db`, synced into `godeep.db` on every native boot; includes security hardware: SEP, Touch ID, AES, SART, NOR, DARTs) |
| [`mac/DevStation.md`](mac/DevStation.md) | Dev-station workflow (`godeep-hosted` + GoOutside over USB-C CDC-NCM) and `stable`/`latest` boot slots. Windows install: [`windows/TargetWindows.md`](windows/TargetWindows.md) |
| [`mac/KeyboardSymbols.md`](mac/KeyboardSymbols.md) | The keyboard's symbols (⌘ ⌥ ⇧, F-row icons): their Unicode code points and which godeep fonts draw them |
| [`mac/DriverDevLoop.md`](mac/DriverDevLoop.md) | Driver development loop notes (`gosmc`, `rtkitdiff`, trace blind spots) |
| [`mac/UseOmarchy.md`](mac/UseOmarchy.md) | Omarchy (Asahi Linux on this Mac) as the reference: record what working drivers do, import it, diff godeep against it |
| [`mac/LinuxCoverage.md`](mac/LinuxCoverage.md) | Generated comparison of Linux vs. godeep drivers on this Mac (`make omarchy-ref`) |
| [`mac/TargetMyMac.md`](mac/TargetMyMac.md) | Reference: the M1 Pro's hardware, which Go package drives each block and what it was ported from, the driver foundation, the boot path |
| [`mac/PartitioningMac.md`](mac/PartitioningMac.md) | Runbook: the godeep boot entry and `GODEEPDATA` partition next to macOS and Omarchy, `make native`, boot stages and the fault screen |
| [`Progress.md`](Progress.md) | Progress by driver and capability (started, Parallels, native), plus the macOS / Linux / Windows 11 comparison, generated from `progress.db`. **Never edit**: `godev progress set`, then `godev progress commit` |
| [`TargetMyMacProgress.log`](TargetMyMacProgress.log) | The dated log of native work until 2026-12-09. Frozen: never edit (enforced by `tools/githooks/pre-commit`) |
| [`mac/AGX.md`](mac/AGX.md) | The GPU driver: how AGX works, stages, status |
| [`mac/WiFi.md`](mac/WiFi.md) | BCM4387 Wi-Fi bring-up (W0–W5) |
| [`mac/RadioDrivers.md`](mac/RadioDrivers.md) | How Linux and macOS manage this Mac's Wi-Fi and Bluetooth (FullMAC, msgbuf, HCI, and the closed XNU kexts) |
| [`mac/SMPComparison.md`](mac/SMPComparison.md) | How m1n1, Asahi Linux and XNU start cores, send IPIs and idle |
| [`mac/SQLiteFileSystemForAppleSilicon.md`](mac/SQLiteFileSystemForAppleSilicon.md) | Raw SQLite filesystem design for Apple Silicon (`pkg/sqlraw`, `fs/sqlfs`) |
| [`mac/m1-pro-reference.html`](mac/m1-pro-reference.html) | Visual reference and acronym glossary for the Mac's hardware |

## Parallels Desktop (VM) — `docs/parallels/`

| Document | What it covers |
|---|---|
| [`parallels/TargetParallels.md`](parallels/TargetParallels.md) | **Start here.** Parallels Desktop 27 ARM64 VM (`board/virt`) hardware inventory, Go driver coverage, status, and remaining gaps |
| [`parallels/Parallels.md`](parallels/Parallels.md) | The GoDeep VM runbook: `tools/efiboot`, `make parallels`, `make parallels-hot`, `godeep.native`, virtio-gpu, the clipboard bridge, and gotchas |
| [`board/virt/CLAUDE.md`](../board/virt/CLAUDE.md) | `board/virt` HVF, IRQ, SMP, WFI, and entry assembly constraints |

## Windows 11 (dev station) — `docs/windows/`

| Document | What it covers |
|---|---|
| [`windows/TargetWindows.md`](windows/TargetWindows.md) | **Start here.** Install `logrecv` and `godeep-hosted` (GoOutside) on Windows 11, the PowerShell scripts, and the USB-C link to a Mac running godeep |
| [`linux/TargetOmarchy.md`](linux/TargetOmarchy.md) | godeep in the background on Omarchy: `godeep --tray` (tray icon, control socket) and `godeep-ui`, the Qt Quick window in `linux-app/` |
| [`mac/TargetMacUI.md`](mac/TargetMacUI.md) | godeep in the macOS menu bar: GoDeep.app (`mac-app/`, Swift, from sqlswift) with `godeep --tray` inside, tables everywhere (group, pivot, stats, filter language) |
| [`ios/TargetiOS.md`](ios/TargetiOS.md) | godeep hosted on iPhone & iPad: `GoDeepCore.xcframework` (`c-archive` in-process kernel over `AF_UNIX` socketpair) + `ios-app/` SwiftUI app |
| [`windows/USBNetworking.md`](windows/USBNetworking.md) | 2026-12-03 session: a Windows 11 PC cabled to this Mac's CDC-NCM gadget. No packet moved |
| [`mac/DevStation.md`](mac/DevStation.md) | The dev-station workflow and the `stable` / `latest` boot slots. The station was a Windows 11 PC to start with |

## Building & tools — `docs/tooling/`

| Document | What it covers |
|---|---|
| [`tooling/BinBuilds.md`](tooling/BinBuilds.md) | The `bin/` layout and every host binary |
| [`tooling/DevTools.md`](tooling/DevTools.md) | Assessment: Delve, `go test` and the `go` command for godeep |
| [`tooling/GapCheck.md`](tooling/GapCheck.md) | `tools/gapcheck`: finding by machine where Gomium answers otherwise than Chromium |
| [`tooling/GoToolchain.md`](tooling/GoToolchain.md) | What it takes to run the Go toolchain inside godeep |
| [`tooling/SQLiteGit.md`](tooling/SQLiteGit.md) | `make hooks`: sqldiff diffs and 3-way merges for `docs/progress.db` |

## The OS — `docs/os/`

| Document | What it covers |
|---|---|
| [`Testing.md`](Testing.md) | **No fake hardware**: where each package is tested for real (Parallels, the Mac, pure logic on the host) and what is not tested against real hardware |
| [`os/TraditionalOSTerms.md`](os/TraditionalOSTerms.md) | GoDeep and GoBoot in traditional OS terms: multi-stage bootloaders (SecureROM, iBoot, chainloading stage 1/2), ARM64 privilege levels (EL0–EL3), SASOS vs. monolithic/microkernel, kernel vs. user space |
| [`os/Layout.md`](os/Layout.md) | Detailed package, driver, and tool tour |
| [`os/GoOutside.md`](os/GoOutside.md) | GoOutside and GoShare: one peer protocol, LAN / USB-C / Tailscale transports, and the 2026-12-09 native LAN session |
| [`os/Settings.md`](os/Settings.md) | The one SQLite database (`GODEEPDATA:godeep/godeep.db`): Wi-Fi, env, styles, fonts, Tailscale, AI credentials |
| [`os/DriverModel.md`](os/DriverModel.md) | Driver rules, `kernel/dma`, `kernel/irq`, `kernel/dev`, `kernel/rtkit`, portable `drivers/*`, hardware bugs met |
| [`os/UnderstandingGoRoutineFailure.md`](os/UnderstandingGoRoutineFailure.md) | Which goroutine failures kill one process and which stop the machine |
| [`os/ProcessesvsGoRoutines.md`](os/ProcessesvsGoRoutines.md) | Processes and threads in Linux/macOS vs goroutines |
| [`os/UILink.md`](os/UILink.md) | godeep-hosted as the engine of a native UI (SqlSwift): inherited AF_UNIX socketpair, protocol, IPC rules |
| [`os/SSHServer.md`](os/SSHServer.md) | `apps/sshd` (SSH + SFTP v3), the `ssh` client, networking and 9P |
| [`os/ShellUpgrades.md`](os/ShellUpgrades.md) | The shell runs POSIX lines through `mvdan.cc/sh/v3` (2026-12-09); `git` is a builtin |
| [`os/NativeUIDuplication.md`](os/NativeUIDuplication.md) | Code duplicated across the Windows, Omarchy and macOS native apps: what can be removed, what becomes SQLite config (`ui.*` in godeep.db), what stays |
| [`os/GUI.md`](os/GUI.md) | The plan for an Omarchy-caliber desktop |
| [`os/GUIProgress.md`](os/GUIProgress.md) | Graphics layer by layer, with timestamps on Parallels and the Mac |
| [`os/StyleSheets.md`](os/StyleSheets.md) | Desktop `.gss` style sheets (`kernel/style`, `kernel/wm/styles/`, `tools/omarchystyle`) |
| [`os/gomium.md`](os/gomium.md) | Gomium, the pure-Go web browser |
| [`capability3d/WebGLViewerRoadmap.md`](capability3d/WebGLViewerRoadmap.md) | Milestones from GoDeep today (2026-12-09) to viewing `godeep_capability_3d.html` in Gomium (Software WebGL ES 2.0 & AGX/DCP hardware acceleration) |
| [`os/architecture.md`](os/architecture.md) | The original Phase-0 design, with a status note |

## Assessments (background reading) — `docs/research/`

| Document | What it covers |
|---|---|
| [`research/ReUsingGVisor.md`](research/ReUsingGVisor.md) | What godeep reuses from gVisor (the netstack) and which "syscalls" are worth building |
| [`research/GoDeepQandA.md`](research/GoDeepQandA.md) | Q&A: Apple Silicon firmware and RTKit, scheduling, self-hosting Go |
| [`research/TinyGoAssessment.md`](research/TinyGoAssessment.md) | The godeep Go fork vs TinyGo |
| [`research/XNUPort.md`](research/XNUPort.md) | What would differ had godeep started as an XNU-to-Go port |
| [`research/GoToolchainAsOS.md`](research/GoToolchainAsOS.md) | Go toolchain, std library and runtime used as OS capabilities: an index, then each idea under done, fits, or conflicts |
| [`research/storage-safety-layers.html`](research/storage-safety-layers.html) | Storage safety layers across OS and runtime stacks |

## Component READMEs & Agent Skills

| Document | What it covers |
|---|---|
| [`apps/gomium/README.md`](../apps/gomium/README.md) | Gomium browser package notes |
| [`apps/sshd/keys/README.md`](../apps/sshd/keys/README.md) | Embedded dev SSH key directory (`make keys`) |
| [`drivers/broadcom/brcmfmac/README.md`](../drivers/broadcom/brcmfmac/README.md) | Broadcom BCM4387 Wi-Fi driver notes |
| [`drivers/broadcom/brcmfmac/fw/README.md`](../drivers/broadcom/brcmfmac/fw/README.md) | Wi-Fi firmware staging directory (`make firmware-wifi`) |
| [`drivers/broadcom/btbcm/fw/README.md`](../drivers/broadcom/btbcm/fw/README.md) | Bluetooth firmware staging directory (`tools/omarchy/btfw.sh`) |
| [`fs/testdata/README.md`](../fs/testdata/README.md) | Filesystem reference test images (`tools/mktestfs.sh`) |
| [`.agents/skills/no-fakes/SKILL.md`](../.agents/skills/no-fakes/SKILL.md) / [`.claude/skills/no-fakes/SKILL.md`](../.claude/skills/no-fakes/SKILL.md) | No-fakes audit and ban procedure |
| [`.claude/skills/look/SKILL.md`](../.claude/skills/look/SKILL.md) | Parallels desktop visual inspection (`tools/pdlook`) |

Removed 2026-12-01 as obsolete (in git history): `GoGpuSupport.md` (QEMU-era display options; see `os/GUI.md`, `os/GUIProgress.md`, `mac/AGX.md`), `ParallelsImitateNative.md` (now `parallels/Parallels.md`), `Using2Computers.md` (the tethered two-machine workflow, dropped), `GUI_ideas.md` (a stub).

# godeep Documentation Index

Start with [`README.md`](../README.md) for the hands-on tutorial, or [`GEMINI.md`](../GEMINI.md) / [`CLAUDE.md`](../CLAUDE.md) for architecture rules, build commands, and platform constraints.

## Guides & References

| Document | Status | What it covers |
|---|---|---|
| [`Parallels.md`](Parallels.md) | Current | Parallels Desktop ARM64 VM setup, `tools/efiboot`, `make parallels`, `make hot`, and clipboard bridge |
| [`ParallelsImitateNative.md`](ParallelsImitateNative.md) | Current | Native-parity boot on Parallels (`make parallels BOOTARGS=godeep.native`; the old `parallelsmax`/`parallelsnative` targets are merged into `make parallels`) |
| [`GUI.md`](GUI.md) | Current | Core Animation (`pkg/ca`), `pkg/compositor`, and Omarchy desktop architecture |
| [`GUI_ideas.md`](GUI_ideas.md) | Active notes | Desktop UI & compositor ideas and next steps |
| [`gofar.md`](gofar.md) | Design & reference | GoFar, the pure-Go web browser: dependencies (top 50 image formats, video, PDF, SQLite3, HTML), unified multi-dialect script engine, and language comparison |
| [`ShellUpgrades.md`](ShellUpgrades.md) | Current | `mvdan.cc/sh/v3` POSIX/Bash shell, POSIX VFS navigation, and outbound `ssh` client |
| [`DevTools.md`](DevTools.md) | Assessment + probe | Delve on godeep (live over Parallels' GDB stub, proven 2026-11-30; `dlv core` post-mortem; in-kernel options), `go test` via `-exec`/kexec, and every `go` command and help topic rated for godeep |
| [`BinBuilds.md`](BinBuilds.md) | Current | The `bin/` layout (one `GOOS-GOARCH` folder per target), `make everywhere64` (godeep-hosted on every 64-bit platform), and the 16 host binaries (godeep-hosted, gofar, and every `tools/` command), what each does, and what it does not build (kernel ELF/Image, efiboot) |
| [`GoToolchain.md`](GoToolchain.md) | Active roadmap | Per-tool dependencies and `goos-godeep-goarch-arm64` modifications needed to run the Go toolchain inside `godeep` |
| [`TinyGoAssessment.md`](TinyGoAssessment.md) | Assessment | Technical comparison of `goos-godeep-goarch-arm64` vs. TinyGo and what features break under TinyGo |
| [`GoDeepQandA.md`](GoDeepQandA.md) | Current | Apple Silicon firmware & RTKit Q&A, hardware vs. software boundaries, cores/scheduling, `GOOS=godeep` migration, and Parallels targets |
| [`DriverModel.md`](DriverModel.md) | Current | Driver rules, `kernel/dma`, `kernel/irq`, `kernel/dev`, `kernel/rtkit`, portable `drivers/*`, and hardware bugs encountered |
| [`TargetMyMac.md`](TargetMyMac.md) | Active roadmap | Apple M1 Pro (`J316sAP` / `t6000`) hardware inventory, Go driver coverage, native boot status, and milestones |
| [`PartitioningMac.md`](PartitioningMac.md) | Current runbook | Carving out a `godeep` boot entry + `GODEEPDATA` partition next to macOS and Omarchy, `make native install`, and early boot/fault diagnostics |
| [`Using2Computers.md`](Using2Computers.md) | Active workflow | Tethered two-machine setup (Windows 11/WSL2 dev host + Mac target via m1n1 proxy/hypervisor) |
| [`SSHServer.md`](SSHServer.md) | Current | `programs/sshd` (`x/crypto/ssh` + SFTP v3), outbound `ssh` client, networking, and 9P |
| [`AGX.md`](AGX.md) & [`GoGpuSupport.md`](GoGpuSupport.md) | Active roadmap | Display, Apple DCP multi-plane scanout, and Apple AGX GPU roadmap |
| [`WiFi.md`](WiFi.md) & [`SMPComparison.md`](SMPComparison.md) | Reference | Broadcom Wi-Fi bring-up notes and SMP runtime comparison |
| [`architecture.md`](architecture.md) | Status + historical | Current phase progress summary at the top, followed by the original Phase-0 bootstrap proposal |
| [`ReUsingGVisor.md`](ReUsingGVisor.md) | Historical design | Analysis of gVisor reuse (`pkg/tcpip` vs. Sentry) and capability equivalents for Linux syscalls |
| [`XNUPort.md`](XNUPort.md) | Assessment | Analysis of what would change if godeep had started as an Apple XNU-to-Go port |

## Logs & Standalone HTML References

| File | Type | Description |
|---|---|---|
| [`TargetMyMacProgress.log`](TargetMyMacProgress.log) | Append-only log | Chronological native Mac bring-up log. **Never edit, rename, or delete** — append only via `tools/progress-log.sh` (enforced by `tools/githooks/pre-commit`) |
| [`godeep_on_apple_m1_pro_targetmymac_md_reference.html`](godeep_on_apple_m1_pro_targetmymac_md_reference.html) | Reference HTML | Interactive visual reference & acronym glossary for `TargetMyMac.md` on M1 Pro |
| [`storage-safety-layers.html`](storage-safety-layers.html) | Reference HTML | Comparison of storage safety layers across OS and runtime stacks |

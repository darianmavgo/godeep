# goos-godeep-goarch-arm64

Upstream Go 1.27.4 fork adding a first-class bare-metal **`GOOS=godeep GOARCH=arm64`**
compiler and runtime target for Apple Silicon (M1/M2/M3/M4 via m1n1, plus ARM64
QEMU `virt` and Parallels Desktop), with **zero dependency on Darwin, macOS, XNU,
Mach-O, `libSystem`, `cgo`, or TamaGo**.

## Highlights

- Pure static **ELF64 AArch64** (`objabi.Hgodeep`), no `GOOSPKG` indirection, no Xen PVH notes.
- Native **48-bit heap address space** (`heapAddrBits = 48`, 64 MiB arenas) supporting both
  low-RAM VMs (`0x4000_0000`) and Apple Silicon 1 TB+ DRAM (`0x100_0000_0000`+).
- Clean **`runtime/godeep`** HAL contract for board entry (`CPUInit`), MMU (`Hwinit0`),
  platform init (`Hwinit1`), monotonic clock (`Nanotime`), console (`Printk`), RNG, and SMP.
- Built-in EL1 synchronous fault to Go `sigpanic` (`runtime.godeepFault`), SMP core wake-ups,
  and lock-free IRQ signal relay (`os/signal.Relay`).
- Direct EL1 ARM64 ISA feature detection (`ID_AA64ISAR0_EL1`, `ID_AA64ISAR1_EL1`, `ID_AA64PFR0_EL1`).

## Build

```sh
cd src && ./make.bash
```

Then build bare-metal `godeep` kernels with:

```sh
GOOS=godeep GOARCH=arm64 ./bin/go build ./cmd/godeep
```

# board/virt constraints

`board/virt` is the arm64 Parallels Desktop board. Read these before changing idle, IRQ, SMP, entry or device code here.

- **Idle must sleep, not spin.** `board/virt/idle.go` arms the virtual timer (`CNTV_TVAL`) for the next deadline and runs `WFI` with interrupts masked in PSTATE. Under HVF, the hypervisor sleeps the vCPU until `CNTV_CVAL` (timer PPI INTID 27 through GICv3). Measured idle cost: about 1.5% of a host core.
- **The RNG starts seeded from the boot-time counter: not secure entropy.** When a `virtio-rng` device is present, `drivers/virtio/rng` mixes 64 bytes of host entropy into the DRBG as soon as it starts (`lsdev rng0`: "seeded crypto/rand"); randomness used before that is predictable. `board/applem1` has no entropy source yet.
- **virtio-mmio must be modern:** godeep only speaks version 2 (`virtio-mmio` modern transport).
- **Device access under HVF must be single 32/64-bit loads/stores** (e.g. `atomic.Load/StoreUint32`). Paired or vector accesses to MMIO can't be decoded by the hypervisor.
- **SMP** (`board/virt/smp.go`): starts every core in the device tree with PSCI `CPU_ON` (EL1 boots only) at `secondaryEntry` (`smp_arm64.s`: the boot core's TTBR0/TCR/MAIR/SCTLR/VBAR, FP on, GIC CPU interface, then WFE until `goos.Task` hands it an M), wakes each core's GIC redistributor, sets `goos.ProcID`/`Task`/`Wake` (a Group 0 SGI) and `GOMAXPROCS` = cores. Interrupts: device SPIs route to the boot core, whose IRQs stay unmasked; `irqTop` acknowledges on that core, masks the line at the distributor, EOIs and records it; the `irq` goroutine dispatches from any core. Secondaries never unmask IRQs; `idle` acknowledges their SGI/timer (`drainLocal`). `gicController.Enable` writes single bits (no read-modify-write of `ISENABLER`, which could re-enable a line `irqTop` just masked). Per-core idle/wake/SGI/timer counters: `lsdev cpus`.
- Memory: Go heap + DMA region mapped as normal memory in `Init`.
- `goos.Idle(until)`: `until == 0` means "no timer", not "due now".
- Entry code (`entry_arm64.s`) must stay position-independent until relocation: Go assembles `MOVD $sym(SB)` as PC-relative (ADRP+ADD), so keep absolute addresses in DATA words. No Go code before the early identity map: with the MMU off, Go's vector loads/stores fault on Device memory.
- `IMAGE_BASE` in each board's `entry_arm64.s` must equal the Makefile's `TEXT_START - 0x1000`.
- **HVF WFI timing:** do not do work between `wfi()` and `write_cntv_ctl(0)` in `board/virt/idle.go`; idle-time accounting runs after the timer deassert.
- **Never WFI on an almost-due deadline (HVF):** a WFI whose virtual timer had already fired (armed for a few ticks) may not be woken by it under HVF. `board/virt/idle.go` returns instead of sleeping below 50 µs (`minWFI`).
- **Power button:** PL061 GPIO line 3 (`0x09030000`) is handled by `drivers/arm/pl061` (wired in `board/virt/drivers.go`) and signals `kernel.Boot`, which kills every process (`Table.Shutdown`, 2 s grace) and calls PSCI off.

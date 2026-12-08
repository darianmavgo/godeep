# Going deeper: getting more out of the Mac's coprocessors than Linux's trace shows

Written 2026-12-07. The question: **if we built a Go-based m1n1, could we capture more than we get today?** Mostly no. The language doesn't matter. What m1n1 can see comes from where it runs (EL2, as a hypervisor), not what it is written in.

## Where our reference comes from today

- m1n1 is not Linux-based. It is a C bootloader that can also act as a hypervisor, driven by Python tools (`proxyclient`) on a second computer over USB-C.
- Our current reference is weaker: **Linux's own driver traffic** on Omarchy, captured by our kit (`docs/mac/UseOmarchy.md`): `testdata/linuxref/20261202-215842-boot/rtkit/*.boot.trace`.
- Those traces hold **mailbox messages only**. For DCP that is enough to see the shape of the protocol:
  - SET_SHMEM, then 127 calls on context 2, 482 callbacks on context 0 and 127 async messages on context 3, each acknowledged
  - Asahi's mailbox layout decodes every one of them (`docs/mac/DCP.md`)
- They hold **no shared-memory contents**: neither the tags nor the payloads of the calls.
- They show only what Asahi's driver already understands.

## Three ways to get more, from cheapest

| | What it captures | Cost | Gets past the current gap? |
|---|---|---|---|
| **1. Kernel probes on Omarchy, now** | The shared-memory contents of every DCP call and callback Linux makes: the tag and payload bytes our trace lacks. This Omarchy kernel (7.2.11) has `CONFIG_KPROBES`, `CONFIG_BPF_EVENTS`, `CONFIG_FTRACE` and `CONFIG_DYNAMIC_DEBUG` | Small: root, plus `bpftrace` (not installed as of 2026-12-07), and a script hooked on appledrm's send and callback functions. No reboot | Yes, for the 13.5 firmware godeep runs. It only shows what Asahi already understands |
| **2. m1n1's hypervisor running macOS** | **Apple's own traffic**: macOS 26.6 driving DCP and AGX with every feature: ProMotion, brightness curves, XDR/HDR, the notch, the colour matrix. m1n1's Python tracers already decode DCP calls by reading shared memory at each mailbox message. This is how Asahi reverse-engineered DCP in the first place | A second computer on USB-C, the workflow dropped on 2026-11-26 (`docs/mac/TargetMyMac.md`). Works today | Yes, and much richer |
| **3. godeep as the hypervisor (a "Go m1n1")** | The same as 2, but **on this one Mac, with no second computer**. The guest (macOS, or Omarchy's Linux) runs under godeep, which traps only the coprocessor mailbox registers, reads the shared memory at each message, and writes the trace to godeep.db on GODEEPDATA | Large (below) | Yes. Its real advantage is the single-Mac loop, and the trace decoders would be the same Go code the DCP driver uses |

## What option 3 would take

godeep enters at EL2 and drops to EL1 (`docs/mac/TargetMyMac.md`, "Why not stay at EL2?"). Hosting a guest means:

- EL2 exception vectors, plus second-stage page tables for the guest's memory, with the coprocessor mailbox pages left unmapped so that each access traps.
- Interrupts and timers handed to the guest. The AIC is not virtualizable hardware, so m1n1 handles it in software, and godeep would have to as well.
- Guest SMP, and booting a macOS kernelcache (m1n1 does this; Linux is easier).
- Selective tracing only. Logging every MMIO access is far too slow; m1n1 traces the mailbox registers and reads shared memory at each message.

That is thousands of lines and many reboots before the first trace, a project comparable to the AGX work.

## Two catches

- **Firmware versions differ.** macOS 26.6 runs DCP firmware 26.x. The boot stub godeep shares with Asahi gives it 13.5 (`apple,firmware-version = <0x0d 0x05 0x00>` in the device tree). Traces of macOS describe a different protocol version from the one godeep will speak.
  - This Omarchy kernel's appledrm also has an `iomfb_v26_6` path (`dyndbg-sites.txt`), so 26.x stubs look possible.
  - If godeep moved to one, macOS traces would apply directly. That is a boot-setup change, made by a person.
- **Captured traffic is only reference data.** Under the no-fakes rule (CLAUDE.md) it can be compared against godeep's live traffic, but never replayed as a stand-in for DCP.

## Recommendation

1. **Kernel probes on Omarchy first.** They get DCP step 2's call payloads (`docs/mac/DCP.md`) within the hour.
   - Needs `sudo pacman -S bpftrace`.
   - Then a script on appledrm's send and callback paths, saved with its capture under `testdata/linuxref/`.
2. **For Apple's own behaviour:** one session of m1n1's hypervisor with a second computer, tracing macOS. Store the traces as reference data next to Linux's.
3. **A godeep hypervisor** is worth it only for repeated single-Mac tracing of macOS. Keep it as a design until 1 and 2 have run out.

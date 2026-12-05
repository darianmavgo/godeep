# Debugging SMP on the Mac

The Mac runs on 1 of 10 cores. The two SMP-at-boot tries on 2026-12-03 went to a black screen, then a watchdog reset into Omarchy. Linux overwrote the RAM boot log and logd never ran, so nothing showed how far they got. These tools exist to close that gap. Built 2026-12-04, **not tested on the Mac yet**.

## What can go wrong, and what shows it

| Failure | Shown by |
|---|---|
| A core never reaches `secondaryEntry`, or dies turning its MMU on | boot log: `smp: core 0x… release at …: entered (MMU off): MMU on: alive…: up / didn't start` (existed already) |
| Bring-up works, but cores that are up and parked upset the machine | `godeep.smp.hold`: cores released and left parked, no Go on them |
| Stop-the-world never finishes (a looping goroutine isn't preempted) | monitor: `smp: HANG stop-the-world not done after 2000ms: still waiting for N of M Ps`, then one line per P still running: core, M, goroutine and its function, whether it was asked to yield |
| A goroutine holds its core with no scheduling point (timeslice preemption fails) | monitor: `smp: HANG no scheduling point for …`, with when Retake last ran and how many preemptions it asked for |
| Lost wake-up (`godeep.Wake`): work queued, Ps idle, nobody looks | monitor: `smp: HANG N runnable goroutines waited …ms with K idle Ps and no spinning M` |
| A core whose M sleeps but whose idle loop stopped (stuck outside Go, no WFE events) | monitor: `smp: HANG core C: its M… sleeps, but the core left its idle loop …ms ago` |
| Slow but not hung: scheduling latency, how long stopping the world takes | `selftest TestSMPStress`, `lsdev smp` (`runtime/metrics`: `/sched/latencies`, `/sched/pauses/stopping/gc`) |

## The pieces

- **Hang monitor** (`board/applem1/smpwatch.go` for the logic, host-tested; `smpwatch_godeep.go` for the glue). Every pass through a core's idle loop records a heartbeat. About every 250 ms, one idle core takes a lock-free scheduler snapshot (`runtime/godeep.SchedSnapshot`, new in the runtime fork) and checks it. It needs no interrupt, no goroutine, no lock and no allocation, and it never stores a pointer: an idle core has no P, so it can't run a write barrier (checked in the disassembly). It works as long as one core idles. A stop-the-world in progress waits on an idle core, so it covers that case too. Reports go to:
  - the **SMP log**, its own 4 KB in pstore (`SMPLOG_CUR`), written straight to memory. The next boot prints it as "previous boot's SMP monitor reports" (dmesg, `godeep/log.txt`);
  - the **framebuffer**, as a red panel at the top right, drawn directly because the console takes locks;
  - the **kernel log**, through the `smp` device, while goroutines still run.
- **`lsdev smp`**: each core's state (its goroutine, or idle, or how far bring-up got), Retake and preemption counts, and the runtime's scheduler latencies and stop-the-world times.
- **`selftest TestSMPStress`** (any board, `apps/sh/smpstress.go`): ping-pong across cores, then GC while all cores but one run call-free loops (back-edge preemption), timer lateness meanwhile, and wake-up latency with every core busy. Its numbers are printed under PASS, so they reach `log.txt`. Host reference (10 cores): GC ≤ 11 ms with 9 cores looping, a woken goroutine waits about 19 ms with every core busy.
- **`make check-native`** gains `TestNativeSMP`: each core's bring-up steps, and every `smp: HANG` with the lines under it fails the test.
- **Runtime environment from bootargs**: `NAME=VALUE` words become the runtime's environment (`godeep.Env`). So `GODEBUG=gctrace=1` (one line per GC, which shows whether stop-the-world completes) and `GOTRACEBACK=system` work as on any OS.

## Boot arguments (`make native BOOTARGS='…'`)

| Argument | Effect |
|---|---|
| `godeep.smpdebug` | the monitor runs from boot, a per-core status panel is redrawn every 250 ms, and the **watchdog stays off**, so a hang stays on screen for a photo |
| `godeep.nowdt` | watchdog off, nothing else |
| `godeep.smp.hold` | release the cores and park them (step "alive, waiting for an M"), GOMAXPROCS stays 1. `enable smp` then hands them Ms |
| `godeep.smp` / `godeep.smp=N` | start every core / N cores in all |
| `GODEBUG=gctrace=1` | the runtime prints each GC cycle |

## Order of tries (one per boot)

1. `godeep.smpdebug godeep.smp.hold GODEBUG=gctrace=1`: are cores released and parked stable? Wait a minute and run `lsdev smp`. If this hangs, the cause is in bring-up or parking (assembly, caches, m1n1's spin table), not in the scheduler.
2. On that same boot, `enable smp`: the parked cores get Ms. Watch the panel. A HANG names the core and the goroutine.
3. `godeep.smpdebug godeep.smp=2`: SMP at boot with a single secondary core.
4. `godeep.smpdebug godeep.smp`: every core at boot. Then `selftest SMP`.

To keep reports across a reset without a photo, make godeep the default boot (`make native DEFAULT=godeep`). The watchdog reset then comes back to godeep, which logs the previous boot's SMP log and boot log to `GODEEPDATA`. It is still unverified whether iBoot keeps that RAM across a reset.

## Without the Mac: `godeep.macsched` on Parallels

`make parallels BOOTARGS=godeep.macsched` schedules the way the Mac does: no timer-tick preemption and no preemption IPI. Idle cores run `godeep.Retake` at least once a millisecond, and `preemptibleloops` does the rest. That exercises the runtime half of Mac SMP (Retake, back-edge preemption, wake-ups) on 8 cores with ssh and logs, then `selftest SMP`. It doesn't exercise the Mac-only parts (spin-table release, WFE idle). Built, not yet booted.

## `probe smp` (`godeep.smpprobe`): the hand-off, one checkpoint at a time

The first probe boot (2026-12-04 20:32) reset the Mac at once on releasing core 0x1. Its last saved line was the one before the release, so it said nothing about how far that core got. The probe now has six stages, and each line is saved to `godeep/log.txt` before the next step runs:

1. **Spin table**: core 0x1's m1n1 `struct spin_table` around its `cpu-release-addr` (`mpidr` at -0x10, `flag` at -0x8, `target`). It stops if the entry isn't that core's or isn't parked.
2. **Hand-off test**: core 0x1 is released to `smpStubEntry`, which records how m1n1 handed it over (MPIDR, EL, SCTLR_EL2 with its MMU and cache bits, HCR_EL2 with E2H and TGE, SP, LR) and *returns* to m1n1. m1n1 then stores the stub's return value 0x60d in `retval`, clears `target` and parks the core again. If the Mac resets here, the cause is the release itself (m1n1's side, the store or the SEV), not anything godeep does on that core.
3. **Gated release**: core 0x1 then runs the real `secondaryEntry` and stops at each checkpoint until the boot core has saved it: 1 entered, 2 EL2 set up (ERET next), 3 at EL1, 4 slot found, 5 registers loaded (MMU on next), 6 MMU on. The other cores are released ungated, as before.
4.–6. Parked for 3 s, then GOMAXPROCS 2..n with a GC each, then two GCs on every core (as before).

How it works: `smpPre` is the secondary's cache line (it writes, the boot core cleans and invalidates it before each read), and `smpGate` is the boot core's (it writes, then cleans it to memory). They are on separate lines, so neither side's write-back can overwrite the other. The helpers in `smp_arm64.s` use only R10–R14, so the stub can return into m1n1's C code.

Run: `make native BOOTARGS=godeep.smpprobe REBOOT=1`, then back in Omarchy `grep 'probe smp' /mnt/godeepdata/godeep/log.txt`. The last line names the step that killed the machine.

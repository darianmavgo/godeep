//go:build godeep && arm64 && applem1

package applem1

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

	"godeep/kernel/pgtable"
)

// godeep.smpprobe: the boot runs only SMPProbeAutorun, which ends in a
// reboot, so after `make native BOOTARGS=godeep.smpprobe REBOOT=1` the Mac
// comes back to Omarchy (the default boot) by itself, reset or not, and
// godeep/log.txt on GODEEPDATA holds the "probe smp:" lines.
const smpProbeArg = "godeep.smpprobe"

var SMPProbeAutorun = [][]string{{ // one chain: each step needs the one before
	"sleep 5", // drivers settle (the display, the SSD) before any core moves
	"probe smp",
	"lsdev idle smp",
	"selftest SMP",
	"reboot",
}}

// Probe turns SMP on one step at a time (`probe smp`, dev.Prober). Turning
// it on all at once (`enable smp`) blacks the screen and the Mac reboots
// ~3 s later: a hardware reset, not the 30 s watchdog and not godeep's
// fatal-error path (that powers off). The RAM boot log doesn't survive
// Omarchy, so step saves each line to godeep/log.txt before the step runs:
//
//  0. memory reads, one per saved line: a control word of the DTB (also
//     below godeep's RAM, read at every boot), then each spin table word
//     with a byte load, a plain 64-bit load and LDAR. The 12-04 21:03 and
//     21:04 boots reset before stage 1's line, which only read the table,
//     so this says whether the address or the instruction kills the Mac
//     (probeMemory);
//  1. the first core's m1n1 spin table entry, then a hand-off test: it is
//     released to a stub that records how it arrived (EL, MMU, stack) and
//     returns to m1n1 (probeHandoff);
//  1. release each core alone, the first one gated: it stops at each of
//     secondaryEntry's checkpoints until that one is saved (smpGateWalk);
//     as godeep.smp.hold, each parks and runs no Go; one line before and
//     one after with the last bring-up step seen;
//  2. wait with every core parked;
//  3. GOMAXPROCS 2, 3, … one at a time, each followed by a GC (its
//     workers start an M on every P, and its stop-the-world reaches every
//     core), then wait for the new core to run Go;
//  4. two more GCs with every core in use.
//
// The last line saved before a reset names the step and the core.
func (smpFeature) Probe(ctx context.Context, step func(string) error) error {
	if bootRoot == nil {
		return errors.New("no device tree")
	}
	if smpStarted.Load() {
		return errors.New("the cores were already started this boot: reboot first")
	}
	cpus, others := spinTable(bootRoot)
	self := affinity(read_mpidr())
	var first *spinCPU
	for i := range cpus {
		if cpus[i].aff != self && cpus[i].release != 0 {
			first = &cpus[i]
			break
		}
	}
	if first == nil {
		return fmt.Errorf("no other core with a release address (%d with a spin table, %d without)", len(cpus), others)
	}
	if err := probeMemory(first.release, step); err != nil {
		return err
	}
	if err := probeHandoff(ctx, *first, step); err != nil {
		return err
	}
	if w := readPre(); w[preStep] != smpStubDone {
		return errors.New("hand-off failed: not releasing any core into godeep")
	}
	if err := step(fmt.Sprintf("3/6 release: %d cores with a spin table, %d without; boot core %#x (%s); core %#x steps through secondaryEntry one checkpoint at a time",
		len(cpus), others, self, coreKind(self), first.aff)); err != nil {
		return err
	}
	var stepErr error
	smpHold = true
	smpGateNext.Store(true)
	startSMP(bootRoot, 0, func(msg string) {
		if stepErr == nil {
			stepErr = step(msg)
		}
	})
	if stepErr != nil {
		return stepErr
	}
	if !smpHeld.Load() {
		return fmt.Errorf("no other core started: %s", SMPInfo())
	}
	if err := step(fmt.Sprintf("4/6 parked: %s; waiting 3 s", SMPInfo())); err != nil {
		return err
	}
	if err := sleepCtx(ctx, 3*time.Second); err != nil {
		return err
	}
	smpHeld.Store(false)
	smpHooks()
	if err := step("5/6 Ms: parked cores stayed quiet 3 s; runtime hooks set (ProcID, Task, Wake), hang monitor on"); err != nil {
		return err
	}
	for k := 2; k <= int(smpAliveN); k++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := step(fmt.Sprintf("GOMAXPROCS %d: setting it", k)); err != nil {
			return err
		}
		blog(fmt.Sprintf("smp probe: GOMAXPROCS %d\n", k))
		runtime.GOMAXPROCS(k)
		if err := step(fmt.Sprintf("GOMAXPROCS %d: set; running a GC across %d cores", k, k)); err != nil {
			return err
		}
		runtime.GC()
		deadline := time.Now().Add(time.Second)
		for runningGo() < k-1 && time.Now().Before(deadline) {
			if err := sleepCtx(ctx, 10*time.Millisecond); err != nil {
				return err
			}
		}
		msg := fmt.Sprintf("GOMAXPROCS %d: GC done; %d other cores run Go", k, runningGo())
		if st := smpSteps(); st != "" {
			msg += "; not yet: " + st
		}
		if err := step(msg); err != nil {
			return err
		}
	}
	if err := step(fmt.Sprintf("6/6 all %d cores: two more GCs", smpAliveN)); err != nil {
		return err
	}
	runtime.GC()
	runtime.GC()
	info := fmt.Sprintf("%d of %d cores", smpAliveN, smpTotal)
	if len(smpFailed) > 0 {
		info += fmt.Sprintf(" (%v)", smpFailed)
	}
	setSMPInfo(info)
	blog("smp: " + info + " (probe smp)\n")
	close(smpUp)
	return nil
}

// runningGo counts the secondary cores that have run Go (step 5).
func runningGo() int {
	n := 0
	for i := 1; i < int(atomic.LoadUint32(&smpN)) && i < maxCPUs; i++ {
		if smpDead&(1<<i) == 0 && atomic.LoadUint32(&smpStep[i]) >= 5 {
			n++
		}
	}
	return n
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// The hand-off probe (stages 1-2 of Probe) and gated bring-up (stage 3).
// smpPre is written only by secondaries (with their MMU off: straight to
// memory) and only read by the boot core, which cleans and invalidates it
// before each read; smpGate only by the boot core, which cleans it to
// memory after each write. Each uses its one whole cache line (smpLine),
// so no other variable's write-back can overwrite it.
var (
	smpPre      [16]uint64
	smpGate     [16]uint64 // line word 0: highest checkpoint passed; 1: gating on
	smpGateNext atomic.Bool
)

func smpLine(a *[16]uint64) *[8]uint64 {
	off := (64 - uintptr(unsafe.Pointer(a))%64) % 64
	return (*[8]uint64)(unsafe.Add(unsafe.Pointer(a), off))
}

func lineAddr(l *[8]uint64) uint64 { return uint64(uintptr(unsafe.Pointer(l))) }

// readPre returns the secondary's line as it is in memory.
func readPre() [8]uint64 {
	l := smpLine(&smpPre)
	dcache_civac(lineAddr(l))
	var w [8]uint64
	for i := range w {
		w[i] = atomic.LoadUint64(&l[i])
	}
	return w
}

// clearPre zeroes the secondary's line in memory. Only while no secondary
// can write it (none released, or the released one parked back in m1n1).
func clearPre() {
	l := smpLine(&smpPre)
	for i := range l {
		atomic.StoreUint64(&l[i], 0)
	}
	dcache_civac(lineAddr(l))
}

func setGate(pass, on uint64) {
	l := smpLine(&smpGate)
	atomic.StoreUint64(&l[0], pass)
	atomic.StoreUint64(&l[1], on)
	dcache_clean(lineAddr(l), 64)
}

// smpGateArm runs just before the gated core's release.
func smpGateArm() {
	clearPre()
	setGate(0, 1)
}

// smpGateWalk steps the released core through secondaryEntry's checkpoints
// 1-6: each is reported (probe smp saves it to disk) before the core may
// go on. A checkpoint not reached within 2 s ends the walk; the gate is
// then opened so the rest of startSMP sees the core as before.
func smpGateWalk(aff uint64, report func(string)) {
	defer setGate(^uint64(0), 0)
	for k := uint64(1); k <= 6; k++ {
		var w [8]uint64
		for deadline := time.Now().Add(2 * time.Second); ; {
			if w = readPre(); w[preStep] >= k {
				break
			}
			if time.Now().After(deadline) {
				report(fmt.Sprintf("core %#x: checkpoint %d (%s) not reached in 2 s; last: %d (%s)",
					aff, k, smpCheckpointName(k), w[preStep], smpCheckpointName(w[preStep])))
				return
			}
			runtime.Gosched()
		}
		msg := fmt.Sprintf("core %#x: checkpoint %d: %s", aff, k, smpCheckpointName(k))
		if k == 1 {
			msg += " (" + smpDescribeEntry(w) + ")"
		}
		if k < 6 {
			msg += "; letting it go on"
		}
		report(msg)
		setGate(k, 1)
	}
}

// probeMemory is stage 0: every read gets its own saved line before it is
// made, so the last line names the read that reset the Mac.
func probeMemory(release uint64, step func(string) error) error {
	ramStart, _ := runtime.MemRegion()
	where := func(a uint64) string {
		pa, attr, lvl, ok := pgtable.Walk(&pm, ptRoot, a)
		if !ok {
			return fmt.Sprintf("%#x: NOT MAPPED (level %d)", a, lvl)
		}
		below := ""
		if a < ramStart {
			below = ", below godeep's RAM"
		}
		return fmt.Sprintf("%#x: maps to %#x, %s, level %d%s", a, pa, attrName(attr), lvl, below)
	}
	read := func(what string, a uint64, load func(uint64) uint64) error {
		if err := step(fmt.Sprintf("0/6 %s: reading %s", what, where(a))); err != nil {
			return err
		}
		v := load(a)
		return step(fmt.Sprintf("0/6 %s: read %#x", what, v))
	}
	byteLoad := func(a uint64) uint64 { return uint64(*(*byte)(unsafe.Pointer(uintptr(a)))) }
	plainLoad := func(a uint64) uint64 { return *(*uint64)(unsafe.Pointer(uintptr(a))) }
	ldar := func(a uint64) uint64 { return atomic.LoadUint64((*uint64)(unsafe.Pointer(uintptr(a)))) }
	if bootFDT != 0 {
		if err := read("control: DTB byte", bootFDT, byteLoad); err != nil {
			return err
		}
		if err := read("control: DTB LDR", bootFDT, plainLoad); err != nil {
			return err
		}
		if err := read("control: DTB LDAR", bootFDT, ldar); err != nil {
			return err
		}
	}
	mpidr := uint64(int64(release) + spinMPIDR)
	if err := read("spin table mpidr byte", mpidr, byteLoad); err != nil {
		return err
	}
	if err := read("spin table mpidr LDR", mpidr, plainLoad); err != nil {
		return err
	}
	if err := read("spin table mpidr LDAR", mpidr, ldar); err != nil {
		return err
	}
	for _, w := range []struct {
		name string
		off  int64
	}{{"flag", spinFlag}, {"target", 0}, {"retval", spinRetval}} {
		if err := read("spin table "+w.name+" LDR", uint64(int64(release)+w.off), plainLoad); err != nil {
			return err
		}
	}
	return nil
}

func attrName(a pgtable.Attr) string {
	switch a {
	case pgtable.Device:
		return "Device"
	case pgtable.NormalNC:
		return "Normal-NC"
	case pgtable.Normal:
		return "Normal"
	case pgtable.NormalExec:
		return "Normal exec"
	}
	return fmt.Sprintf("attr %d", a)
}

// spinEntry reads a core's m1n1 spin table entry around its release address.
func spinEntry(release uint64) (mpidr, flag, target, retval uint64) {
	at := func(off int64) uint64 {
		return atomic.LoadUint64((*uint64)(unsafe.Pointer(uintptr(int64(release) + off))))
	}
	return at(spinMPIDR), at(spinFlag), at(0), at(spinRetval)
}

// probeHandoff is stages 1-2 for the first core to release: check its spin
// table entry, then release it to smpStubEntry, which records how it was
// handed over and returns to m1n1. An error stops the probe before the
// real release.
func probeHandoff(ctx context.Context, c spinCPU, step func(string) error) error {
	mpidr, flag, target, _ := spinEntry(c.release)
	if err := step(fmt.Sprintf("1/6 spin table of core %#x (%s) at %#x: mpidr %#x, flag %d, target %#x",
		c.aff, coreKind(c.aff), c.release-0x10, mpidr, flag, target)); err != nil {
		return err
	}
	if mpidr != c.aff&0xffffff || target != 0 {
		return fmt.Errorf("spin table entry isn't core %#x's, parked: want mpidr %#x and target 0", c.aff, c.aff&0xffffff)
	}
	if err := step(fmt.Sprintf("2/6 hand-off test: releasing core %#x to a stub (%#x) that records how it arrived and returns to m1n1",
		c.aff, smpStubEntryAddr())); err != nil {
		return err
	}
	clearPre()
	setGate(0, 0)
	atomic.StoreUint64((*uint64)(unsafe.Pointer(uintptr(c.release))), smpStubEntryAddr())
	dcache_civac(c.release)
	sev()
	var w [8]uint64
	var tgt, ret uint64
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		w = readPre()
		_, _, tgt, ret = spinEntry(c.release)
		if w[preStep] == smpStubDone && tgt == 0 {
			break
		}
		if err := sleepCtx(ctx, time.Millisecond); err != nil {
			return err
		}
	}
	_, flag2, _, _ := spinEntry(c.release)
	if w[preStep] != smpStubDone {
		return step(fmt.Sprintf("2/6 core %#x: the stub never ran (checkpoint %d, target now %#x, flag %d -> %d): m1n1 didn't take the release",
			c.aff, w[preStep], tgt, flag, flag2)) // the caller stops: nothing to bring up
	}
	msg := fmt.Sprintf("2/6 core %#x: stub ran: %s; ", c.aff, smpDescribeEntry(w))
	if tgt == 0 && ret == smpStubRet {
		msg += fmt.Sprintf("returned to m1n1 (retval %#x, flag %d -> %d), parked again", ret, flag, flag2)
	} else {
		msg += fmt.Sprintf("didn't return to m1n1 within 1 s (target %#x, retval %#x, flag %d -> %d)", tgt, ret, flag, flag2)
	}
	return step(msg)
}

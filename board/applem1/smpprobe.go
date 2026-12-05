//go:build godeep && arm64 && applem1

package applem1

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync/atomic"
	"time"
)

// godeep.smpprobe: the boot runs only SMPProbeAutorun, which ends in a
// reboot, so after `make native BOOTARGS=godeep.smpprobe REBOOT=1` the Mac
// comes back to Omarchy (the default boot) by itself, reset or not, and
// godeep/log.txt on GODEEPDATA holds the "probe smp:" lines.
const smpProbeArg = "godeep.smpprobe"

var SMPProbeAutorun = []string{
	"sleep 5", // drivers settle (the display, the SSD) before any core moves
	"probe smp",
	"lsdev idle smp",
	"selftest SMP",
	"reboot",
}

// Probe turns SMP on one step at a time (`probe smp`, dev.Prober). Turning
// it on all at once (`enable smp`) blacks the screen and the Mac reboots
// ~3 s later: a hardware reset, not the 30 s watchdog and not godeep's
// fatal-error path (that powers off). The RAM boot log doesn't survive
// Omarchy, so step saves each line to godeep/log.txt before the step runs:
//
//  1. release each core alone (as godeep.smp.hold: it parks, runs no Go),
//     one line before and one after with the last bring-up step seen;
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
	if err := step(fmt.Sprintf("1/4 release: %d cores with a spin table, %d without; boot core %#x (%s)",
		len(cpus), others, self, coreKind(self))); err != nil {
		return err
	}
	var stepErr error
	smpHold = true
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
	if err := step(fmt.Sprintf("2/4 parked: %s; waiting 3 s", SMPInfo())); err != nil {
		return err
	}
	if err := sleepCtx(ctx, 3*time.Second); err != nil {
		return err
	}
	smpHeld.Store(false)
	smpHooks()
	if err := step("3/4 Ms: parked cores stayed quiet 3 s; runtime hooks set (ProcID, Task, Wake), hang monitor on"); err != nil {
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
	if err := step(fmt.Sprintf("4/4 all %d cores: two more GCs", smpAliveN)); err != nil {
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

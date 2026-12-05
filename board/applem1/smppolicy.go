package applem1

import (
	"strconv"
	"strings"

	"godeep/kernel/fdt"
)

// Boot log markers for SMP's crash-loop guard (smp.go): "releasing" before
// the first secondary core is released, "stable" once the cores have run
// for a while and survived stop-the-world garbage collections.
const (
	smpMarkReleasing = "smp: releasing"
	smpMarkStable    = "smp: stable"
)

// smpPolicy decides at boot whether to start the other cores and how many
// to run in all (0: every core). Host-tested: a boot that hangs in SMP
// must leave the next boot on one core, saying why.
//
//   - godeep.nosmp: stay on one core.
//   - godeep.smp: start them, even after a failed boot.
//   - godeep.smp.hold: start them but run no Go there (smp.go), so
//     bring-up and scheduling can be told apart; with godeep.smp=N too,
//     N cores in all.
//   - godeep.smp=N: start them, at most N cores in all (the boot core
//     included), even after a failed boot.
//   - otherwise stay on one core: SMP at boot black-screened and reset
//     the Mac twice on 2026-12-03, and the guard below can't catch it in
//     the Omarchy loop (Linux overwrites the RAM boot log). If the
//     previous boot's log shows SMP released cores and never got to
//     stable, say so.
func smpPolicy(bootargs, prevLog string) (start bool, limit int, why string) {
	if fdt.HasArg(bootargs, "godeep.nosmp") {
		return false, 0, "godeep.nosmp"
	}
	if v := fdt.ArgValue(bootargs, "godeep.smp"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return false, 0, "bad godeep.smp=" + v
		}
		return n > 1, n, ""
	}
	if fdt.HasArg(bootargs, "godeep.smp") || fdt.HasArg(bootargs, "godeep.smp.hold") {
		return true, 0, ""
	}
	if strings.Contains(prevLog, smpMarkReleasing) && !strings.Contains(prevLog, smpMarkStable) {
		why = "the previous boot died in SMP"
		if l := lastSMPLine(prevLog); l != "" {
			why += " (last: " + l + ")"
		}
		return false, 0, why + "; godeep.smp forces it"
	}
	return false, 0, "off by default until bring-up works on the Mac; godeep.smp at boot"
}

// lastSMPLine is the last "smp: " line of a boot log.
func lastSMPLine(log string) string {
	last := ""
	for _, l := range strings.Split(log, "\n") {
		if i := strings.Index(l, "smp: "); i >= 0 {
			last = strings.TrimSpace(l[i:])
		}
	}
	return last
}

// smpStepName says how far a secondary core got (smpStep in smp.go).
func smpStepName(step uint32) string {
	switch step {
	case 0:
		return "not entered"
	case 1:
		return "entered (MMU off)"
	case 2:
		return "MMU on"
	case 3:
		return "alive, waiting for an M"
	case 4:
		return "got an M"
	case 5:
		return "running Go"
	}
	return "step " + strconv.Itoa(int(step))
}

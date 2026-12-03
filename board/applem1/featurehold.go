package applem1

import "godeep/kernel/fdt"

// featureHeld reports whether a deferred Mac driver stays off at boot.
// godeep.noNAME always keeps it off. A feature on by default (as Linux
// loads it) starts unless that says otherwise; the others are opt-in via
// onBoot (e.g. "godeep.agx"). Host-tested: a crash in agx must not be the
// make-native default.
func featureHeld(bootargs, name, onBoot string, defaultOn bool) bool {
	if fdt.HasArg(bootargs, "godeep.no"+name) {
		return true
	}
	return !defaultOn && !fdt.HasArg(bootargs, onBoot)
}

// featureHeldSafe is featureHeld for a feature safe mode needs (pcie, for
// Wi-Fi): godeep.safe turns it on like its onBoot word does.
// Safe mode starts only what it needs: defaults don't apply there.
func featureHeldSafe(bootargs, name, onBoot string, safe, defaultOn bool) bool {
	safeMode := fdt.HasArg(bootargs, safeArg)
	if safe && safeMode && !fdt.HasArg(bootargs, "godeep.no"+name) {
		return false
	}
	return featureHeld(bootargs, name, onBoot, defaultOn && !safeMode)
}

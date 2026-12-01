package applem1

import "godeep/kernel/fdt"

// featureHeld reports whether a deferred Mac driver stays off at boot.
// Opt-in via onBoot (e.g. "godeep.agx"); godeep.noNAME always keeps it off.
// Host-tested: a crash in agx must not be the make-native default.
func featureHeld(bootargs, name, onBoot string) bool {
	if fdt.HasArg(bootargs, "godeep.no"+name) {
		return true
	}
	return !fdt.HasArg(bootargs, onBoot)
}

package applem1

import (
	"strings"

	"godeep/kernel/fdt"
)

// panelCrash is how the panel's firmware ends in about 5% of starts, when
// the PMP takes the memory's speed over (docs/Progress.md: "panel firmware
// comes back after a crash"). Nothing but a restart of the machine is known
// to bring it back: until then the screen stays in iBoot's mode.
const panelCrash = "mprintf_pcc2d_ltm.c:370 isr_inbox0_not_empty()"

func isPanelCrash(message string) bool { return strings.Contains(message, panelCrash) }

// selfRestartOff says why this start isn't one to restart by itself.
func selfRestartOff(bootargs string) string {
	for _, a := range []string{"godeep.noselfrestart", "godeep.safe", "godeep.selftest", "godeep.nodcp"} {
		if fdt.HasArg(bootargs, a) {
			return "the boot arguments have " + a
		}
	}
	if fdt.ArgValue(bootargs, "godeep.hwtest") != "" {
		return "this is an unattended test"
	}
	return ""
}

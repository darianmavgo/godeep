package applem1

import (
	"strings"

	"godeep/kernel/fdt"
)

// Boot log markers for the interrupt exceptions' crash guard (irq.go):
// "on" just before the first core unmasks IRQ and FIQ, "stable" once every
// running core has had them on for irqStableAfter.
const (
	irqMarkOn     = "aic: exceptions on"
	irqMarkStable = "aic: stable"
)

// irqPolicy decides at boot whether interrupts may become exceptions.
// Polling always works, so a boot that died after switching leaves the next
// one polling.
//
//   - godeep.aicpoll: poll the AIC, idle in WFE.
//   - godeep.aicirq: exceptions, even after a failed boot.
//   - otherwise exceptions, unless the previous boot turned them on and
//     never reached stable.
func irqPolicy(bootargs, prevLog string) (exceptions bool, why string) {
	if fdt.HasArg(bootargs, "godeep.aicpoll") {
		return false, "godeep.aicpoll"
	}
	if fdt.HasArg(bootargs, "godeep.aicirq") {
		return true, ""
	}
	if strings.Contains(prevLog, irqMarkOn) && !strings.Contains(prevLog, irqMarkStable) {
		return false, "the previous boot died with interrupt exceptions on; godeep.aicirq forces them"
	}
	return true, ""
}

// ipiTarget is the value for Apple's IPI request registers that interrupts
// the core with affinity to, and whether the cluster-local register reaches
// it from the core with affinity from (Linux: aic_ipi_send_fast).
//
//go:nosplit
func ipiTarget(from, to uint64) (v uint64, local bool) {
	cpu, cluster := to&0xff, to>>8&0xff
	if from>>8&0xff == cluster {
		return cpu, true
	}
	return cpu | cluster<<16, false
}

package applem1

import (
	"strings"

	"godeep/kernel/dev"
)

// onlyArg (godeep.only=pmp,smc,nvme) starts just the drivers whose device
// has one of the words in its name or compatible, and the watchdog: to find
// the driver behind something by leaving the others out. Devices without a
// driver stay listed.
const onlyArg = "godeep.only"

// onlySplit divides the device list into what words keep and what they
// leave off, keeping the order.
func onlySplit(nodes []dev.Node, words []string) (keep, off []dev.Node) {
	for _, n := range nodes {
		if !dev.HasDriver(n.Compatible) || onlyMatch(n, words) {
			keep = append(keep, n)
		} else {
			off = append(off, n)
		}
	}
	return keep, off
}

func onlyMatch(n dev.Node, words []string) bool {
	if strings.HasSuffix(n.Compatible, "-wdt") || strings.HasPrefix(n.Name, "watchdog") {
		return true
	}
	for _, w := range words {
		if w != "" && (strings.Contains(n.Name, w) || strings.Contains(n.Compatible, w)) {
			return true
		}
	}
	return false
}

//go:build godeep && arm64 && applem1

package applem1

import (
	"fmt"

	"godeep/board/bootpolicy"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
)

// minimalBoot is set when /chosen/bootargs contains godeep.minimal:
// only USB-net + sshd essentials stay in the device list.
var minimalBoot bool

// applyMinimal drops every device that is not needed for native network
// and sshd. Dynamic devices dwc3 adds later (usbnet, gadget, usbdisk)
// are unaffected: they are published after Start.
func applyMinimal(nodes []dev.Node) []dev.Node {
	out := nodes[:0]
	dropped := 0
	for _, n := range nodes {
		if bootpolicy.AppleM1NetSSH(n.Compatible) {
			out = append(out, n)
			continue
		}
		dropped++
	}
	if dropped > 0 {
		blog(fmt.Sprintf("minimal: dropped %d devices (USB-net + sshd set)\n", dropped))
	}
	return out
}

// isMinimal reports whether word godeep.minimal is in the bootargs.
func isMinimal(root *fdt.Node) bool {
	return root != nil && bootArg(root, "godeep.minimal")
}

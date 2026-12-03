//go:build !linux && !godeep

package hosted

import "godeep/kernel/dev"

// hciDevices: only Linux has an HCI user channel for godeep to drive the
// host's controller through.
func hciDevices() []dev.Node { return nil }

//go:build !linux && !godeep

package hosted

import "godeep/apps/sh"

// hostBluetooth: only Linux (BlueZ) is read for bonds.
func hostBluetooth() sh.HostBluetooth { return nil }

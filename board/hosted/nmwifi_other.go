//go:build !linux && !godeep

package hosted

import "godeep/apps/sh"

// hostWiFi: only Linux (NetworkManager) is read for saved networks.
func hostWiFi() sh.HostWiFi { return nil }

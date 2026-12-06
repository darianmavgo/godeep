//go:build !godeep && !linux && !darwin && !windows

package focus

import "context"

func hostsPath() string { return "/etc/hosts" }

func flushDNS(context.Context) string { return "" }

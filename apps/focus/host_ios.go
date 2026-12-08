//go:build !godeep && ios

package focus

import "context"

func hostsPath() string { return "" }

func flushDNS(context.Context) string { return "" }

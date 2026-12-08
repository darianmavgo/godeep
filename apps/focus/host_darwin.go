//go:build !godeep && darwin && !ios

package focus

import (
	"context"
	"os/exec"
)

func hostsPath() string { return "/etc/hosts" }

func flushDNS(ctx context.Context) string {
	var ok bool
	if path, err := exec.LookPath("dscacheutil"); err == nil {
		if exec.CommandContext(ctx, path, "-flushcache").Run() == nil {
			ok = true
		}
	}
	if path, err := exec.LookPath("killall"); err == nil {
		exec.CommandContext(ctx, path, "-HUP", "mDNSResponder").Run()
	}
	if ok {
		return "; dns cache flushed"
	}
	return ""
}

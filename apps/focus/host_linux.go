//go:build !godeep && linux

package focus

import (
	"context"
	"os/exec"
)

func hostsPath() string { return "/etc/hosts" }

func flushDNS(ctx context.Context) string {
	for _, argv := range [][]string{
		{"resolvectl", "flush-caches"},
		{"systemd-resolve", "--flush-caches"},
		{"nscd", "-i", "hosts"},
	} {
		path, err := exec.LookPath(argv[0])
		if err != nil {
			continue
		}
		out, err := exec.CommandContext(ctx, path, argv[1:]...).CombinedOutput()
		if err != nil {
			continue
		}
		_ = out
		return "; dns cache flushed (" + argv[0] + ")"
	}
	return ""
}

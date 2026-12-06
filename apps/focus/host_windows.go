//go:build !godeep && windows

package focus

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
)

func hostsPath() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, "System32", "drivers", "etc", "hosts")
}

func flushDNS(ctx context.Context) string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	ipconfig := filepath.Join(root, "System32", "ipconfig.exe")
	if exec.CommandContext(ctx, ipconfig, "/flushdns").Run() != nil {
		return ""
	}
	return "; dns cache flushed"
}

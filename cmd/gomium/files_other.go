//go:build !windows

package gomium

import "os/exec"

func explorer(path string) *exec.Cmd { return exec.Command("explorer.exe", path) }

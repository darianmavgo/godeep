package gomium

import (
	"os/exec"
	"syscall"
)

// explorer reads its command line in a way of its own: only the path is in
// quotation marks, which no name of a file can have.
func explorer(path string) *exec.Cmd {
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	return cmd
}

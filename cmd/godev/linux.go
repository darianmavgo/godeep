package godev

import (
	"fmt"
	"os/exec"
	"runtime"
)

// The Omarchy (Linux) counterpart of winapp: godeep --tray, the daemon with
// its tray icon and control socket, plus godeep-ui, the Qt Quick window in
// linux-app/. docs/linux/TargetOmarchy.md.
func init() {
	add("linuxapp", "Omarchy 2-binary build: linux-app/build/godeep (Go tray daemon) + godeep-ui (Qt Quick native UI)", func(r *Run, _ []string) error {
		if runtime.GOOS != "linux" {
			return fmt.Errorf("linuxapp builds the Qt app and needs a Linux host (current GOOS=%s)", runtime.GOOS)
		}
		if _, err := exec.LookPath("qmake6"); err != nil {
			return fmt.Errorf("qmake6 not found: omarchy-pkg-add base-devel qt6-base qt6-declarative qt6-wayland")
		}
		return r.Cmd(nil, r.Path("linux-app/bin/build"))
	})
	add("linuxapp-test", "Qt tests for linux-app (offscreen) and the Linux daemon's host tests", func(r *Run, _ []string) error {
		if err := r.Cmd(nil, "go", "test", "./board/hosted/", "./pkg/hostipc/"); err != nil {
			return err
		}
		return r.Cmd(nil, r.Path("linux-app/bin/test"))
	})
	add("linuxapp-install", "package godeep + godeep-ui with makepkg and install them, so GoDeep is in the Omarchy launcher", func(r *Run, _ []string) error {
		return r.Cmd(nil, r.Path("linux-app/bin/install"))
	})
	add("linuxapp-run", "build linux-app and open the GoDeep window (it starts godeep --tray if none is running)", func(r *Run, _ []string) error {
		if err := r.Need("linuxapp"); err != nil {
			return err
		}
		c := exec.Command(r.Path("linux-app/build/godeep-ui"))
		if err := c.Start(); err != nil {
			return err
		}
		fmt.Printf("launched godeep-ui (pid %d)\n", c.Process.Pid)
		return nil
	})
}

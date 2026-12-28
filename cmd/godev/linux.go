package godev

import (
	"fmt"
	"os/exec"
	"runtime"
)

// The Omarchy (Linux) counterpart of win11: godeep --tray, the daemon with
// its tray icon and control socket, plus godeep-ui, the Qt Quick window in
// linux-app/. docs/linux/TargetOmarchy.md.
func init() {
	add("linux", "Omarchy 2-binary build: linux-app/build/godeep (Go tray daemon) + godeep-ui (Qt Quick native UI)", func(r *Run, _ []string) error {
		if runtime.GOOS != "linux" {
			return fmt.Errorf("linux builds the Qt app and needs a Linux host (current GOOS=%s)", runtime.GOOS)
		}
		if _, err := exec.LookPath("qmake6"); err != nil {
			return fmt.Errorf("qmake6 not found: omarchy-pkg-add base-devel qt6-base qt6-declarative qt6-wayland")
		}
		return r.Cmd(nil, r.Path("linux-app/bin/build"))
	})
	add("linux-test", "Qt tests for linux-app (offscreen) and the Linux daemon's host tests", func(r *Run, _ []string) error {
		if err := r.Cmd(nil, "go", "test", "./board/hosted/"); err != nil {
			return err
		}
		return r.Cmd(nil, r.Path("linux-app/bin/test"))
	})
	add("linux-install", "package godeep + godeep-ui with makepkg and install them, so GoDeep is in the Omarchy launcher", func(r *Run, _ []string) error {
		return r.Cmd(nil, r.Path("linux-app/bin/install"))
	})
	add("linux-run", "launch linux once: build, stop older godeep and windows, start the new ones (launch keeps watching, under air)", func(r *Run, _ []string) error {
		return launchOnce(r, "linux")
	})
	add("linux-hot", "the Linux app under air: same as launch linux", func(r *Run, _ []string) error {
		if _, err := appOS([]string{"linux"}); err != nil {
			return err
		}
		return launchAir(r, "linux")
	})
}

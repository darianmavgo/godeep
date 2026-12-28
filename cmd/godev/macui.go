package godev

import (
	"fmt"
	"os/exec"
	"runtime"
)

// The macOS counterpart of win11 and linux: GoDeep.app (mac-app/, Swift),
// the menu bar icon and native window, with godeep --tray inside it as the
// engine. docs/mac/TargetMacUI.md.
func init() {
	add("macos", "macOS menu bar app: mac-app/build/GoDeep.app (Swift UI + godeep --tray daemon in Contents/Helpers)", func(r *Run, _ []string) error {
		if runtime.GOOS != "darwin" {
			return fmt.Errorf("macos builds a Swift app and needs a macOS host (current GOOS=%s)", runtime.GOOS)
		}
		if _, err := exec.LookPath("swift"); err != nil {
			return fmt.Errorf("swift not found: xcode-select --install")
		}
		return r.Cmd(nil, r.Path("mac-app/bin/build"))
	})
	add("macos-test", "GoDeepKit checks (pure logic, then the real godeep --tray over its socket) and the darwin daemon's host tests", func(r *Run, _ []string) error {
		if err := r.Cmd(nil, "go", "test", "-race", "./board/hosted/"); err != nil {
			return err
		}
		return r.Cmd(nil, r.Path("mac-app/bin/test"))
	})
	add("macos-run", "launch macos once: build, stop older godeep and windows, start the new ones (launch keeps watching, under air)", func(r *Run, _ []string) error {
		return launchOnce(r, "macos")
	})
	add("macos-hot", "the macOS app under air: same as launch macos", func(r *Run, _ []string) error {
		if _, err := appOS([]string{"macos"}); err != nil {
			return err
		}
		return launchAir(r, "macos")
	})
	add("macos-shots", "render every GoDeep.app page against a private daemon into mac-app/build/shots/", func(r *Run, _ []string) error {
		return r.Cmd(nil, r.Path("mac-app/bin/shots"))
	})
}

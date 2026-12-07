package godev

import (
	"fmt"
	"os/exec"
	"runtime"
)

// The macOS counterpart of winapp and linuxapp: GoDeep.app (mac-app/, Swift),
// the menu bar icon and native window, with godeep --tray inside it as the
// engine. docs/mac/TargetMacUI.md.
func init() {
	add("macui", "macOS menu bar app: mac-app/build/GoDeep.app (Swift UI + godeep --tray daemon in Contents/Helpers)", func(r *Run, _ []string) error {
		if runtime.GOOS != "darwin" {
			return fmt.Errorf("macui builds a Swift app and needs a macOS host (current GOOS=%s)", runtime.GOOS)
		}
		if _, err := exec.LookPath("swift"); err != nil {
			return fmt.Errorf("swift not found: xcode-select --install")
		}
		return r.Cmd(nil, r.Path("mac-app/bin/build"))
	})
	add("macui-test", "GoDeepKit checks (pure logic, then the real godeep --tray over its socket) and the darwin daemon's host tests", func(r *Run, _ []string) error {
		if err := r.Cmd(nil, "go", "test", "-race", "./board/hosted/", "./pkg/hostipc/"); err != nil {
			return err
		}
		return r.Cmd(nil, r.Path("mac-app/bin/test"))
	})
	add("macui-run", "build GoDeep.app and open it (it starts godeep --tray if none is running)", func(r *Run, _ []string) error {
		if err := r.Need("macui"); err != nil {
			return err
		}
		return r.Cmd(nil, "open", r.Path("mac-app/build/GoDeep.app"))
	})
	add("macui-shots", "render every GoDeep.app page against a private daemon into mac-app/build/shots/", func(r *Run, _ []string) error {
		return r.Cmd(nil, r.Path("mac-app/bin/shots"))
	})
}

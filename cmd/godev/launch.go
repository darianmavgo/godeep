package godev

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// launch opens a native app that is already built, without building
// (make linux-run, macos-run and win11-run build first). The app starts
// godeep --tray itself when none is running.
func init() {
	addArgs("launch", "launch linux|macos|win11: open that OS's native app as already built (no build; the name may be left out on its own host)", func(r *Run, args []string) error {
		host := map[string]string{"linux": "linux", "darwin": "macos", "windows": "win11"}[runtime.GOOS]
		osName := host
		if len(args) > 1 {
			return fmt.Errorf("usage: launch linux|macos|win11")
		}
		if len(args) == 1 {
			osName = args[0]
		}
		switch osName {
		case "linux", "macos", "win11":
		default:
			return fmt.Errorf("%q is not linux, macos or win11", osName)
		}
		if osName != host {
			return fmt.Errorf("the %s app runs only on %s; this is %s", osName, map[string]string{"linux": "Linux", "macos": "macOS", "win11": "Windows"}[osName], runtime.GOOS)
		}
		var app string
		var cands []string
		switch osName {
		case "linux":
			cands = []string{r.Path("linux-app/build/godeep-ui"), "/usr/bin/godeep-ui"}
		case "macos":
			cands = []string{r.Path("mac-app/build/GoDeep.app"), "/Applications/GoDeep.app"}
		case "win11":
			cands = []string{filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "GoDeep", "GoDeepUI.exe"), r.Path(hostBin() + "/GoDeepUI.exe")}
		}
		for _, c := range cands {
			if _, err := os.Stat(c); err == nil {
				app = c
				break
			}
		}
		if app == "" {
			return fmt.Errorf("launch %s: no built app (looked in %v); make %s builds it", osName, cands, osName)
		}
		var c *exec.Cmd
		if osName == "macos" {
			c = exec.Command("open", app)
		} else {
			c = exec.Command(app)
			c.Dir = filepath.Dir(app)
		}
		if err := c.Start(); err != nil {
			return err
		}
		fmt.Printf("launched %s (pid %d)\n", app, c.Process.Pid)
		return c.Process.Release()
	})
}

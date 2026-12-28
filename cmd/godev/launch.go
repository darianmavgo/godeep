package godev

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// launch OS runs that OS's native app under air (github.com/air-verse/air,
// a tool in go.mod: go tool air) with .air.OS.toml: build godeep
// and the window, stop the godeep --tray and windows already running
// (older builds), start the new window (it starts godeep), and do it again
// on every change. HOT=0, and linux-run, macos-run, win11-run: once.
func init() {
	addArgs("launch", "launch [linux|macos|win11]: the native app under air (.air.OS.toml): build, stop older godeep and windows, start the new ones, again on every change (HOT=0: once)", func(r *Run, args []string) error {
		name, err := appOS(args)
		if err != nil {
			return err
		}
		if r.V("HOT") == "0" {
			return launchOnce(r, name)
		}
		return launchAir(r, name)
	})
	addArgs("stop", "stop [linux|macos|win11]: stop this user's godeep --tray and that OS's native windows (air runs it before each start)", func(r *Run, args []string) error {
		name, err := appOS(args)
		if err != nil {
			return err
		}
		return stopApp(name)
	})
}

// launchAir runs air with tools/air/.air.NAME.toml until ^C.
func launchAir(r *Run, name string) error {
	args := []string{"tool", "air", "-c", "tools/air/.air." + name + ".toml"}
	if name == "win11" { // GoDeepUI.exe is in bin/windows-GOARCH
		args = append(args, "-build.entrypoint", hostBin()+"/GoDeepUI.exe")
	}
	return r.Go(nil, args...)
}

// hostTarget is the native-app target for this host.
func hostTarget() string {
	return map[string]string{"linux": "linux", "darwin": "macos", "windows": "win11"}[runtime.GOOS]
}

// appOS is the OS a launch or stop names (this host's when none), which
// must be this host's.
func appOS(args []string) (string, error) {
	if len(args) > 1 {
		return "", fmt.Errorf("give one of linux, macos, win11")
	}
	name := hostTarget()
	if len(args) == 1 {
		name = args[0]
	}
	names := map[string]string{"linux": "Linux", "macos": "macOS", "win11": "Windows"}
	if names[name] == "" {
		return "", fmt.Errorf("%q is not linux, macos or win11", name)
	}
	if name != hostTarget() {
		return "", fmt.Errorf("the %s app runs only on %s; this is %s", name, names[name], runtime.GOOS)
	}
	return name, nil
}

// uiProcs are the native windows' process names.
var uiProcs = map[string]string{"linux": "godeep-ui", "macos": "GoDeep"}

// stopApp stops godeep --tray and the OS's windows.
func stopApp(name string) error {
	if name == "win11" {
		stopExistingWinApp()
		return nil
	}
	stopByName(uiProcs[name])
	return stopDaemon()
}

// launchOnce builds, stops what runs and starts the new window, then
// leaves it running.
func launchOnce(r *Run, name string) error {
	if name == "win11" {
		return r.Need("win11-run") // win11-install stops the old ones
	}
	if err := r.Need(name); err != nil {
		return err
	}
	if err := stopApp(name); err != nil {
		return err
	}
	ui := map[string]string{"linux": "linux-app/build/godeep-ui", "macos": "mac-app/build/GoDeep.app"}[name]
	c := exec.Command(r.Path(ui))
	if name == "macos" {
		c = exec.Command("open", r.Path(ui))
	}
	c.Dir = r.root
	if err := c.Start(); err != nil {
		return err
	}
	fmt.Printf("launched %s (pid %d); it starts godeep --tray\n", ui, c.Process.Pid)
	return c.Process.Release()
}

// stopByName stops this user's processes called name, waiting up to 2 s
// for them to go.
func stopByName(name string) {
	uid := fmt.Sprint(os.Getuid())
	if exec.Command("pkill", "-INT", "-u", uid, "-x", name).Run() != nil {
		return // none
	}
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if exec.Command("pgrep", "-u", uid, "-x", name).Run() != nil {
			return
		}
	}
	exec.Command("pkill", "-KILL", "-u", uid, "-x", name).Run()
}

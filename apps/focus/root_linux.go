//go:build !godeep && linux

package focus

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const rootDir = "/var/lib/godeep-focus"

// rootApply runs as root (Linux): the hosts file and the end timer. There
// is no firewall half yet (nftables: not written), so the hosts file and
// godeep's own network hold the block; Rules stays 0.
func rootApply(p RootPlan, addrs []string) (RootResult, error) {
	if err := os.MkdirAll(rootDir, 0o700); err != nil {
		return RootResult{}, err
	}
	stopEndTimer()
	if p.Hosts != nil {
		if err := writeHostsInPlace(*p.Hosts); err != nil {
			return RootResult{}, err
		}
	}
	if !p.Blocking() {
		os.Remove(filepath.Join(rootDir, "hosts.applied"))
		os.Remove(filepath.Join(rootDir, "hosts.cleared"))
		flushDNS(context.Background())
		return RootResult{}, nil
	}
	if cur, err := os.ReadFile(hostsPath()); err == nil {
		os.WriteFile(filepath.Join(rootDir, "hosts.applied"), cur, 0o600)
	}
	os.WriteFile(filepath.Join(rootDir, "hosts.cleared"), []byte(p.Cleared), 0o600)
	exe, err := os.Executable()
	if err != nil {
		return RootResult{}, err
	}
	cmd := exec.Command(exe, "focus-root", "end", "-at", p.EndsAt.UTC().Format(time.RFC3339))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return RootResult{}, err
	}
	os.WriteFile(filepath.Join(rootDir, "end.pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	cmd.Process.Release()
	flushDNS(context.Background())
	note := ""
	if len(addrs) > 0 {
		note = errNoFirewall.Error()
	}
	return RootResult{Note: note}, nil
}

func rootEnd() error {
	restoreHosts(filepath.Join(rootDir, "hosts.applied"), filepath.Join(rootDir, "hosts.cleared"))
	for _, f := range []string{"hosts.applied", "hosts.cleared", "end.pid"} {
		os.Remove(filepath.Join(rootDir, f))
	}
	flushDNS(context.Background())
	return nil
}

func stopEndTimer() {
	f := filepath.Join(rootDir, "end.pid")
	b, err := os.ReadFile(f)
	os.Remove(f)
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		return
	}
	cmdline, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if strings.Contains(strings.ReplaceAll(string(cmdline), "\x00", " "), "focus-root end") {
		syscall.Kill(pid, syscall.SIGTERM)
	}
}

// elevate runs `godeep focus-root apply PLAN` as root: pkexec (polkit's
// password dialog) when there is a desktop session, else sudo -n (a
// cached credential, no prompt).
func elevate(ctx context.Context, exe, plan, reason string) error {
	_ = reason
	var cmd *exec.Cmd
	if p, err := exec.LookPath("pkexec"); err == nil && (os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != "") {
		cmd = exec.CommandContext(ctx, p, exe, "focus-root", "apply", plan)
	} else if p, err := exec.LookPath("sudo"); err == nil {
		cmd = exec.CommandContext(ctx, p, "-n", exe, "focus-root", "apply", plan)
	} else {
		return os.ErrPermission
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && (ee.ExitCode() == 126 || ee.ExitCode() == 127) && strings.HasSuffix(cmd.Path, "pkexec") {
			return errCancelled // pkexec: dismissed or not authorized
		}
		if _, ok := err.(*exec.ExitError); ok && len(out) > 0 && !strings.Contains(string(out), "password is required") {
			return nil // the elevated side ran; PLAN.result says how it went
		}
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// hostBoot identifies this boot (the end timer dies with it).
func hostBoot() string {
	b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b))
}

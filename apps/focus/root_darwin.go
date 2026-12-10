//go:build !godeep && darwin && !ios

package focus

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// rootDir is root's own directory for a block's state on macOS.
const rootDir = "/var/db/godeep-focus"

// rootApply runs as root (macOS): /etc/hosts, then pf rules in a
// sub-anchor of com.apple (pf.conf is never edited) with pf turned on
// under godeep's own reference token, so the end gives it back without
// turning pf off under anyone else (a VPN). Then it starts the end timer.
func rootApply(p RootPlan, addrs []string) (RootResult, error) {
	if err := os.MkdirAll(rootDir, 0o700); err != nil {
		return RootResult{}, err
	}
	os.Chmod(rootDir, 0o700)
	stopEndTimer()
	if p.Hosts != nil {
		if err := writeHostsInPlace(*p.Hosts); err != nil {
			return RootResult{}, err
		}
	}
	if len(addrs) == 0 {
		pfFlush()
		os.Remove(filepath.Join(rootDir, "hosts.applied"))
		os.Remove(filepath.Join(rootDir, "hosts.cleared"))
		darwinFlushDNS()
		return pfReport(), nil
	}
	load := exec.Command("/sbin/pfctl", "-q", "-a", PFAnchor, "-f", "-")
	load.Stdin = strings.NewReader(PFRules(addrs))
	if out, err := load.CombinedOutput(); err != nil {
		return RootResult{}, fmt.Errorf("pfctl: %v: %s", err, out)
	}
	tok := filepath.Join(rootDir, "pftoken")
	if b, _ := os.ReadFile(tok); len(strings.TrimSpace(string(b))) == 0 {
		out, _ := exec.Command("/sbin/pfctl", "-E").CombinedOutput()
		if m := regexp.MustCompile(`Token : (\d+)`).FindSubmatch(out); m != nil {
			os.WriteFile(tok, m[1], 0o600)
		}
	}
	// Cut connections already open to them (a tab left on x.com).
	for _, a := range addrs {
		from := "0.0.0.0/0"
		if strings.Contains(a, ":") {
			from = "::/0"
		}
		exec.Command("/sbin/pfctl", "-q", "-k", from, "-k", a).Run()
	}
	if cur, err := os.ReadFile(hostsPath()); err == nil {
		os.WriteFile(filepath.Join(rootDir, "hosts.applied"), cur, 0o600)
	}
	os.WriteFile(filepath.Join(rootDir, "hosts.cleared"), []byte(p.Cleared), 0o600)
	if err := startEndTimer(p.EndsAt); err != nil {
		return RootResult{}, err
	}
	darwinFlushDNS()
	return pfReport(), nil
}

// rootEnd undoes a block (as root): empty the anchor, give the pf token
// back, put /etc/hosts back if it still holds what the block wrote.
func rootEnd() error {
	pfFlush()
	restoreHosts(filepath.Join(rootDir, "hosts.applied"), filepath.Join(rootDir, "hosts.cleared"))
	for _, f := range []string{"hosts.applied", "hosts.cleared", "end.pid"} {
		os.Remove(filepath.Join(rootDir, f))
	}
	darwinFlushDNS()
	return nil
}

func pfFlush() {
	exec.Command("/sbin/pfctl", "-q", "-a", PFAnchor, "-F", "all").Run()
	tok := filepath.Join(rootDir, "pftoken")
	if b, err := os.ReadFile(tok); err == nil && len(strings.TrimSpace(string(b))) > 0 {
		exec.Command("/sbin/pfctl", "-q", "-X", strings.TrimSpace(string(b))).Run()
	}
	os.Remove(tok)
}

func pfReport() RootResult {
	rules, _ := exec.Command("/sbin/pfctl", "-a", PFAnchor, "-sr").Output()
	info, _ := exec.Command("/sbin/pfctl", "-s", "info").Output()
	return RootResult{Rules: strings.Count(string(rules), "godeep_focus"), Enabled: strings.Contains(string(info), "Status: Enabled")}
}

func darwinFlushDNS() {
	exec.Command("/usr/bin/dscacheutil", "-flushcache").Run()
	exec.Command("/usr/bin/killall", "-HUP", "mDNSResponder").Run()
}

// startEndTimer leaves `godeep focus-root end -at T` running as root,
// detached from this process, and keeps its pid.
func startEndTimer(at time.Time) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "focus-root", "end", "-at", at.UTC().Format(time.RFC3339))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	pid := cmd.Process.Pid
	cmd.Process.Release()
	return os.WriteFile(filepath.Join(rootDir, "end.pid"), []byte(strconv.Itoa(pid)), 0o600)
}

// stopEndTimer kills the last block's end timer if it is still sleeping
// (by pid, checked: a pid kept across a restart may have been reused).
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
	out, _ := exec.Command("/bin/ps", "-p", strconv.Itoa(pid), "-o", "command=").Output()
	if strings.Contains(string(out), "focus-root end") {
		syscall.Kill(pid, syscall.SIGTERM)
	}
}

// elevate runs `godeep focus-root apply PLAN` as root through macOS's own
// authorization dialog (Touch ID or the password), with reason as its
// line. osascript shows it from a background process.
func elevate(ctx context.Context, exe, plan, reason string) error {
	cmd := shellQuote(exe) + " focus-root apply " + shellQuote(plan)
	src := "do shell script " + appleScriptString(cmd) + " with prompt " + appleScriptString(reason) + " with administrator privileges"
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", src).CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "-128") {
			return errCancelled
		}
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func appleScriptString(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}

// hostBoot identifies this boot (pf forgets its rules at a restart).
func hostBoot() string {
	out, _ := exec.Command("/usr/sbin/sysctl", "-n", "kern.boottime").Output()
	if m := regexp.MustCompile(`sec = (\d+)`).FindSubmatch(out); m != nil {
		return string(m[1])
	}
	return ""
}

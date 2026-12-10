//go:build !godeep && windows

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

// Windows Defender Firewall names (the same as GoDeepUI.exe used, so a
// block it applied is still found and removed).
const (
	winRuleGroup  = "GoDeep Focus"
	winRulePrefix = "GoDeep Focus Block"
	winTaskName   = "GoDeepFocusEnd"
	winChunk      = 250 // addresses per rule
)

// rootDir is the block's state, readable by Administrators and SYSTEM.
func rootDir() string {
	pd := os.Getenv("ProgramData")
	if pd == "" {
		pd = `C:\ProgramData`
	}
	return filepath.Join(pd, "GoDeep", "focus")
}

// powershell runs script elevated already (we are the Administrator side).
func powershell(script string) (string, error) {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// rootApply runs as an Administrator (Windows): the hosts file, outbound
// block rules in the "GoDeep Focus" group, and a scheduled task, run as
// SYSTEM at the block's end, that runs `godeep focus-root end`.
func rootApply(p RootPlan, addrs []string) (RootResult, error) {
	dir := rootDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return RootResult{}, err
	}
	powershell("Unregister-ScheduledTask -TaskName " + psQuote(winTaskName) + " -Confirm:$false -ErrorAction SilentlyContinue")
	if p.Hosts != nil {
		if err := writeHostsInPlace(*p.Hosts); err != nil {
			return RootResult{}, err
		}
	}
	removeWinRules()
	if len(addrs) == 0 {
		os.Remove(filepath.Join(dir, "hosts.applied"))
		os.Remove(filepath.Join(dir, "hosts.cleared"))
		winFlushDNS()
		return winReport(), nil
	}
	chunks, fams := FirewallChunks(addrs, winChunk)
	var b strings.Builder
	for i, c := range chunks {
		name := fmt.Sprintf("%s (%s)", winRulePrefix, fams[i])
		if len(chunks) > 1 {
			name = fmt.Sprintf("%s (%s #%d)", winRulePrefix, fams[i], i+1)
		}
		quoted := make([]string, len(c))
		for j, a := range c {
			quoted[j] = psQuote(a)
		}
		fmt.Fprintf(&b, "New-NetFirewallRule -DisplayName %s -Group %s -Description %s -Direction Outbound -Action Block -Profile Any -RemoteAddress @(%s) | Out-Null\n",
			psQuote(name), psQuote(winRuleGroup), psQuote("GoDeep Focus block (removed when the block ends)"), strings.Join(quoted, ","))
	}
	if out, err := powershell(b.String()); err != nil {
		return RootResult{}, fmt.Errorf("firewall: %v: %s", err, strings.TrimSpace(out))
	}
	if cur, err := os.ReadFile(hostsPath()); err == nil {
		os.WriteFile(filepath.Join(dir, "hosts.applied"), cur, 0o600)
	}
	os.WriteFile(filepath.Join(dir, "hosts.cleared"), []byte(p.Cleared), 0o600)
	exe, err := os.Executable()
	if err != nil {
		return RootResult{}, err
	}
	task := "$a = New-ScheduledTaskAction -Execute " + psQuote(exe) + " -Argument " + psQuote("focus-root end") + "\n" +
		"$t = New-ScheduledTaskTrigger -Once -At ([DateTime]::Parse(" + psQuote(p.EndsAt.UTC().Format(time.RFC3339)) + ").ToLocalTime())\n" +
		"$s = New-ScheduledTaskSettingsSet -StartWhenAvailable -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries\n" +
		"Register-ScheduledTask -TaskName " + psQuote(winTaskName) + " -Action $a -Trigger $t -Settings $s -User 'SYSTEM' -RunLevel Highest -Force | Out-Null"
	if out, err := powershell(task); err != nil {
		return RootResult{}, fmt.Errorf("end task: %v: %s", err, strings.TrimSpace(out))
	}
	winFlushDNS()
	return winReport(), nil
}

// rootEnd undoes a block (as SYSTEM, from the scheduled task).
func rootEnd() error {
	dir := rootDir()
	removeWinRules()
	restoreHosts(filepath.Join(dir, "hosts.applied"), filepath.Join(dir, "hosts.cleared"))
	os.Remove(filepath.Join(dir, "hosts.applied"))
	os.Remove(filepath.Join(dir, "hosts.cleared"))
	winFlushDNS()
	powershell("Unregister-ScheduledTask -TaskName " + psQuote(winTaskName) + " -Confirm:$false -ErrorAction SilentlyContinue")
	return nil
}

func removeWinRules() {
	powershell("Get-NetFirewallRule -Group " + psQuote(winRuleGroup) + " -ErrorAction SilentlyContinue | Remove-NetFirewallRule")
}

func winReport() RootResult {
	out, _ := powershell("(Get-NetFirewallRule -Group " + psQuote(winRuleGroup) + " -ErrorAction SilentlyContinue | Measure-Object).Count; " +
		"(Get-NetFirewallProfile | Where-Object Enabled).Count")
	f := strings.Fields(out)
	var r RootResult
	if len(f) >= 1 {
		r.Rules, _ = strconv.Atoi(f[0])
	}
	if len(f) >= 2 {
		n, _ := strconv.Atoi(f[1])
		r.Enabled = n > 0
	}
	return r
}

func winFlushDNS() {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	cmd := exec.Command(filepath.Join(root, "System32", "ipconfig.exe"), "/flushdns")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Run()
}

// elevate runs `godeep focus-root apply PLAN` as an Administrator through
// UAC and waits for it.
func elevate(ctx context.Context, exe, plan, reason string) error {
	_ = reason // UAC shows the program, not a message
	script := "$p = Start-Process -FilePath " + psQuote(exe) + " -ArgumentList @('focus-root','apply'," + psQuote(`"`+plan+`"`) + ") -Verb RunAs -WindowStyle Hidden -Wait -PassThru; exit $p.ExitCode"
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "canceled by the user") || strings.Contains(string(out), "cancelled by the user") {
			return errCancelled
		}
		if _, ok := err.(*exec.ExitError); ok {
			return nil // the elevated side ran; PLAN.result says how it went
		}
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// hostBoot: Windows keeps firewall rules and the task across a restart.
func hostBoot() string { return "" }

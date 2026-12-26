package godev

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"godeep/pkg/settings"
	hwreport "godeep/tests/target"
)

// The unattended native test loop (docs/mac/HWLoop.md), run on Omarchy on
// the Mac: boot godeep once with only some selftests (kernel/hwtest.go), let
// it reboot into Omarchy, grade godeep/log.txt, and resume the agent session
// (Antigravity `agy` or Claude Code `claude`) that asked for the boot with
// the result.
//
// State is in the host's godeep.db, this package's namespace: "hwloop" is
// the loop, "hwloop/NAME" one device.

const (
	hwloopPkg           = "godeep/cmd/godev"
	hwloopUnit          = "godeep-hwloop.service"
	hwloopLog           = "/mnt/godeepdata/godeep/log.txt"
	hwloopConsole       = "/mnt/godeepdata/godeep/console.txt"
	hwloopUnlock        = "omarchy-setup-security-passwordless-login" // Omarchy's own command
	hwloopMaxBoots      = 30                                          // boots before a person must run `hwloop start` again
	hwloopMaxFails      = 3                                           // boots of one device with the same result
	hwloopLeaseResource = "applem1"
)

type hwloopState struct {
	On      bool   // `start` was run, `stop` wasn't
	Boots   int    // since `start`
	Agent   string // "agy" or "claude" (empty means "claude")
	Session string // the agent session / conversation ID to resume
	Dir     string // where that session was started; agents find it from there

	// The boot under way; ID "" when none is.
	ID, Device, Tests, At string

	Move bool // the next login opens the session, with no test boot
}

type hwloopDevice struct {
	Name, Tests string
	Attempts    int
	Same        int // boots in a row with Result
	Status      string
	Result, At  string
}

func init() {
	addArgs("hwloop", "unattended native tests on the Mac: hwloop install | start | session | stop | status | move | boot DEVICE TestA,TestB [LIMIT] | resume | remote ADDR|usb DEVICE TestA,TestB [LIMIT] | multiboot ADDR|usb [godeep,omarchy,macos] (docs/mac/HWLoop.md)", hwloop)
}

func hwloop(r *Run, args []string) error {
	if len(args) > 0 && args[0] == "remote" {
		return hwloopRemote(r, args[1:])
	}
	if len(args) > 0 && args[0] == "multiboot" {
		return hwloopMultiboot(r, args[1:])
	}
	if runtime.GOOS != "linux" {
		return errors.New("hwloop runs on Omarchy on the Mac (use `godev hwloop remote ADDR DEVICE TestA,TestB [LIMIT]` or `godev hwloop multiboot ADDR [godeep,omarchy,macos]` from Win11/macOS against a GoDeep-booted Mac)")
	}
	if r.vars.store == nil {
		return errors.New("hwloop: no godeep.db on this host")
	}
	l := &hwlooper{r: r,
		state: settings.ForPackage[hwloopState](r.vars.store, hwloopPkg),
		devs:  settings.ForPackage[hwloopDevice](r.vars.store, hwloopPkg)}
	var err error
	if l.s, _, err = l.state.Get(r.ctx, "hwloop"); err != nil {
		return err
	}
	cmd := "status"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "install":
		return l.install()
	case "start":
		agent, id, dir := hwloopDetectSession(os.Getenv, l.r.root)
		if id == "" {
			return errors.New("hwloop start: run it from the Antigravity or Claude Code session to resume (no ANTIGRAVITY_CONVERSATION_ID or CLAUDE_CODE_SESSION_ID)")
		}
		l.s = hwloopState{On: true, Agent: agent, Session: id, Dir: dir}
		return l.save()
	case "session": // go on from this agent session; the limits keep counting
		agent, id, dir := hwloopDetectSession(os.Getenv, l.r.root)
		if id == "" {
			return errors.New("hwloop session: run it from the Antigravity or Claude Code session to resume (no ANTIGRAVITY_CONVERSATION_ID or CLAUDE_CODE_SESSION_ID)")
		}
		l.s.Agent, l.s.Session, l.s.Dir = agent, id, dir
		return l.save()
	case "stop":
		l.s.On, l.s.ID = false, ""
		_ = ReleaseLease(l.leaseDir, hwloopLeaseResource)
		return l.save()
	case "status":
		return l.status()
	case "move": // a reboot into another Omarchy on this Mac is next
		l.s.Move = true
		return l.save()
	case "boot":
		return l.boot(args)
	case "resume":
		return l.resume()
	}
	return fmt.Errorf("hwloop: no subcommand %q", cmd)
}

type hwlooper struct {
	r        *Run
	s        hwloopState
	state    settings.Table[hwloopState]
	devs     settings.Table[hwloopDevice]
	leaseDir string
}

func (l *hwlooper) save() error { return l.state.Put(l.r.ctx, "hwloop", l.s) }

func (l *hwlooper) status() error {
	agent := l.s.Agent
	if agent == "" {
		agent = "claude"
	}
	fmt.Printf("loop on: %v; boots %d of %d; boot under way: %q; agent %s; session %s\n", l.s.On, l.s.Boots, hwloopMaxBoots, l.s.ID, agent, l.s.Session)
	fmt.Printf("boots without the disk passphrase (%s): %v\n", hwloopUnlock, l.unlocks())
	items, err := l.r.vars.store.List(l.r.ctx, l.devs.Namespace())
	if err != nil {
		return err
	}
	for _, it := range items {
		name, ok := strings.CutPrefix(it.Key, "hwloop/")
		if !ok {
			continue
		}
		d, _, err := l.devs.Get(l.r.ctx, it.Key)
		if err != nil {
			return err
		}
		fmt.Printf("%-12s %-8s %d boots (%d alike), last %s: %s\n", name, d.Status, d.Attempts, d.Same, d.At, d.Result)
	}
	return nil
}

// unlocks: the root isn't encrypted (tools/omarchy/open-omarchy.sh), or
// Omarchy says the disk opens by itself at boot.
func (l *hwlooper) unlocks() bool {
	if src, err := exec.CommandContext(l.r.ctx, "findmnt", "-nvo", "SOURCE", "/").Output(); err == nil {
		typ, err := exec.CommandContext(l.r.ctx, "lsblk", "-dnro", "TYPE", strings.TrimSpace(string(src))).Output()
		if err == nil && strings.TrimSpace(string(typ)) == "part" {
			return true
		}
	}
	return exec.CommandContext(l.r.ctx, hwloopUnlock, "--active").Run() == nil
}

// install writes the user service that runs `hwloop resume` once the
// desktop is up (Omarchy logs in by itself once the disk is unlocked).
func (l *hwlooper) install() error {
	gobin, err := goPath()
	if err != nil {
		return err
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	unit := fmt.Sprintf(`# Written by: godev hwloop install (docs/mac/HWLoop.md)
[Unit]
Description=godeep unattended native tests: grade the last boot, resume agent
After=graphical-session.target

[Service]
Type=oneshot
WorkingDirectory=%s
Environment="PATH=%s"
ExecStartPre=/usr/bin/sleep 10
ExecStart=%s run ./cmd/godeep godev hwloop resume

[Install]
WantedBy=graphical-session.target
`, l.r.root, os.Getenv("PATH"), gobin)
	p := filepath.Join(cfg, "systemd", "user", hwloopUnit)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p, []byte(unit), 0o644); err != nil {
		return err
	}
	if err := l.r.Cmd(nil, "systemctl", "--user", "daemon-reload"); err != nil {
		return err
	}
	return l.r.Cmd(nil, "systemctl", "--user", "enable", hwloopUnit)
}

// boot builds, installs and reboots into one unattended test boot.
func (l *hwlooper) boot(args []string) error {
	if len(args) < 2 {
		return errors.New("usage: hwloop boot DEVICE TestA,TestB [LIMIT seconds]")
	}
	if !l.s.On {
		return errors.New("hwloop: not started (hwloop start)")
	}
	if l.s.Boots >= hwloopMaxBoots {
		return fmt.Errorf("hwloop: %d boots since start: a person decides whether to go on (hwloop start)", l.s.Boots)
	}
	if !l.unlocks() {
		return errors.New("hwloop: the disk asks for a passphrase at boot: " + hwloopUnlock + " always")
	}
	if err := exec.CommandContext(l.r.ctx, "systemctl", "--user", "is-enabled", "-q", hwloopUnit).Run(); err != nil {
		return errors.New("hwloop: the resume service isn't enabled: hwloop install")
	}
	d, _, err := l.devs.Get(l.r.ctx, "hwloop/"+args[0])
	if err != nil {
		return err
	}
	if d.Same >= hwloopMaxFails && d.Status != "PASS" {
		return fmt.Errorf("hwloop: %s gave the same result %d times (%s): new evidence first, or another device", args[0], d.Same, d.Result)
	}
	leaseHandle, err := l.acquireBootLease(args)
	if err != nil {
		return err
	}
	l.s.Boots++
	l.s.Device, l.s.Tests, l.s.At = args[0], args[1], time.Now().Format("2006-01-02 15:04")
	l.s.ID = fmt.Sprintf("%s-%d", args[0], time.Now().Unix())
	bootargs := fmt.Sprintf("godeep.hwtest=%s godeep.hwtest.id=%s", l.s.Tests, l.s.ID)
	if len(args) > 2 {
		bootargs += " godeep.hwtest.limit=" + args[2]
	}
	if extra := l.r.V("BOOTARGS"); extra != "" {
		bootargs += " " + extra
	}
	// Saved first: native reboots before it returns.
	if err := l.save(); err != nil {
		_ = leaseHandle.Release()
		return err
	}
	// Persist the applem1 lease across the reboot until `hwloop resume` or TTL expiry.
	if err := leaseHandle.Detach(); err != nil {
		return err
	}
	if err := l.r.With("BOOTARGS", bootargs, "REBOOT", "1").Do("native"); err != nil {
		l.s.ID = ""
		l.s.Boots--
		_ = ReleaseLease(l.leaseDir, hwloopLeaseResource)
		// the run's context may be what was cancelled
		return errors.Join(err, l.state.Put(context.WithoutCancel(l.r.ctx), "hwloop", l.s))
	}
	return nil
}

func (l *hwlooper) acquireBootLease(args []string) (*LeaseHandle, error) {
	agent := l.s.Agent
	if agent == "" {
		agent = defaultLeaseAgent()
	}
	ttl := hwloopLeaseTTL(args)
	opts := LeaseOptions{
		Resource: hwloopLeaseResource,
		Agent:    agent,
		Task:     fmt.Sprintf("hwloop %s (%s)", args[0], args[1]),
		TTL:      ttl,
	}
	if l.r != nil && l.r.On("LEASE_WAIT") {
		return WaitLease(l.r.ctx, l.leaseDir, opts)
	}
	ctx := context.Background()
	if l.r != nil {
		ctx = l.r.ctx
	}
	return AcquireLease(ctx, l.leaseDir, opts)
}

func hwloopLeaseTTL(args []string) time.Duration {
	limitSec := 120
	if len(args) > 2 {
		if n, err := time.ParseDuration(args[2] + "s"); err == nil && n > 0 {
			limitSec = int(n.Seconds())
		}
	}
	ttl := time.Duration(limitSec)*time.Second + 5*time.Minute
	if ttl < DefaultLeaseTTL {
		ttl = DefaultLeaseTTL
	}
	return ttl
}

// resume grades the boot under way, if there is one, and opens the Claude
// session with the result.
func (l *hwlooper) resume() error {
	if l.s.On && l.s.Move {
		l.s.Move = false
		if err := l.save(); err != nil {
			return err
		}
		src, _ := exec.CommandContext(l.r.ctx, "findmnt", "-nvo", "SOURCE", "/").Output()
		return l.open(fmt.Sprintf("[godev hwloop] Restarted as asked by `hwloop move`; / is now %s. Go on with the loop (docs/mac/HWLoop.md).", strings.TrimSpace(string(src))))
	}
	if !l.s.On || l.s.ID == "" {
		fmt.Println("hwloop: no test boot under way")
		return nil
	}
	log, rerr := os.ReadFile(hwloopLog)
	console, _ := os.ReadFile(hwloopConsole)
	status, result := gradeHWTest(wholeLog(string(log), string(console), l.s.ID), l.s.ID, strings.Split(l.s.Tests, ","))
	if rerr != nil {
		result += " (" + rerr.Error() + ")"
	}
	key := "hwloop/" + l.s.Device
	d, _, err := l.devs.Get(l.r.ctx, key)
	if err != nil {
		return err
	}
	if same := status + " " + result; status == d.Status && hwloopAlike(same) == hwloopAlike(d.Status+" "+d.Result) {
		d.Same++
	} else {
		d.Same = 1
	}
	d.Name, d.Tests, d.Status, d.Result, d.At = l.s.Device, l.s.Tests, status, result, l.s.At
	d.Attempts++
	if err := l.devs.Put(l.r.ctx, key, d); err != nil {
		return err
	}
	prompt := fmt.Sprintf("[godev hwloop] Back in Omarchy after test boot %s (boot %d of %d). %s: %s. %s\nThe log is %s; `go run ./cmd/godeep godev hwloop status` has the queue. Go on with the loop (docs/mac/HWLoop.md).",
		l.s.ID, l.s.Boots, hwloopMaxBoots, l.s.Device, status, result, hwloopLog)
	l.s.ID = ""
	if err := l.save(); err != nil {
		return err
	}
	_ = ReleaseLease(l.leaseDir, hwloopLeaseResource)
	return l.open(prompt)
}

// open resumes the Antigravity or Claude session with prompt.
func (l *hwlooper) open(prompt string) error {
	fmt.Println(prompt)
	// A terminal the user can watch and interrupt; the machine stays awake
	// while it is open.
	dir := l.s.Dir
	if dir == "" {
		dir = "."
	}
	args := []string{
		"--", "xdg-terminal-exec", "systemd-inhibit", "--what=idle:sleep",
		"--who=godeep hwloop", "--why=unattended native tests", "env", "-C", dir,
	}
	args = append(args, hwloopAgentArgs(l.s.Agent, l.s.Session, prompt)...)
	return l.r.Cmd(nil, "uwsm-app", args...)
}

func hwloopDetectSession(getenv func(string) string, root string) (agent, id, dir string) {
	if id = strings.TrimSpace(getenv("ANTIGRAVITY_CONVERSATION_ID")); id != "" {
		if wd, err := os.Getwd(); err == nil && wd != "" {
			dir = wd
		} else {
			dir = root
		}
		return "agy", id, dir
	}
	if id = strings.TrimSpace(getenv("CLAUDE_CODE_SESSION_ID")); id != "" {
		return "claude", id, claudeSessionDir(id)
	}
	return "", "", ""
}

func hwloopAgentArgs(agent, session, prompt string) []string {
	if agent == "agy" {
		return []string{"agy", "--mode", "auto", "--resume", session, "-i", prompt}
	}
	return []string{"claude", "--permission-mode", "auto", "--resume", session, prompt}
}

// claudeSessionDir is the directory Claude session id was started in, from
// its transcript's first line that names one; "" if there is none.
func claudeSessionDir(id string) string {
	home, err := os.UserHomeDir()
	if id == "" || err != nil {
		return ""
	}
	files, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", id+".jsonl"))
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		if dir := transcriptDir(b); dir != "" {
			return dir
		}
	}
	return ""
}

func transcriptDir(transcript []byte) string {
	for line := range bytes.Lines(transcript) {
		var entry struct{ Cwd string }
		if json.Unmarshal(line, &entry) == nil && entry.Cwd != "" {
			return entry.Cwd
		}
	}
	return ""
}

var reHWNumber = regexp.MustCompile(`0x[0-9a-fA-F]+|\d+(\.\d+)?`)

// hwloopAlike drops numbers, so two failures that differ only in timings
// or addresses count as the same result.
func hwloopAlike(s string) string { return reHWNumber.ReplaceAllString(s, "#") }

func hwtestBanner(id string) string { return "UNATTENDED TEST id=" + id + " " }

// wholeLog is the kernel log, or the console's copy if the log has lost its
// start: it is a 64 KB ring, the console file isn't. They aren't joined if
// the console has the boot's end too: the log's half of the report would
// then count as a later report without the first tests.
func wholeLog(log, console, id string) string {
	if !strings.Contains(log, hwtestBanner(id)) && strings.Contains(console, hwtestBanner(id)) {
		if strings.Contains(console, "reboot: via ") {
			return console
		}
		return console + "\n" + log
	}
	return log
}

// gradeHWTest reads the kernel log a test boot left. Anything but a PASS
// line for every test asked for is not a pass.
func gradeHWTest(log, id string, tests []string) (status, result string) {
	if !strings.Contains(log, hwtestBanner(id)) {
		return "NOLOG", "the boot left no log: it never started, or died before the log reached the disk"
	}
	byName := map[string]hwreport.Result{}
	results, _ := hwreport.ParseSelftest(log)
	for _, r := range results {
		byName[r.Name] = r
	}
	status = "PASS"
	var notes []string
	for _, t := range tests {
		r, ok := byName[t]
		switch {
		case !ok:
			status = "HUNG"
			notes = append(notes, t+": no result (hung, crashed, or past the time limit)")
			continue
		case r.Status != "PASS" && status == "PASS":
			status = "FAIL"
		}
		note := t + ": " + r.Status
		if r.Reason != "" {
			note += " " + strings.ReplaceAll(r.Reason, "\n", "; ")
		}
		notes = append(notes, note)
	}
	if !strings.Contains(log, "reboot: via ") {
		notes = append(notes, "the boot didn't end in its own reboot")
	}
	return status, strings.Join(notes, ". ")
}

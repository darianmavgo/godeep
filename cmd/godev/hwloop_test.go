package godev

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestGradeHWTest(t *testing.T) {
	const banner = "[     0.000] board: x; UNATTENDED TEST id=aic-7 tests=TestAIC limit=120s, then reboot\n"
	const pass = "[    13.0] === RUN   TestAIC\n[    13.1] --- PASS: TestAIC (1s)\n[    13.1]     5 IRQs\n[    13.2] PASS\n"
	const end = "[    14.0] reboot: via watchdog\n"
	for _, c := range []struct{ name, log, tests, status, has string }{
		{"pass", banner + pass + end, "TestAIC", "PASS", "5 IRQs"},
		{"no log", "", "TestAIC", "NOLOG", ""},
		{"an older boot's log", strings.ReplaceAll(banner, "aic-7", "aic-70") + pass + end, "TestAIC", "NOLOG", ""},
		{"fail", banner + strings.ReplaceAll(pass, "PASS", "FAIL") + end, "TestAIC", "FAIL", ""},
		{"skip isn't a pass", banner + strings.Replace(pass, "--- PASS", "--- SKIP", 1) + end, "TestAIC", "FAIL", "SKIP"},
		{"no result", banner + "[ 13.0] === RUN   TestAIC\n" + end, "TestAIC", "HUNG", "no result"},
		{"one missing", banner + pass + end, "TestAIC,TestALS", "HUNG", "TestALS: no result"},
		{"watchdog reset", banner + pass, "TestAIC", "PASS", "didn't end"},
	} {
		st, res := gradeHWTest(c.log, "aic-7", strings.Split(c.tests, ","))
		if st != c.status || !strings.Contains(res, c.has) {
			t.Errorf("%s: %s %q, want %s with %q", c.name, st, res, c.status, c.has)
		}
	}
	if st, res := gradeHWTest(wholeLog(pass+end, banner, "aic-7"), "aic-7", []string{"TestAIC"}); st != "PASS" {
		t.Errorf("a log without its start, with the console: %s %q", st, res)
	}
	// Boot sound-1797521309: the log began in the middle of the report.
	first := strings.ReplaceAll(strings.TrimSuffix(pass, "[    13.2] PASS\n"), "TestAIC", "TestMic")
	if st, res := gradeHWTest(wholeLog(pass+end, banner+first+pass+end, "aic-7"), "aic-7", []string{"TestAIC", "TestMic"}); st != "PASS" {
		t.Errorf("a log with only the last test, with the console: %s %q", st, res)
	}
	if st, _ := gradeHWTest(wholeLog(pass+end, "", "aic-7"), "aic-7", []string{"TestAIC"}); st != "NOLOG" {
		t.Errorf("nothing names this boot: %s, want NOLOG", st)
	}
	if hwloopAlike("FAIL at 0x1f after 3.2s") != hwloopAlike("FAIL at 0x2e after 41s") {
		t.Error("the same failure with other numbers should count as alike")
	}
}

func TestTranscriptDir(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "not json\n": "",
		"{\"type\":\"mode\"}\n{\"cwd\":\"/home/a/Work\"}\n{\"cwd\":\"/tmp\"}\n": "/home/a/Work",
	} {
		if got := transcriptDir([]byte(in)); got != want {
			t.Errorf("transcriptDir(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHWLoopAgentDetectAndArgs(t *testing.T) {
	agent, id, dir := hwloopDetectSession(func(k string) string {
		if k == "ANTIGRAVITY_CONVERSATION_ID" {
			return "conv-123"
		}
		return ""
	}, "/repo")
	if agent != "agy" || id != "conv-123" || dir == "" {
		t.Fatalf("agy detect = (%q, %q, %q)", agent, id, dir)
	}
	gotAgy := strings.Join(hwloopAgentArgs("agy", "conv-123", "hi"), " ")
	if gotAgy != "agy --mode auto --resume conv-123 -i hi" {
		t.Fatalf("agy args = %q", gotAgy)
	}

	agent, id, _ = hwloopDetectSession(func(k string) string {
		if k == "CLAUDE_CODE_SESSION_ID" {
			return "sess-456"
		}
		return ""
	}, "/repo")
	if agent != "claude" || id != "sess-456" {
		t.Fatalf("claude detect = (%q, %q)", agent, id)
	}
	gotClaude := strings.Join(hwloopAgentArgs("", "sess-456", "hi"), " ")
	if gotClaude != "claude --permission-mode auto --resume sess-456 hi" {
		t.Fatalf("legacy claude args = %q", gotClaude)
	}
}

func TestHWLoopBootLeaseContention(t *testing.T) {
	dir := t.TempDir()
	// Hold applem1 lease as another agent.
	held, err := AcquireLease(context.Background(), dir, LeaseOptions{
		Resource: hwloopLeaseResource,
		Agent:    "claude",
		Task:     "hwloop dcp (TestDCP)",
		TTL:      time.Minute,
	})
	if err != nil {
		t.Fatalf("seed lease: %v", err)
	}
	defer held.Release()

	l := &hwlooper{
		s:        hwloopState{Agent: "agy"},
		leaseDir: dir,
	}
	if _, err := l.acquireBootLease([]string{"isp", "TestCamera"}); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("acquireBootLease err = %v, want ErrLeaseHeld", err)
	}

	if err := held.Release(); err != nil {
		t.Fatalf("release seed lease: %v", err)
	}
	h, err := l.acquireBootLease([]string{"isp", "TestCamera", "600"})
	if err != nil {
		t.Fatalf("acquireBootLease after release: %v", err)
	}
	defer h.Release()
	if h.Lease.Agent != "agy" || h.Lease.Resource != hwloopLeaseResource {
		t.Fatalf("unexpected lease: %+v", h.Lease)
	}
	if got := hwloopLeaseTTL([]string{"isp", "TestCamera", "600"}); got != 15*time.Minute {
		t.Fatalf("hwloopLeaseTTL(600) = %v, want 15m", got)
	}
	if got := hwloopLeaseTTL([]string{"isp", "TestCamera"}); got != DefaultLeaseTTL {
		t.Fatalf("hwloopLeaseTTL(default) = %v, want %v", got, DefaultLeaseTTL)
	}
}

func TestMultibootHelpers(t *testing.T) {
	got, err := parseMultibootTargets("")
	if err != nil || strings.Join(got, ",") != "godeep" {
		t.Fatalf("parseMultibootTargets(\"\") = (%v, %v), want [godeep]", got, err)
	}
	got, err = parseMultibootTargets("godeep, Omarchy, MACOS, godeep")
	if err != nil || strings.Join(got, ",") != "godeep,omarchy,macos" {
		t.Fatalf("parseMultibootTargets list = (%v, %v)", got, err)
	}
	if _, err := parseMultibootTargets("godeep,freebsd"); err == nil {
		t.Fatal("parseMultibootTargets should reject unknown target")
	}

	for _, tc := range []struct {
		device, wantDrv, wantCap string
	}{
		{"godeep", "goboot", "try_once one-shot candidate boot with auto-fallback"},
		{"try_once", "goboot", "try_once one-shot candidate boot with auto-fallback"},
		{"omarchy", "goboot", "direct Linux & Omarchy boot menu"},
		{"macos", "cmd/goboot", "macOS direct boot"},
		{"custom", "", ""},
	} {
		drv, capName := progressTargetForDevice(tc.device, "TestSMP")
		if drv != tc.wantDrv || capName != tc.wantCap {
			t.Errorf("progressTargetForDevice(%q) = (%q, %q), want (%q, %q)", tc.device, drv, capName, tc.wantDrv, tc.wantCap)
		}
	}

	bootAt := time.Date(2026, 12, 26, 17, 35, 0, 0, time.Local)
	passArgs := strings.Join(buildProgressSetArgs("goboot", "cap", "gemini", "PASS", "ok", bootAt), " ")
	if !strings.Contains(passArgs, "--native 2026-12-26 17:35") {
		t.Errorf("PASS args missing --native timestamp: %q", passArgs)
	}
	for _, st := range []string{"FAIL", "HUNG", "NOLOG"} {
		args := strings.Join(buildProgressSetArgs("goboot", "cap", "gemini", st, "err", bootAt), " ")
		if strings.Contains(args, "--native") {
			t.Errorf("%s args must not include --native: %q", st, args)
		}
	}
}

func TestSplitHWLoopArgs(t *testing.T) {
	pos, kv := splitHWLoopArgs([]string{
		"192.168.4.200",
		"godeep,omarchy,macos",
		"IMAGE=out/kernel",
		"TESTS=TestSMP,TestAIC",
		"DEPLOY_GOBOOT=1",
		"lower=kept",
		"1BAD=kept",
		"=kept",
	})
	wantPos := "192.168.4.200|godeep,omarchy,macos|lower=kept|1BAD=kept|=kept"
	if got := strings.Join(pos, "|"); got != wantPos {
		t.Fatalf("pos = %q, want %q", got, wantPos)
	}
	wantKV := "IMAGE|out/kernel|TESTS|TestSMP,TestAIC|DEPLOY_GOBOOT|1"
	if got := strings.Join(kv, "|"); got != wantKV {
		t.Fatalf("kv = %q, want %q", got, wantKV)
	}
}

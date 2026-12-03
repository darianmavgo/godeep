//go:build native

// Package native checks a native godeep boot on this Mac, after the fact:
// godeep runs alone on the machine, so nothing on the host can drive it
// live. It reads what the boot left behind (docs/Testing.md):
//
//	go test -tags native -v ./tests/native/                     /Volumes/GODEEPDATA/godeep/log.txt (make check-native)
//	go test -tags native -v ./tests/native/ -args -log=FILE     a saved dmesg, rtkit -o output, a USB stick's log.txt
//
// godeep/log.txt is written by logd to a writable FAT32 partition labelled
// GODEEPDATA: the SSD's once it starts (docs/mac/NativeMac.md Phase 1), or
// a USB stick with that label until then.
package native

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"godeep/drivers/apple/smc"
	"godeep/kernel/rtkit"
	"godeep/tests/target"
)

var logPath = flag.String("log", "/Volumes/GODEEPDATA/godeep/log.txt", "the native boot's kernel log")

var (
	logText string
	root    string
)

func TestMain(m *testing.M) {
	flag.Parse()
	b, err := os.ReadFile(*logPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tests/native: no native boot log at %s (%v).\n"+
			"Boot godeep with make native, then bring its log here: GODEEPDATA's godeep/log.txt once the SSD works,\n"+
			"a USB stick labelled GODEEPDATA, or -log=FILE with a saved dmesg (docs/Testing.md).\n", *logPath, err)
		os.Exit(1)
	}
	logText = string(b)
	if root, err = target.RepoRoot(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// TestNativeBootReport: the autorun's selftest, one subtest per guest
// test, as the boot reported it.
func TestNativeBootReport(t *testing.T) {
	results, ok := target.ParseSelftest(logText)
	if !ok {
		t.Fatalf("%s has no selftest report: did the boot reach the autorun's selftest (kernel/autorun.go)?", *logPath)
	}
	for _, r := range results {
		t.Run(r.Name, func(t *testing.T) {
			switch r.Status {
			case "FAIL":
				t.Fatal(r.Reason)
			case "SKIP":
				t.Skip(r.Reason)
			}
			if r.Reason != "" {
				t.Log(r.Reason)
			}
		})
	}
}

var (
	reFailed  = regexp.MustCompile(`(?m)^(?:\[\s*\d+\.\d+\]\s*)?(\S+): failed: (.*)$`)
	reRestart = regexp.MustCompile(`(?m)^(?:\[\s*\d+\.\d+\]\s*)?(\S+): restarting \((\d+) of (\d+)\): (.*)$`)
)

// TestNativeDrivers: every driver the device manager gave up on is a
// failure (kernel/dev logs "NAME: failed: ERR"); restarts that ended well
// are logged.
func TestNativeDrivers(t *testing.T) {
	failed := map[string]string{}
	for _, m := range reFailed.FindAllStringSubmatch(logText, -1) {
		failed[m[1]] = m[2]
	}
	restarts := map[string][]string{}
	for _, m := range reRestart.FindAllStringSubmatch(logText, -1) {
		restarts[m[1]] = append(restarts[m[1]], m[4])
	}
	names := map[string]bool{}
	for n := range failed {
		names[n] = true
	}
	for n := range restarts {
		names[n] = true
	}
	if len(names) == 0 {
		t.Log("no driver failed or restarted")
		return
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	for _, n := range sorted {
		t.Run(n, func(t *testing.T) {
			for _, r := range restarts[n] {
				t.Logf("restarted: %s", r)
			}
			if e, ok := failed[n]; ok {
				t.Fatalf("failed: %s", e)
			}
		})
	}
}

// godeep's device names → Linux's (the tools/linuxref rtkit file names).
var linuxName = map[string]string{"nvme0": "nvme", "dcp0": "dcp", "gpu0": "gpu", "isp0": "isp", "ane0": "ane"}

// TestNativeRTKit: each coprocessor whose mailbox was traced
// (godeep.rtkittrace) is compared with Linux's boot trace from Omarchy
// (testdata/linuxref/*/rtkit/NAME.boot.trace, newest capture), message by
// message (rtkit.CompareTraces).
func TestNativeRTKit(t *testing.T) {
	byDev := map[string][]string{}
	for _, l := range strings.Split(logText, "\n") {
		if i := strings.Index(l, ": mbox "); i > 0 {
			f := strings.Fields(l[:i])
			dev := f[len(f)-1]
			byDev[dev] = append(byDev[dev], l)
		}
	}
	if len(byDev) == 0 {
		t.Skip("no mailbox trace in the log: boot with make native BOOTARGS=godeep.rtkittrace")
	}
	for dev, lines := range byDev {
		t.Run(dev, func(t *testing.T) {
			name := dev
			if n, ok := linuxName[dev]; ok {
				name = n
			}
			refs, _ := filepath.Glob(filepath.Join(root, "testdata/linuxref/*/rtkit", name+".boot.trace"))
			if len(refs) == 0 {
				t.Skipf("no Linux boot trace for %s yet (docs/mac/UseOmarchy.md, make linuxref)", name)
			}
			sort.Strings(refs)
			ref := refs[len(refs)-1]
			lb, err := os.ReadFile(ref)
			if err != nil {
				t.Fatal(err)
			}
			le, err := rtkit.ParseTrace(strings.NewReader(string(lb)))
			if err != nil {
				t.Fatal(err)
			}
			ge, err := rtkit.ParseTrace(strings.NewReader(strings.Join(lines, "\n")))
			if err != nil {
				t.Fatal(err)
			}
			var app func() rtkit.AppDescriber
			if name == "smc" {
				app = smc.NewDescriber
			}
			report, same := rtkit.CompareTraces(le, ge, app)
			if !same {
				t.Fatalf("differs from Linux (%s):\n%s", ref, report)
			}
			t.Log(report)
		})
	}
}

//go:build omarchy && linux

// Package omarchy tests the Omarchy kit (tools/omarchy) and the Linux
// reference it produces, on Omarchy (Asahi Linux) on this Mac: a real
// machine, the same hardware godeep targets (docs/Testing.md,
// docs/mac/UseOmarchy.md). It runs on Omarchy from a clone of this repo,
// as root (the kit reads tracefs and debugfs):
//
//	sudo -E go test -tags omarchy -v ./tests/omarchy/    (make check-omarchy)
//
// Captures go to temporary directories, not GODEEPDATA.
package omarchy

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var root string

func TestMain(m *testing.M) {
	compat, err := os.ReadFile("/proc/device-tree/compatible")
	if err != nil || !strings.Contains(string(compat), "apple,t6000") {
		fmt.Fprintln(os.Stderr, "tests/omarchy: not Omarchy on the M1 Pro godeep targets (no apple,t6000 in /proc/device-tree/compatible)")
		os.Exit(1)
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "tests/omarchy: run as root (make check-omarchy): the kit reads tracefs and debugfs")
		os.Exit(1)
	}
	d, _ := os.Getwd()
	for ; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			break
		}
		if d == filepath.Dir(d) {
			fmt.Fprintln(os.Stderr, "tests/omarchy: no go.mod above the working directory")
			os.Exit(1)
		}
	}
	root = d
	os.Exit(m.Run())
}

// kit runs a kit script with GODEEPDATA_DIR pointing at data.
func kit(t *testing.T, data string, script string, args ...string) string {
	t.Helper()
	c := exec.Command("sh", append([]string{filepath.Join(root, "tools/omarchy", script)}, args...)...)
	c.Env = append(os.Environ(), "GODEEPDATA_DIR="+data)
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", script, args, err, out)
	}
	return string(out)
}

func linuxref(t *testing.T, args ...string) string {
	t.Helper()
	c := exec.Command("go", append([]string{"run", "./tools/linuxref"}, args...)...)
	c.Dir = root
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("linuxref %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestOmarchyMachine(t *testing.T) {
	b, _ := os.ReadFile("/proc/device-tree/compatible")
	c := strings.ReplaceAll(string(b), "\x00", " ")
	if !strings.Contains(c, "apple,j316s") {
		t.Errorf("not the J316s (14\" MacBook Pro): %s", c)
	}
	t.Log(c)
}

func TestOmarchySetupDryRun(t *testing.T) {
	out := kit(t, t.TempDir(), "setup.sh", "--dry-run")
	for _, want := range []string{"kernel:", "bootloader:"} {
		if !strings.Contains(out, want) {
			t.Errorf("setup.sh --dry-run says no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "bootloader: unknown") {
		t.Errorf("setup.sh doesn't know this bootloader: --boot-trace would need the arguments added by hand:\n%s", out)
	}
	t.Log(out)
}

// capture runs capture.sh into a temporary GODEEPDATA and returns its directory.
func capture(t *testing.T, tag string) string {
	t.Helper()
	data := t.TempDir()
	kit(t, data, "capture.sh", tag)
	dirs, _ := filepath.Glob(filepath.Join(data, "omarchy", "*-"+tag))
	if len(dirs) != 1 {
		t.Fatalf("capture.sh made %v", dirs)
	}
	return dirs[0]
}

// TestOmarchyCapture: a capture of this machine has what godeep's work
// needs, and linuxref imports it.
func TestOmarchyCapture(t *testing.T) {
	dir := capture(t, "gotest")
	for _, f := range []string{"MANIFEST", "dmesg.txt", "bindings.tsv", "interrupts-0.txt", "interrupts-1.txt", "fdt.dtb"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("capture lacks %s", f)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, "bindings.tsv"))
	if !strings.Contains(string(b), "apple,t6000-smc") || !strings.Contains(string(b), "macsmc") {
		t.Errorf("bindings.tsv doesn't show macsmc on the SMC:\n%.2000s", b)
	}
	to := t.TempDir()
	out := linuxref(t, "import", "-from", filepath.Dir(dir), "-to", to)
	if !strings.Contains(out, "imported") {
		t.Fatalf("linuxref import: %s", out)
	}
	t.Log(out)
}

// TestOmarchyTrace: trace.sh records RTKit traffic for a few seconds and
// every line parses.
func TestOmarchyTrace(t *testing.T) {
	data := t.TempDir()
	out := kit(t, data, "trace.sh", "gotest", "5")
	t.Log(out)
	dirs, _ := filepath.Glob(filepath.Join(data, "omarchy", "*-trace-gotest"))
	if len(dirs) != 1 {
		t.Fatalf("trace.sh made %v", dirs)
	}
	m, _ := os.ReadFile(filepath.Join(dirs[0], "MANIFEST"))
	if strings.Contains(string(m), "mode=dyndbg") {
		t.Skipf("the kernel can't be probed (MANIFEST:\n%s): only dynamic debug events, no raw messages", m)
	}
	t.Log(linuxref(t, "rtkit", dirs[0]))
	tr, _ := os.ReadFile(filepath.Join(dirs[0], "rtkit.trace"))
	if strings.Contains(string(m), "mailbox_api=soc") && !strings.Contains(string(tr), "mbox_tx:") {
		t.Errorf("no mbox_tx events in 5 s (lib.sh probes): the AP's own RTKit sends go unrecorded")
	}
}

// TestOmarchyBootTrace: with setup.sh --boot-trace in effect, the boot's
// trace has the SMC's and the SSD's handshakes (HELLO from the firmware).
func TestOmarchyBootTrace(t *testing.T) {
	cmd, _ := os.ReadFile("/proc/cmdline")
	if !strings.Contains(string(cmd), "godeep.capture=4") { // setup.sh MARK
		t.Skip("this boot has no current boot-time trace (godeep.capture=4): sudo sh tools/omarchy/setup.sh --undo, then --boot-trace, reboot, run again")
	}
	dir := capture(t, "boottrace")
	t.Log(linuxref(t, "rtkit", dir))
	for _, dev := range []string{"smc", "nvme"} {
		b, err := os.ReadFile(filepath.Join(dir, "rtkit", dev+".boot.trace"))
		if err != nil {
			t.Errorf("no %s boot trace: %v", dev, err)
			continue
		}
		if !strings.Contains(string(b), "< ep 0x00 0x001") { // management type 1: HELLO
			t.Errorf("%s's boot trace has no HELLO from the firmware:\n%.1000s", dev, b)
		}
		// the AP's side of the handshake, which only the mbox_tx probe sees
		// (lib.sh probes): before kit 2 no capture had it
		if !strings.Contains(string(b), "> ep 0x00 0x002") { // management type 2: HELLO reply
			t.Errorf("%s's boot trace has no HELLO reply from Linux: is the mbox_tx probe in kprobe_events.txt?\n%.1000s", dev, b)
		}
	}
}

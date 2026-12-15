//go:build parallels

// Package parallels tests godeep in the GoDeep VM on Parallels Desktop, a
// real environment (docs/Testing.md). It runs on the macOS host:
//
//	go test -tags parallels -v ./tests/parallels/               boot the VM, run everything (make check-parallels)
//	go test -tags parallels -v ./tests/parallels/ -args -reuse  use the VM that's already running
//	go test -tags parallels -run 'Selftest/TestSQLite' ./tests/parallels/ -args -reuse
//
// TestMain boots the VM with `make parallels LOOK=0 BOOTARGS=godeep.nodesktop`
// (the console shell on the serial port), then the tests drive it in
// order, over the serial console and ssh. The last test reboots it with
// godeep.native. Flags (after -args): -reuse, -look=false (skip the visual
// scenario), -native=false (skip the godeep.native reboot).
package parallels

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"godeep/tests/target"
	"godeep/tools/pdlook/look"
)

var (
	reuse     = flag.Bool("reuse", false, "use the running VM instead of booting a new image")
	doLook    = flag.Bool("look", true, "run the desktop visual scenario (tools/pdlook)")
	doNative  = flag.Bool("native", true, "reboot with godeep.native at the end and check its autorun")
	vm        = flag.String("vm", "GoDeep", "Parallels VM name")
	bootAfter = flag.Duration("boot", 120*time.Second, "how long to wait for the shell after starting the VM")
)

var (
	con   *target.Serial
	cores int
	root  string
	ssh   target.SSH
)

const step = 60 * time.Second // per serial step

func TestMain(m *testing.M) {
	flag.Parse()
	code := func() int {
		var err error
		if root, err = target.RepoRoot(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		os.Chdir(root)
		if _, err := exec.LookPath("prlctl"); err != nil {
			fmt.Fprintln(os.Stderr, "tests/parallels: no prlctl: these tests run on the Mac with Parallels Desktop (docs/Testing.md)")
			return 1
		}
		if !*reuse {
			if err := boot("godeep.nodesktop"); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}
		if cores, err = target.VMCPUs(*vm); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if con, err = target.DialSerial(filepath.Join(root, "bin/parallels/serial.sock"), *bootAfter); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer con.Close()
		if err := con.Prompt(*bootAfter); err != nil {
			fmt.Fprintln(os.Stderr, err, "\n"+con.Tail(2000))
			return 1
		}
		ssh = target.SSH{Key: filepath.Join(root, "bin/ssh/id_ed25519"), Known: filepath.Join(root, "bin/ssh/known_hosts")}
		return m.Run()
	}()
	os.Exit(code)
}

// boot builds the image and boots the VM with bootargs (make parallels).
func boot(bootargs string) error {
	c := exec.Command("make", "parallels", "LOOK=0", "BOOTARGS="+bootargs)
	c.Stdout, c.Stderr = os.Stderr, os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("make parallels: %v", err)
	}
	return nil
}

// run types cmd on the serial console and wants want in its output.
func run(t *testing.T, cmd, want string) string {
	t.Helper()
	out, err := con.Run(cmd, want, step)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// guestSSH is ssh to the VM's current address.
func guestSSH(t *testing.T) target.SSH {
	t.Helper()
	ip, err := target.VMIP(*vm)
	if err != nil {
		t.Fatal(err)
	}
	s := ssh
	s.IP = ip
	return s
}

func TestParallelsBoot(t *testing.T) {
	run(t, "cat proc:/version", "GOMAXPROCS="+strconv.Itoa(cores))
	run(t, "uptime", "up")
}

func TestParallelsCores(t *testing.T) {
	run(t, "lsdev cpus", strconv.Itoa(cores)+" cores")
}

// TestParallelsLoad: burn on every core keeps that many host cores busy
// (PD_LOAD, default cores - 0.5), measured from the host (ps).
func TestParallelsLoad(t *testing.T) {
	want := float64(cores) - 0.5
	if v, err := strconv.ParseFloat(os.Getenv("PD_LOAD"), 64); err == nil {
		want = v
	}
	pid := target.VMPID(*vm)
	if pid == "" {
		t.Fatalf("no prl_vm_app process for VM %q", *vm)
	}
	con.Send(fmt.Sprintf("burn %d 10", cores))
	time.Sleep(3 * time.Second)
	var sum float64
	for range 3 {
		sum += target.HostCores(pid)
		time.Sleep(1500 * time.Millisecond)
	}
	if avg := sum / 3; avg < want {
		t.Errorf("burn %d: the VM used %.2f host cores, want >= %.2f", cores, avg, want)
	} else {
		t.Logf("burn %d: %.2f host cores", cores, avg)
	}
	if !con.Expect("godeep$", step) {
		t.Fatalf("no prompt after burn\n%s", con.Tail(2000))
	}
	run(t, fmt.Sprintf("burn -tight %d 2", cores), "Miter/s")
}

func TestParallelsProfile(t *testing.T) {
	run(t, "pprof profile 2 > ram:/cpu.pb.gz", "")
	run(t, "ls ram:", "cpu.pb.gz")
}

func TestParallelsMemory(t *testing.T) {
	run(t, "mem", "heap in use")
}

func TestParallelsDisplay(t *testing.T) {
	run(t, "lsdev fbcon", "px")
	run(t, "lsdev gpu", "scanout")
}

// TestParallelsNetwork: DHCP from Parallels, the NIC passes traffic, and
// ssh reaches the shell from the host.
func TestParallelsNetwork(t *testing.T) {
	run(t, "ifconfig", "dhcp from")
	run(t, "lsdev net", "rx")
	s := guestSSH(t)
	var out []byte
	var err error
	for range 10 {
		if out, err = s.Run("cat proc:/version"); err == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil || !strings.Contains(string(out), "GOMAXPROCS="+strconv.Itoa(cores)) {
		t.Fatalf("ssh root@%s: %v: %s", s.IP, err, out)
	}
}

func TestParallelsFeatures(t *testing.T) {
	run(t, "enable", "smp")
}

// TestParallelsSelftest runs the in-guest suite (apps/sh/selftest.go) over
// ssh; each guest test is a subtest: go test -run Selftest/TestCores.
func TestParallelsSelftest(t *testing.T) {
	out, err := guestSSH(t).Run("selftest")
	results, ok := target.ParseSelftest(string(out))
	if !ok {
		t.Fatalf("no selftest report (%v):\n%s", err, out)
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

// TestParallelsDesktop starts a desktop with two terminals from the
// console (it must outlive ssh), checks its processes, and saves what
// Parallels shows.
func TestParallelsDesktop(t *testing.T) {
	run(t, "desktop -n 2 -t 15 &", "desktop (%")
	run(t, "ps", "term2")
	time.Sleep(2 * time.Second)
	p := filepath.Join(root, "bin/parallels/desktop.png")
	if err := target.Capture(*vm, p); err != nil {
		t.Fatal(err)
	}
	t.Logf("screenshot: %s", p)
	// let its -t run out, so the next test starts without it
	for end := time.Now().Add(40 * time.Second); ; time.Sleep(time.Second) {
		out := run(t, "ps", "")
		if !strings.Contains(out, "term1") {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the desktop didn't end after its 15 s:\n%s", out)
		}
	}
}

func TestParallelsHelp(t *testing.T) {
	run(t, "help", "wifi")
}

// TestParallelsLook plays tools/pdlook/scenarios/desktop.look and fails on
// every visual finding (the report says what and where).
func TestParallelsLook(t *testing.T) {
	if !*doLook {
		t.Skip("-look=false")
	}
	// The VM's serial socket takes one client: pdlook types on its own
	// connection (desktop -n 1 &), which Parallels doesn't deliver while
	// this suite holds one. Hand it over for the scenario, take it back after.
	con.Close()
	defer func() {
		var err error
		if con, err = target.DialSerial(filepath.Join(root, "bin/parallels/serial.sock"), *bootAfter); err == nil {
			err = con.Prompt(*bootAfter)
		}
		if err != nil {
			t.Errorf("serial console after the scenario: %v", err)
		}
	}()
	res, err := look.Run(look.Options{VM: *vm, Scenario: filepath.Join(root, "tools/pdlook/scenarios/desktop.look"),
		Out: filepath.Join(root, "bin/parallels/look"), Golden: filepath.Join(root, "tools/pdlook/golden"),
		Key: ssh.Key, Known: ssh.Known, Sock: filepath.Join(root, "bin/parallels/serial.sock")})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d shots; report: %s", res.Shots, res.Report)
	if res.StepErr != nil {
		t.Errorf("scenario stopped: %v", res.StepErr)
	}
	if res.Findings > 0 {
		t.Errorf("%d visual findings: read %s", res.Findings, res.Report)
	}
}

// TestParallelsNativeMode reboots with godeep.native (the Mac's boot
// policy: one core, the Mac's autorun, then the desktop) and checks that
// the autorun's selftest reached the kernel log. Last: it reboots the VM.
func TestParallelsNativeMode(t *testing.T) {
	if !*doNative {
		t.Skip("-native=false")
	}
	con.Close()
	if err := boot("godeep.native"); err != nil {
		t.Fatal(err)
	}
	s := guestSSH(t)
	if err := s.Wait(*bootAfter); err != nil {
		t.Fatal(err)
	}
	var log []byte
	var results []target.Result
	ok := false
	for end := time.Now().Add(90 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Second) {
		log, _ = s.Run("dmesg")
		if results, ok = target.ParseSelftest(string(log)); ok {
			break
		}
	}
	if !ok {
		t.Fatalf("the autorun's selftest never reached dmesg:\n%s", log)
	}
	for _, r := range results {
		if r.Status == "FAIL" {
			t.Errorf("%s: %s", r.Name, r.Reason)
		}
	}
	if out, _ := s.Run("cat proc:/version"); !strings.Contains(string(out), "GOMAXPROCS=1") {
		t.Errorf("godeep.native should boot on one core: %s", out)
	}
}

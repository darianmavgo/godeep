package sh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"strings"
	"time"

	"godeep/drivers/apple/ave"
	"godeep/kernel/dev"
	"godeep/kernel/gpu"
	"godeep/kernel/klog"
	"godeep/kernel/netdev"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
)

// selftest is the suite that runs inside a booted godeep. `go test` does
// not: cmd/go, the compiler, and a way to execute a second Go runtime are
// not in this tree. A test binary is its own kernel, so the only way to
// run one is to boot it (kexec), not to call it from this process.

type skipped struct{ reason string }

func (s skipped) Error() string { return s.reason }

func skipf(format string, args ...any) error {
	return skipped{fmt.Sprintf(format, args...)}
}

// passed is a pass that has something to say (measurements): printed
// under the PASS line, so it reaches the kernel log too.
type passed struct{ note string }

func (p passed) Error() string { return p.note }

// guestTest is one in-guest test. where says which real environment it is
// for (docs/Testing.md): "any" runs everywhere godeep boots, "parallels"
// only in the GoDeep VM, "mac" only natively on the Mac; elsewhere it is
// skipped with that reason. tests/parallels (make check-parallels) and tests/native
// (make check-native) read the report as go test subtests.
type guestTest struct {
	name  string
	where string // any, parallels, mac; asked: on the Mac, and only by name
	fn    func(ctx context.Context, env Env) error
}

// guestTarget is where this godeep runs: "mac" (board/applem1's Apple
// device tree), "parallels" (board/virt's tree) or "host" (the hosted
// build: no device tree).
func guestTarget(env Env) string {
	switch {
	case env.DeviceTree == nil:
		return "host"
	case env.DeviceTree.Compatible("apple,t6000") || env.DeviceTree.Compatible("apple,arm-platform"):
		return "mac"
	}
	return "parallels"
}

func selftestCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	tests := []guestTest{
		{"TestCores", "any", testCores},
		{"TestHeap", "any", testHeap},
		{"TestSpawn", "any", testSpawn},
		{"TestKill", "any", testKill},
		{"TestPing", "any", testPing},
		{"TestRAM", "any", testRAM},
		{"TestDevices", "any", testDevices},
		{"TestNet", "any", testNet},
		{"TestLoopback", "any", testLoopback},
		{"TestDisplay", "any", testDisplay},
		{"TestWiFi", "mac", testWiFi},
		{"TestBluetooth", "mac", testBluetooth},
		{"TestTailscale", "mac", testTailscale},
		{"TestDesktop", "any", testDesktop},
		{"TestSettings", "mac", testSettings},
		{"TestSMP", "any", testSMP},
		{"TestSMPStress", "any", testSMPStress},
		{"TestRTKit", "mac", testRTKit},
		{"TestAIC", "mac", deviceTest("godeep,wfe-idle")},
		{"TestAOP", "mac", deviceTest("apple,t6000-aop")},
		{"TestMic", "mac", deviceTest("apple,aop-audio")},
		{"TestSound", "mac", testSound},
		{"TestPageSound", "mac", testPageSound},
		{"TestPageFiles", "mac", testPageFiles},
		{"TestHeadphones", "mac", deviceTest("apple,j316-macaudio")},
		{"TestCPUFreq", "mac", deviceTest("godeep,cpufreq")},
		{"TestMemBW", "any", testMemBW},
		{"TestPMP", "mac", deviceTest("apple,t6000-pmp-v2")},
		{"TestProRes", "mac", deviceTest("apple,t6000-prores")},
		{"TestVP9", "any", testVP9},
		{"TestAVD", "mac", deviceTest("apple,t6000-avd")},
		{"TestAVE", "mac", deviceTest("apple,t6000-ave")},
		{"TestJPEG", "mac", deviceTests("apple,t6000-jpeg", 2)},
		{"TestScaler", "mac", deviceTest("apple,t6000-scaler")},
		{"TestVideo", "mac", testVideo},
		{"TestDCP", "mac", deviceTest("apple,t6000-dcp")},
		{"TestHDMI", "mac", deviceTest("godeep,dcpext-hdmi")},
		{"TestHDMISound", "mac", testHDMISound},
		{"TestCamera", "mac", deviceTest("apple,t6000-isp")},
		{"TestRecord", "mac", testRecord},
		{"TestEncoderWords", "asked", testEncoderWords},
		{"TestEncoderTune", "asked", testEncoderTune},
		{"TestUSBHeadset", "mac", testUSBHeadset},
		{"TestUSBLink", "mac", testUSBLink},
		{"TestAGX", "mac", testAGX},
		{"TestANE", "mac", deviceTest("apple,t6000-ane")},
		{"TestFiles", "any", testFiles},
		{"TestSQLite", "any", testSQLite},
		{"TestGoBuild", "any", testGoBuild},
		{"TestGoTest", "any", testGoTest},
		{"TestAgy", "asked", testAgy},
	}
	here := guestTarget(env)
	if len(args) == 1 && args[0] == "-list" {
		w := table(env.out())
		fmt.Fprintf(w, "TEST\tRUNS ON\n")
		for _, t := range tests {
			fmt.Fprintf(w, "%s\t%s\n", t.name, t.where)
		}
		fmt.Fprintf(w, "(this is %s)\n", here)
		return w.Flush()
	}
	var run []guestTest
	for _, t := range tests {
		if len(args) == 0 && t.where != "asked" || len(args) > 0 && containsAny(t.name, args) {
			run = append(run, t)
		}
	}
	if len(run) == 0 {
		return fmt.Errorf("no tests match %s", strings.Join(args, " "))
	}
	out := env.out()
	if env.Log != nil {
		// also into the kernel log (not mirrored to the console again), so
		// the results reach dmesg and godeep/log.txt on GODEEPDATA: a boot
		// that autoruns selftest reports itself without a photo
		out = io.MultiWriter(out, recorder{env.Log})
	}
	start := time.Now()
	failed := 0
	for _, t := range run {
		fmt.Fprintf(out, "=== RUN   %s\n", t.name)
		t0 := time.Now()
		var err error
		if t.where != "any" && t.where != here && !(t.where == "asked" && here == "mac") {
			err = skipf("for %s only (this is %s)", t.where, here)
		} else {
			err = t.fn(ctx, env)
		}
		d := time.Since(t0).Round(time.Millisecond)
		var skip skipped
		var pass passed
		switch {
		case errors.As(err, &pass):
			fmt.Fprintf(out, "--- PASS: %s (%s)\n    %s\n", t.name, d, strings.ReplaceAll(pass.note, "\n", "\n    "))
		case errors.As(err, &skip):
			fmt.Fprintf(out, "--- SKIP: %s (%s)\n    %s\n", t.name, d, skip.reason)
		case err != nil:
			failed++
			fmt.Fprintf(out, "--- FAIL: %s (%s)\n    %v\n", t.name, d, err)
		default:
			fmt.Fprintf(out, "--- PASS: %s (%s)\n", t.name, d)
		}
	}
	elapsed := time.Since(start).Round(time.Millisecond)
	if failed > 0 {
		fmt.Fprintf(out, "FAIL\nFAIL\tgodeep\t%s\n", elapsed)
		return fmt.Errorf("%d of %d tests failed", failed, len(run))
	}
	fmt.Fprintf(out, "PASS\nok\tgodeep\t%s\n", elapsed)
	return nil
}

func containsAny(name string, args []string) bool {
	for _, a := range args {
		if strings.Contains(name, a) {
			return true
		}
	}
	return false
}

func testCores(context.Context, Env) error {
	n := runtime.GOMAXPROCS(0)
	if n < 1 || n != runtime.NumCPU() {
		return fmt.Errorf("GOMAXPROCS=%d NumCPU=%d", n, runtime.NumCPU())
	}
	return nil
}

func testHeap(context.Context, Env) error {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	if m.HeapInuse == 0 || runtime.NumGoroutine() < 1 {
		return fmt.Errorf("heap %d goroutines %d", m.HeapInuse, runtime.NumGoroutine())
	}
	return nil
}

func testSpawn(ctx context.Context, env Env) error {
	if env.Table == nil {
		return skipf("no process table")
	}
	var buf strings.Builder
	child := env.Table.Spawn(ctx, 0, proc.Spec{
		Name:   "selftest-spawn",
		Stdout: &buf,
		Main: func(_ context.Context, p *proc.Proc) error {
			fmt.Fprint(p.Stdout, "ok")
			return nil
		},
	})
	if err := child.Wait(ctx); err != nil {
		return err
	}
	if buf.String() != "ok" {
		return fmt.Errorf("child wrote %q", buf.String())
	}
	return nil
}

func testKill(ctx context.Context, env Env) error {
	if env.Table == nil {
		return skipf("no process table")
	}
	child := env.Table.Spawn(ctx, 0, proc.Spec{
		Name: "selftest-kill",
		Main: func(ctx context.Context, _ *proc.Proc) error {
			<-ctx.Done()
			return ctx.Err()
		},
	})
	child.Kill()
	wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	err := child.Wait(wctx)
	if !errors.Is(err, proc.ErrKilled) && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("kill did not stop the process: %v", err)
	}
	return nil
}

func testPing(ctx context.Context, env Env) error {
	if env.Table == nil {
		return skipf("no process table")
	}
	child := env.Table.Spawn(ctx, 0, proc.Spec{
		Name: "selftest-ping",
		Main: func(ctx context.Context, p *proc.Proc) error {
			ch := make(chan int, 1)
			if !p.Go(func(ctx context.Context) {
				select {
				case ch <- 7:
				case <-ctx.Done():
				}
			}) {
				return errors.New("p.Go refused")
			}
			select {
			case n := <-ch:
				if n != 7 {
					return fmt.Errorf("got %d", n)
				}
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
	return child.Wait(ctx)
}

func testRAM(ctx context.Context, env Env) error {
	if env.FS == nil {
		return skipf("no filesystem")
	}
	vol, err := env.FS.Open(ctx, "ram")
	if err != nil {
		return skipf("no ram volume: %v", err)
	}
	w, ok := vol.(vfs.Writable)
	if !ok || !vfs.IsWritable(vol) {
		return skipf("ram is not writable")
	}
	const name = "selftest.txt"
	defer w.Remove(name)
	if err := w.WriteFile(name, []byte("godeep")); err != nil {
		return err
	}
	f, err := vol.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	if string(b) != "godeep" {
		return fmt.Errorf("read %q", b)
	}
	return nil
}

func testDevices(_ context.Context, env Env) error {
	if env.Dev == nil {
		return skipf("no device manager")
	}
	list := env.Dev.List()
	if len(list) == 0 {
		return skipf("no devices")
	}
	ready := 0
	for _, s := range list {
		if s.State == dev.Failed {
			return fmt.Errorf("%s: %v", s.Name, s.Err)
		}
		if s.State == dev.Ready {
			ready++
		}
	}
	if ready == 0 {
		return errors.New("no device is ready")
	}
	return nil
}

func testNet(_ context.Context, env Env) error {
	if env.Dev == nil {
		return skipf("no device manager")
	}
	found := false
	for _, s := range env.Dev.List() {
		if !strings.HasPrefix(s.Name, "net") {
			continue
		}
		found = true
		if s.State != dev.Ready {
			return fmt.Errorf("%s: %s", s.Name, s.State)
		}
		nic, ok := s.Service.(netdev.NIC)
		if !ok {
			return fmt.Errorf("%s: service is not a NIC", s.Name)
		}
		if nic.MAC() == ([6]byte{}) {
			return fmt.Errorf("%s: zero MAC", s.Name)
		}
	}
	if !found {
		return skipf("no net device")
	}
	return nil
}

func testDisplay(_ context.Context, env Env) error {
	if env.Dev == nil {
		return skipf("no device manager")
	}
	n := 0
	for _, s := range env.Dev.List() {
		d, ok := s.Service.(gpu.Display)
		if !ok {
			continue
		}
		n++
		if s.State != dev.Ready {
			return fmt.Errorf("%s: %s", s.Name, s.State)
		}
		sz := d.Size()
		if sz.X < 1 || sz.Y < 1 {
			return fmt.Errorf("%s: %dx%d", s.Name, sz.X, sz.Y)
		}
	}
	if n == 0 {
		return skipf("no display")
	}
	return nil
}

func testSMP(_ context.Context, env Env) error {
	var smp dev.Feature
	for _, f := range boardFeatures(env) {
		if f.Name() == "smp" {
			smp = f
		}
	}
	if smp == nil {
		return skipf("no smp feature")
	}
	if smp.State() == "" {
		return errors.New("smp feature has an empty state")
	}
	return nil
}

// rtkitCompatibles are the Mac drivers that start an RTKit coprocessor at
// boot (the held-back ones, dcp/agx/isp/ane, are left out: off until
// `enable`).
var rtkitCompatibles = map[string]bool{
	"apple,t6000-smc":       true, // power, battery, lid, RTC
	"apple,t6000-nvme-ans2": true, // the internal SSD
	"apple,t6000-sio":       true,
}

// testRTKit fails unless every RTKit coprocessor driver is ready, and
// names each one that isn't with its error (which carries the mailbox's
// last messages: asc.Mailbox.Diag). Skips where there are none.
func testRTKit(_ context.Context, env Env) error {
	if env.Dev == nil {
		return skipf("no device manager")
	}
	var bad []string
	n := 0
	for _, s := range env.Dev.List() {
		if !rtkitCompatibles[s.Compatible] {
			continue
		}
		n++
		if s.State == dev.Ready {
			continue
		}
		msg := fmt.Sprintf("%s: %s", s.Name, s.State)
		if s.Err != nil {
			msg += ": " + s.Err.Error()
		}
		bad = append(bad, msg)
	}
	if n == 0 {
		return skipf("no RTKit coprocessors")
	}
	if len(bad) > 0 {
		return errors.New(strings.Join(bad, "\n    "))
	}
	return nil
}

// deviceTest runs the SelfTest of the device with this compatible. A device
// that is still starting gets a while; one that isn't there or failed is a
// failure, not a skip.
func deviceTest(compatible string) func(context.Context, Env) error {
	return func(ctx context.Context, env Env) error {
		if env.Dev == nil {
			return skipf("no device manager")
		}
		ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
		defer cancel()
		for {
			state := "not in the device list"
			for _, s := range env.Dev.List() {
				if s.Compatible != compatible {
					continue
				}
				if t, ok := s.Service.(dev.SelfTester); ok && s.State == dev.Ready {
					note, err := t.SelfTest(ctx)
					if err != nil && note != "" && !strings.Contains(err.Error(), note) {
						return fmt.Errorf("%w\n%s", err, note)
					}
					if err != nil {
						return err
					}
					return passed{note}
				}
				state = fmt.Sprintf("%v", s.State)
				if s.Err != nil {
					state += ": " + s.Err.Error()
				}
			}
			select {
			case <-time.After(200 * time.Millisecond):
			case <-ctx.Done():
				return fmt.Errorf("%s: %s", compatible, state)
			}
		}
	}
}

// testEncoderWords looks for an unknown setting of the H.264 encoder
// (drivers/apple/ave TestWords). It takes minutes.
func testEncoderWords(ctx context.Context, env Env) error {
	enc, ok := find[interface {
		TestWords(context.Context) (string, error)
	}](env)
	if !ok {
		return errors.New("no encoder")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	note, err := enc.TestWords(ctx)
	if err != nil {
		return fmt.Errorf("%w\n%s", err, note)
	}
	return passed{note}
}

// testEncoderTune encodes /Volumes/GODEEPDATA/godeep/tune.nv12 (1080p
// pictures, one after the other) with the settings drivers/apple/ave's Tune
// tries, into /Volumes/GODEEPDATA/godeep/tune/NAME.h264, for ffmpeg to
// measure on another system.
func testEncoderTune(ctx context.Context, env Env) error {
	enc, ok := find[interface {
		Tune(context.Context, []*ave.Picture, func(string, []byte) error) (string, error)
	}](env)
	if !ok {
		return errors.New("no encoder")
	}
	const w, h, dir = 1920, 1080, "/Volumes/GODEEPDATA/godeep/tune"
	vol, rel, err := openPath(ctx, env, dir+".nv12")
	if err != nil {
		return err
	}
	raw, err := fs.ReadFile(vol, rel)
	if err != nil {
		return err
	}
	var pics []*ave.Picture
	for size := w * h * 3 / 2; len(raw) >= size; raw = raw[size:] {
		pics = append(pics, &ave.Picture{Y: raw[:w*h], CbCr: raw[w*h : size], YStride: w, CStride: w})
	}
	out, rel, err := writable(ctx, env, dir)
	if err != nil {
		return err
	}
	_ = out.Mkdir(rel) // there already: fine
	note, err := enc.Tune(ctx, pics, func(name string, b []byte) error {
		f, err := out.Create(rel + "/" + name + ".h264")
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		return errors.Join(err, f.Close())
	})
	if err != nil {
		return err
	}
	return passed{fmt.Sprintf("%d pictures\n%s", len(pics), note)}
}

// deviceTests is deviceTest for n devices of one kind: each must pass.
func deviceTests(compatible string, n int) func(context.Context, Env) error {
	return func(ctx context.Context, env Env) error {
		if env.Dev == nil {
			return skipf("no device manager")
		}
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		notes, tested := "", map[string]bool{}
		for {
			state := ""
			for _, s := range env.Dev.List() {
				if s.Compatible != compatible || tested[s.Name] {
					continue
				}
				t, ok := s.Service.(dev.SelfTester)
				if !ok || s.State != dev.Ready {
					state += fmt.Sprintf(" %s %v", s.Name, s.State)
					if s.Err != nil {
						state += " (" + s.Err.Error() + ")"
					}
					continue
				}
				note, err := t.SelfTest(ctx)
				notes += s.Name + ": " + note + "\n"
				if err != nil {
					return fmt.Errorf("%s: %w\n%s", s.Name, err, notes)
				}
				if tested[s.Name] = true; len(tested) == n {
					return passed{strings.TrimSpace(notes)}
				}
			}
			select {
			case <-time.After(200 * time.Millisecond):
			case <-ctx.Done():
				return fmt.Errorf("%s: %d of %d passed;%s\n%s", compatible, len(tested), n, state, notes)
			}
		}
	}
}

// testAGX runs real compute shaders (nop + seq32) on gpu0 and verifies every
// output word on the CPU. Skips if gpu0 isn't enabled (e.g. godeep.noagx).
func testAGX(ctx context.Context, env Env) error {
	if env.Dev == nil {
		return skipf("no device manager")
	}
	found := false
	for _, s := range env.Dev.List() {
		if s.Name == "gpu0" {
			found = true
			break
		}
	}
	if !found {
		return skipf("gpu0 not present (disabled?)")
	}
	gctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	svc, err := env.Dev.Get(gctx, "gpu0")
	cancel()
	if err != nil {
		return fmt.Errorf("gpu0 not ready: %w", err)
	}
	g, ok := svc.(agxControl)
	if !ok {
		return fmt.Errorf("gpu0 is a %T, not the AGX driver", svc)
	}
	tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	note, err := g.SelfTest(tctx, 256)
	if err != nil {
		return err
	}
	return passed{note}
}

// recorder writes into the kernel log without echoing to the console.
type recorder struct{ l *klog.Log }

func (r recorder) Write(p []byte) (int, error) { r.l.Record(p); return len(p), nil }

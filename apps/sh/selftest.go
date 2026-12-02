package sh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"time"

	"godeep/kernel/dev"
	"godeep/kernel/gpu"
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

type guestTest struct {
	name string
	fn   func(ctx context.Context, env Env) error
}

func selftestCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	tests := []guestTest{
		{"TestCores", testCores},
		{"TestHeap", testHeap},
		{"TestSpawn", testSpawn},
		{"TestKill", testKill},
		{"TestPing", testPing},
		{"TestRAM", testRAM},
		{"TestDevices", testDevices},
		{"TestNet", testNet},
		{"TestDisplay", testDisplay},
		{"TestSMP", testSMP},
		{"TestSQLite", testSQLite},
	}
	var run []guestTest
	for _, t := range tests {
		if len(args) == 0 || containsAny(t.name, args) {
			run = append(run, t)
		}
	}
	if len(run) == 0 {
		return fmt.Errorf("no tests match %s", strings.Join(args, " "))
	}
	out := env.out()
	start := time.Now()
	failed := 0
	for _, t := range run {
		fmt.Fprintf(out, "=== RUN   %s\n", t.name)
		t0 := time.Now()
		err := t.fn(ctx, env)
		d := time.Since(t0).Round(time.Millisecond)
		var skip skipped
		switch {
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

package dev

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"godeep/kernel/proc"
)

var flakyRuns atomic.Int32

func init() {
	Register(Driver{Compatible: "test,base", Run: func(ctx context.Context, d *Device) error {
		time.Sleep(20 * time.Millisecond) // slow init
		d.Ready("base-service")
		<-ctx.Done()
		return nil
	}})
	Register(Driver{Compatible: "test,user", Run: func(ctx context.Context, d *Device) error {
		v, err := d.Lookup(ctx, "base")
		if err != nil {
			return err
		}
		d.Ready("user of " + v.(string))
		<-ctx.Done()
		return nil
	}})
	Register(Driver{Compatible: "test,flaky", Run: func(ctx context.Context, d *Device) error {
		if flakyRuns.Add(1) < 3 {
			d.Proc.Go(func(context.Context) { panic("driver bug") }) // crash in a driver goroutine
			<-ctx.Done()
			return nil
		}
		d.Ready("finally")
		<-ctx.Done()
		return nil
	}})
	Register(Driver{Compatible: "test,broken", Run: func(ctx context.Context, d *Device) error {
		return errors.New("hardware not responding")
	}})
	Register(Driver{Compatible: "test,probe", Run: func(ctx context.Context, d *Device) error {
		d.Ready([]string{"slot0"}) // probe-only: publish and exit
		return nil
	}})
}

func TestManager(t *testing.T) {
	flakyRuns.Store(0)
	tab := proc.NewTable()
	m := NewManager(tab, nil, nil)
	m.Backoff = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	m.Start(ctx, []Node{
		{Name: "user", Compatible: "test,user", Needs: []string{"base"}}, // listed before its dependency
		{Name: "base", Compatible: "test,base"},
		{Name: "flaky", Compatible: "test,flaky"},
		{Name: "broken", Compatible: "test,broken"},
		{Name: "probe", Compatible: "test,probe"},
		{Name: "dependent", Compatible: "test,user", Needs: []string{"broken"}},
		{Name: "mystery", Compatible: "acme,unknown"},
	})

	wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
	defer wcancel()
	if v, err := m.Get(wctx, "user"); err != nil || v != "user of base-service" {
		t.Fatalf("user: %v %v", v, err)
	}
	if v, err := m.Get(wctx, "flaky"); err != nil || v != "finally" {
		t.Fatalf("flaky: %v %v", v, err)
	}
	if _, err := m.Get(wctx, "broken"); err == nil || !strings.Contains(err.Error(), "not responding") {
		t.Fatalf("broken: %v", err)
	}
	if _, err := m.Get(wctx, "dependent"); err == nil || !strings.Contains(err.Error(), "dependency broken") {
		t.Fatalf("dependent: %v", err)
	}
	if _, err := m.Get(wctx, "mystery"); err == nil || !strings.Contains(err.Error(), "no driver") {
		t.Fatalf("mystery: %v", err)
	}
	if _, err := m.Get(wctx, "nope"); !errors.Is(err, ErrNoDevice) {
		t.Fatalf("nope: %v", err)
	}
	if v, err := m.Get(wctx, "probe"); err != nil || v.([]string)[0] != "slot0" {
		t.Fatalf("probe: %v %v", v, err)
	}

	byName := map[string]Status{}
	for _, s := range m.List() {
		byName[s.Name] = s
	}
	if s := byName["flaky"]; s.Restarts != 2 || s.State != Ready {
		t.Fatalf("flaky status: %+v", s)
	}
	if s := byName["broken"]; s.State != Failed || s.Restarts != 4 {
		t.Fatalf("broken status: %+v", s)
	}
	if s := byName["base"]; s.PID == 0 {
		t.Fatalf("base has no driver process: %+v", s)
	}

	cancel()
	grace, gc := context.WithTimeout(context.Background(), 2*time.Second)
	defer gc()
	if left := tab.Shutdown(grace); len(left) != 0 {
		t.Fatalf("processes left: %d", len(left))
	}
}

// A bus driver adds the devices it finds; their drivers start like boot-time
// ones, and a rescan doesn't duplicate them.
func TestAdd(t *testing.T) {
	Register(Driver{Compatible: "test,bus", Run: func(ctx context.Context, d *Device) error {
		for _, name := range []string{"child0", "child1", "child0"} {
			d.Add(Node{Name: name, Compatible: "test,child"})
		}
		d.Add(Node{Name: "orphan", Compatible: "test,nothing"})
		d.Ready(nil)
		<-ctx.Done()
		return nil
	}})
	Register(Driver{Compatible: "test,child", Run: func(ctx context.Context, d *Device) error {
		d.Ready(d.Name)
		<-ctx.Done()
		return nil
	}})
	m := NewManager(proc.NewTable(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx, []Node{{Name: "bus", Compatible: "test,bus"}})
	if _, err := m.Get(ctx, "bus"); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"child0", "child1"} {
		svc, err := m.Get(ctx, n)
		if err != nil || svc != n {
			t.Fatalf("%s: %v %v", n, svc, err)
		}
	}
	if _, err := m.Get(ctx, "orphan"); err == nil {
		t.Fatal("device without a driver reported ready")
	}
	if n := len(m.List()); n != 4 {
		t.Fatalf("%d devices, want 4", n)
	}
}

// A controller that restarts publishes what it finds again under the same
// names; followers see the new service.
func TestReplace(t *testing.T) {
	var publish atomic.Pointer[func(Node) bool]
	Register(Driver{Compatible: "test,ctl", Run: func(ctx context.Context, d *Device) error {
		f := d.Replace
		publish.Store(&f)
		d.Ready(nil)
		<-ctx.Done()
		return nil
	}})
	Register(Driver{Compatible: "test,nic", Run: func(ctx context.Context, d *Device) error {
		d.Ready(d.Config)
		<-ctx.Done()
		return nil
	}})
	Register(Driver{Compatible: "test,once", Run: func(ctx context.Context, d *Device) error {
		d.Ready(d.Config)
		return nil // finished, service stays
	}})
	m := NewManager(proc.NewTable(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx, []Node{{Name: "ctl", Compatible: "test,ctl"}})
	if _, err := m.Get(ctx, "ctl"); err != nil {
		t.Fatal(err)
	}
	pub := *publish.Load()
	wait := func(name string, want any) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			svc, err := m.Get(ctx, name)
			if err == nil && svc == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: got %v, %v; want %v", name, svc, err, want)
			}
			time.Sleep(time.Millisecond)
		}
	}
	for i := 0; i < 20; i++ {
		if !pub(Node{Name: "net0", Compatible: "test,nic", Config: i}) {
			t.Fatal("Replace refused")
		}
		wait("net0", i)
		if !pub(Node{Name: "once", Compatible: "test,once", Config: i}) {
			t.Fatal("Replace refused a finished device")
		}
		wait("once", i)
	}
	if pub(Node{Name: "net0", Compatible: "test,once"}) {
		t.Fatal("Replace took a device of another kind")
	}
	for _, s := range m.List() {
		if s.Name == "net0" && s.Restarts != 0 {
			t.Fatalf("replacements counted as restarts: %+v", s)
		}
	}
}

func TestLogFailuresAndLogf(t *testing.T) {
	var mu sync.Mutex
	var buf bytes.Buffer
	w := writerFunc(func(p []byte) (int, error) { mu.Lock(); defer mu.Unlock(); return buf.Write(p) })
	Register(Driver{Compatible: "test,logs", Run: func(ctx context.Context, d *Device) error {
		d.Logf("hello %d", 7)
		return errors.New("boom")
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := NewManager(proc.NewTable(), nil, nil)
	m.Backoff = time.Millisecond
	m.MaxRestarts = 1
	m.SetLog(w)
	m.Start(ctx, []Node{{Name: "logdev", Compatible: "test,logs"}})
	if _, err := m.Get(ctx, "logdev"); err == nil {
		t.Fatal("failing driver became ready")
	}
	mu.Lock()
	got := buf.String()
	mu.Unlock()
	for _, want := range []string{"logdev: hello 7\n", "logdev: restarting (1 of 1): boom\n", "logdev: failed: boom\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("log lacks %q:\n%s", want, got)
		}
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// A dependency that doesn't exist yet is waited for (Linux's deferred
// probe), and the driver starts once it's added and ready.
func TestNeedsAddedLater(t *testing.T) {
	m := NewManager(proc.NewTable(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx, []Node{{Name: "user", Compatible: "test,user", Needs: []string{"base"}}})
	time.Sleep(10 * time.Millisecond)
	for _, s := range m.List() {
		if s.Name == "user" && s.State != Waiting {
			t.Fatalf("user is %s before base exists, want waiting", s.State)
		}
	}
	if !m.add(Node{Name: "base", Compatible: "test,base"}) {
		t.Fatal("add base")
	}
	wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
	defer wcancel()
	svc, err := m.Get(wctx, "user")
	if err != nil || svc != "user of base-service" {
		t.Fatalf("user: %v %v", svc, err)
	}
}

// TestLogQueue: logging doesn't wait for a stuck console, a full queue says
// what it dropped, and what was queued when the driver ended is written.
func TestLogQueue(t *testing.T) {
	var mu sync.Mutex
	var buf bytes.Buffer
	stuck := make(chan struct{})
	w := writerFunc(func(p []byte) (int, error) { <-stuck; mu.Lock(); defer mu.Unlock(); return buf.Write(p) })
	logged := make(chan struct{})
	Register(Driver{Compatible: "test,logqueue", Run: func(ctx context.Context, d *Device) error {
		logf := d.LogQueue()
		for i := range 400 {
			logf("line %d", i)
		}
		close(logged)
		d.Ready(nil)
		<-ctx.Done()
		return nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := NewManager(proc.NewTable(), nil, nil)
	m.SetLog(w)
	m.Start(ctx, []Node{{Name: "q0", Compatible: "test,logqueue"}})
	select {
	case <-logged:
	case <-time.After(10 * time.Second):
		t.Fatal("LogQueue waited for the console")
	}
	cancel()
	close(stuck)
	var got string
	for range 1000 {
		mu.Lock()
		got = buf.String()
		mu.Unlock()
		if strings.Contains(got, "q0: line 255\n") && strings.Contains(got, "log lines dropped here)") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("queued lines lost:\n%s", got)
}

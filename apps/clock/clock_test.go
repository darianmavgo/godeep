package clock

import (
	"bytes"
	"context"
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget/material"

	"godeep/fs/memfs"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/settings"
)

func TestMonthGridMondayFirst(t *testing.T) {
	// December 2026: Dec 1 is a Tuesday -> offset 1 (Mon=0, Tue=1).
	grid := MonthGrid(2026, time.December)
	if len(grid) != 5 {
		t.Fatalf("Dec 2026 weeks = %d, want 5", len(grid))
	}
	if grid[0][0] != 0 || grid[0][1] != 1 {
		t.Fatalf("first week = %v, want [0 1 ...]", grid[0])
	}
	if grid[4][3] != 31 || grid[4][4] != 0 {
		t.Fatalf("last week = %v, want 31 on Thu", grid[4])
	}

	cal := FormatCalendar(2026, time.December, time.Date(2026, time.December, 27, 0, 0, 0, 0, time.UTC))
	if !strings.Contains(cal, "Mo Tu We Th Fr Sa Su\n") || !strings.Contains(cal, "31") {
		t.Fatalf("unexpected calendar:\n%s", cal)
	}
}

func TestStopwatchAndTimer(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

	var sw Stopwatch
	sw.Start(t0)
	if el := sw.Elapsed(t0.Add(1500 * time.Millisecond)); el != 1500*time.Millisecond {
		t.Fatalf("elapsed = %v", el)
	}
	lap := sw.Lap(t0.Add(2 * time.Second))
	if lap != 2*time.Second || len(sw.Laps()) != 1 {
		t.Fatalf("lap = %v, laps = %v", lap, sw.Laps())
	}
	sw.Stop(t0.Add(3 * time.Second))
	if el := sw.Elapsed(t0.Add(10 * time.Second)); el != 3*time.Second {
		t.Fatalf("stopped elapsed = %v, want 3s", el)
	}
	sw.Reset()
	if sw.Elapsed(t0.Add(11*time.Second)) != 0 || len(sw.Laps()) != 0 {
		t.Fatal("reset did not clear stopwatch")
	}

	tm := NewTimer(10 * time.Second)
	tm.Start(t0)
	if rem := tm.Remaining(t0.Add(4 * time.Second)); rem != 6*time.Second {
		t.Fatalf("remaining = %v, want 6s", rem)
	}
	tm.Pause(t0.Add(4 * time.Second))
	if rem := tm.Remaining(t0.Add(20 * time.Second)); rem != 6*time.Second {
		t.Fatalf("paused remaining = %v, want 6s", rem)
	}
	tm.Start(t0.Add(20 * time.Second))
	if !tm.Expired(t0.Add(26 * time.Second)) {
		t.Fatal("expected timer to be expired")
	}
	tm.Reset()
	if tm.Remaining(t0.Add(30*time.Second)) != 10*time.Second {
		t.Fatal("reset did not restore initial duration")
	}
}

func TestEventStorePersistenceAndCLI(t *testing.T) {
	ram := memfs.New("ram")
	ns := vfs.New(context.Background(), nil)
	ns.Mount("ram", ram)
	ctx := vfs.NewContext(context.Background(), ns)

	// Direct settings persistence round-trip.
	st := settings.Open(ram)
	es := NewEventStore(st)
	ev, err := es.Add(ctx, "2026-12-28", "Team Sync", "09:30")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if ev.ID != 1 {
		t.Fatalf("ID = %d, want 1", ev.ID)
	}

	es2 := NewEventStore(st)
	if err := es2.Load(ctx); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := es2.List(); len(got) != 1 || got[0].Title != "Team Sync" || got[0].Time != "09:30" {
		t.Fatalf("reloaded events = %+v", got)
	}

	// CLI: clock cal 2026-12
	var out bytes.Buffer
	p := &proc.Proc{Args: []string{"cal", "2026-12"}, Stdout: &out}
	if err := clockMain(ctx, p); err != nil {
		t.Fatalf("clock cal: %v", err)
	}
	if !strings.Contains(out.String(), "December 2026") {
		t.Fatalf("cal output:\n%s", out.String())
	}

	// CLI: clock event list & rm
	out.Reset()
	p.Args = []string{"event", "list"}
	if err := clockMain(ctx, p); err != nil {
		t.Fatalf("clock event list: %v", err)
	}
	if !strings.Contains(out.String(), "Team Sync") {
		t.Fatalf("event list output: %q", out.String())
	}

	out.Reset()
	p.Args = []string{"event", "rm", "1"}
	if err := clockMain(ctx, p); err != nil {
		t.Fatalf("clock event rm: %v", err)
	}

	// CLI: clock timer respects context cancellation
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	out.Reset()
	p.Args = []string{"timer", "5s"}
	if err := clockMain(cctx, p); err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestGioAppLayoutSmoke(t *testing.T) {
	th := material.NewTheme()
	app := NewGioApp(th, GioOptions{
		Now: func() time.Time { return time.Date(2026, 12, 27, 23, 0, 0, 0, time.UTC) },
	})
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Constraints: layout.Exact(image.Pt(640, 480)),
	}
	for _, tab := range []Tab{TabClock, TabTimerStopwatch, TabCalendar} {
		app.SetActiveTab(tab)
		ops.Reset()
		dims := app.Layout(gtx)
		if dims.Size.X <= 0 || dims.Size.Y <= 0 {
			t.Fatalf("tab %d produced empty dims: %v", tab, dims.Size)
		}
	}
}

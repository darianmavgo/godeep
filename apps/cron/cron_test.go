package cron

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/settings"
)

func TestParseAndMatches(t *testing.T) {
	sc, err := Parse("*/15 9-17 * * 1-5")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	// Monday 2026-12-28 09:30 -> matches
	if !sc.Matches(time.Date(2026, 12, 28, 9, 30, 0, 0, time.UTC)) {
		t.Fatal("expected Monday 09:30 to match")
	}
	// Sunday 2026-12-27 09:30 -> does not match
	if sc.Matches(time.Date(2026, 12, 27, 9, 30, 0, 0, time.UTC)) {
		t.Fatal("expected Sunday 09:30 not to match")
	}
	// Monday 09:31 -> does not match
	if sc.Matches(time.Date(2026, 12, 28, 9, 31, 0, 0, time.UTC)) {
		t.Fatal("expected 09:31 not to match */15")
	}

	// Aliases
	for _, alias := range []string{"@hourly", "@daily", "@weekly", "@monthly"} {
		if _, err := Parse(alias); err != nil {
			t.Fatalf("Parse(%q): %v", alias, err)
		}
	}

	// Step range A-B/N and comma list
	sc2, err := Parse("5-25/10,59 0 * * *")
	if err != nil {
		t.Fatalf("Parse step range: %v", err)
	}
	for _, m := range []int{5, 15, 25, 59} {
		if !sc2.Matches(time.Date(2026, 1, 1, 0, m, 0, 0, time.UTC)) {
			t.Fatalf("expected minute %d to match", m)
		}
	}
	if sc2.Matches(time.Date(2026, 1, 1, 0, 10, 0, 0, time.UTC)) {
		t.Fatal("minute 10 should not match 5-25/10,59")
	}

	// Invalid expressions
	for _, bad := range []string{"", "* * *", "60 * * * *", "*/0 * * * *", "5-2 * * * *"} {
		if _, err := Parse(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestNextAndLeapYear(t *testing.T) {
	// Feb 29 at 00:00 -> next leap year after 2026 is 2028-02-29 00:00
	sc, err := Parse("0 0 29 2 *")
	if err != nil {
		t.Fatalf("Parse leap: %v", err)
	}
	after := time.Date(2026, 12, 27, 23, 0, 0, 0, time.UTC)
	got := sc.Next(after)
	want := time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("Next leap = %v, want %v", got, want)
	}

	// @hourly
	hourly, _ := Parse("@hourly")
	gotH := hourly.Next(time.Date(2026, 12, 27, 14, 15, 0, 0, time.UTC))
	wantH := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	if !gotH.Equal(wantH) {
		t.Fatalf("@hourly Next = %v, want %v", gotH, wantH)
	}
}

func TestStorePersistenceAndCLI(t *testing.T) {
	ram := memfs.New("ram")
	ns := vfs.New(context.Background(), nil)
	ns.Mount("ram", ram)
	ctx := vfs.NewContext(context.Background(), ns)

	// Store persistence round-trip
	st := NewStore(settings.Open(ram))
	j, err := st.Add(ctx, "@daily", "echo backup")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if j.ID != 1 || !j.Enabled {
		t.Fatalf("unexpected job: %+v", j)
	}
	if ok, err := st.SetEnabled(ctx, 1, false); err != nil || !ok {
		t.Fatalf("SetEnabled: ok=%v err=%v", ok, err)
	}

	st2 := NewStore(settings.Open(ram))
	if err := st2.Load(ctx); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if list := st2.List(); len(list) != 1 || list[0].Enabled || list[0].Command != "echo backup" {
		t.Fatalf("reloaded jobs = %+v", list)
	}

	// CLI: list, next, rm
	var out bytes.Buffer
	p := &proc.Proc{Args: []string{"list"}, Stdout: &out}
	if err := cronMain(ctx, p); err != nil {
		t.Fatalf("cron list: %v", err)
	}
	if !strings.Contains(out.String(), "echo backup") || !strings.Contains(out.String(), "disabled") {
		t.Fatalf("cron list output: %q", out.String())
	}

	out.Reset()
	p.Args = []string{"next", "@hourly", "2"}
	if err := cronMain(ctx, p); err != nil {
		t.Fatalf("cron next: %v", err)
	}
	if lines := strings.Split(strings.TrimSpace(out.String()), "\n"); len(lines) != 2 {
		t.Fatalf("cron next expected 2 lines, got %q", out.String())
	}

	out.Reset()
	p.Args = []string{"rm", "1"}
	if err := cronMain(ctx, p); err != nil {
		t.Fatalf("cron rm: %v", err)
	}

	// Scheduler respects ctx.Done()
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := runScheduler(cctx, p, st2, 10*time.Millisecond); err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

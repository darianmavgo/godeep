package taskmgr

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"gioui.org/widget/material"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

func TestFilterAndSort(t *testing.T) {
	rows := []Row{
		{PID: 10, Name: "sshd", State: "running", Goroutines: 4, Killable: true},
		{PID: 2, Name: "initd", State: "running", Goroutines: 12, Killable: true},
		{PID: 5, Name: "calc", State: "exited", Goroutines: 1, Killable: false},
		{PID: -1, Name: "[go runtime]", State: "running", Goroutines: 3, Killable: false},
	}

	byPID := FilterAndSort(rows, "", SortByPID, false)
	if byPID[0].PID != -1 || byPID[1].PID != 2 || byPID[2].PID != 5 || byPID[3].PID != 10 {
		t.Fatalf("SortByPID asc = %+v", byPID)
	}

	byName := FilterAndSort(rows, "", SortByName, false)
	if byName[0].Name != "[go runtime]" || byName[1].Name != "calc" || byName[2].Name != "initd" || byName[3].Name != "sshd" {
		t.Fatalf("SortByName asc = %+v", byName)
	}

	byGorDesc := FilterAndSort(rows, "", SortByGoroutines, true)
	if byGorDesc[0].Name != "initd" || byGorDesc[1].Name != "sshd" || byGorDesc[2].Name != "[go runtime]" || byGorDesc[3].Name != "calc" {
		t.Fatalf("SortByGoroutines desc = %+v", byGorDesc)
	}

	filtered := FilterAndSort(rows, "SSH", SortByPID, false)
	if len(filtered) != 1 || filtered[0].Name != "sshd" {
		t.Fatalf("filter SSH = %+v", filtered)
	}

	byState := FilterAndSort(rows, "exited", SortByPID, false)
	if len(byState) != 1 || byState[0].PID != 5 {
		t.Fatalf("filter exited = %+v", byState)
	}

	byPIDStr := FilterAndSort(rows, "10", SortByPID, false)
	if len(byPIDStr) != 1 || byPIDStr[0].PID != 10 {
		t.Fatalf("filter 10 = %+v", byPIDStr)
	}
}

func TestFormatTable(t *testing.T) {
	rows := []Row{
		{PID: -1, Name: "[go runtime]", State: "running", Goroutines: 2},
		{PID: 1, Name: "initd", State: "running", Goroutines: 5},
	}
	var buf bytes.Buffer
	if err := FormatTable(&buf, rows); err != nil {
		t.Fatalf("FormatTable error: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"PID", "NAME", "STATE", "GOROUTINES", "[go runtime]", "initd"} {
		if !strings.Contains(out, want) {
			t.Errorf("FormatTable output missing %q:\n%s", want, out)
		}
	}
}

func TestProgRegistered(t *testing.T) {
	if _, ok := prog.Lookup("taskmgr"); !ok {
		t.Fatal("taskmgr program not registered via prog.Register")
	}
}

func TestRunCLI(t *testing.T) {
	table := proc.NewTable()
	var out bytes.Buffer
	p := table.Spawn(context.Background(), 0, proc.Spec{
		Name:   "taskmgr",
		Args:   []string{"--once", "--sort=goroutines", "--desc"},
		Stdout: &out,
		Main:   Run,
	})
	if err := p.Wait(context.Background()); err != nil {
		t.Fatalf("taskmgr Wait: %v", err)
	}
	if !strings.Contains(out.String(), "PID") || !strings.Contains(out.String(), "GOROUTINES") {
		t.Fatalf("unexpected CLI output:\n%s", out.String())
	}

	// Cancelled context returns immediately.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Run(ctx, &proc.Proc{Stdout: &bytes.Buffer{}}); err != context.Canceled {
		t.Fatalf("cancelled Run = %v, want context.Canceled", err)
	}

	// Invalid sort key returns error.
	if err := Run(context.Background(), &proc.Proc{
		Args:   []string{"--sort=bogus"},
		Stdout: &bytes.Buffer{},
	}); err == nil {
		t.Fatal("expected error for invalid --sort key")
	}
}

func TestGioAppLiveTableAndKill(t *testing.T) {
	table := proc.NewTable()
	started := make(chan struct{})
	worker := table.Spawn(context.Background(), 0, proc.Spec{
		Name:   "sleeper",
		Stdout: &bytes.Buffer{},
		Main: func(ctx context.Context, p *proc.Proc) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		},
	})
	<-started

	app := NewGioApp(material.NewTheme(), GioOptions{
		Table: table,
	})

	// Filter down to "sleeper" and verify it is selected and killable.
	app.SetFilter("sleeper")
	rows := app.Rows()
	if len(rows) != 1 || rows[0].PID != worker.PID || !rows[0].Killable {
		t.Fatalf("filtered rows = %+v, want single killable sleeper (pid %d)", rows, worker.PID)
	}

	if err := app.KillSelected(); err != nil {
		t.Fatalf("KillSelected failed: %v", err)
	}
	if !strings.Contains(app.Status(), "killed sleeper") {
		t.Errorf("unexpected status after kill: %q", app.Status())
	}

	// Wait for worker to observe cancellation.
	waitCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = worker.Wait(waitCtx)
	if waitCtx.Err() != nil {
		t.Fatal("worker did not exit after KillSelected")
	}

	// Verify non-killable row rejects KillSelected.
	app.SetFilter("")
	app.ToggleSort(SortByPID)
	for i, r := range app.Rows() {
		if !r.Killable {
			app.Select(i)
			if err := app.KillSelected(); err == nil {
				t.Fatalf("expected KillSelected error on non-killable row %+v", r)
			}
			break
		}
	}
}

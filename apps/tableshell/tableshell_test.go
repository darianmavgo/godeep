package tableshell

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestStoreStreamsAndHistory(t *testing.T) {
	ctx := context.Background()
	st, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if st.MaxBytes() != DefaultMaxBytes {
		t.Fatalf("default max bytes = %d, want %d (4 GiB)", st.MaxBytes(), DefaultMaxBytes)
	}

	if _, err := st.AppendRow(ctx, "s1", 1, StreamStdin, "echo hello"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendRow(ctx, "s1", 1, StreamStdout, "hello"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendRow(ctx, "s1", 2, StreamStdin, "badcmd"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendRow(ctx, "s1", 2, StreamStderr, "not found"); err != nil {
		t.Fatal(err)
	}

	// Default history returns stdin rows only.
	inRows, err := st.History(ctx, "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(inRows) != 2 || inRows[0].Content != "echo hello" || inRows[1].Content != "badcmd" {
		t.Fatalf("unexpected stdin history: %+v", inRows)
	}
	if inRows[0].Stream != StreamStdin {
		t.Fatalf("stream = %q, want %q", inRows[0].Stream, StreamStdin)
	}

	// Stream filter for stderr.
	errRows, err := st.History(ctx, StreamStderr, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(errRows) != 1 || errRows[0].Content != "not found" {
		t.Fatalf("unexpected stderr history: %+v", errRows)
	}

	// All streams.
	allRows, err := st.History(ctx, "all", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(allRows) != 4 {
		t.Fatalf("all rows = %d, want 4", len(allRows))
	}
}

func TestNestedTableAndCurrentView(t *testing.T) {
	ctx := context.Background()
	st, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	var out bytes.Buffer
	sh := New(Config{
		Store: st,
		Out:   &out,
		Exec: func(_ context.Context, line string, stdout, stderr io.Writer) error {
			switch line {
			case "top":
				fmt.Fprintln(stdout, "Tasks: 2 total")
				fmt.Fprintln(stdout, "PID   CPU   MEM   COMMAND")
				fmt.Fprintln(stdout, "1     0.1   12M   initd")
				fmt.Fprintln(stdout, "2     4.5   64M   tableshell")
			case "ls -la":
				fmt.Fprintln(stdout, "total 8")
				fmt.Fprintln(stdout, "drwxr-xr-x 2 root root 4096 Dec 12 17:00 docs")
				fmt.Fprintln(stdout, "-rw-r--r-- 1 root root 1024 Dec 12 17:01 README.md")
			default:
				fmt.Fprintln(stderr, "unknown command")
				return errors.New("unknown command")
			}
			return nil
		},
	})

	if err := sh.ExecuteLine(ctx, "top"); err != nil {
		t.Fatal(err)
	}
	cur := st.CurrentTable()
	if !strings.HasPrefix(cur, "ts_out_") {
		t.Fatalf("current table = %q, want ts_out_<id>", cur)
	}
	cols, rows, err := st.Query(ctx, "SELECT pid, command FROM current ORDER BY row_id")
	if err != nil {
		t.Fatal(err)
	}
	if len(cols) != 2 || len(rows) != 2 || rows[0][1] != "initd" || rows[1][1] != "tableshell" {
		t.Fatalf("unexpected top table query: cols=%v rows=%v", cols, rows)
	}

	// Run ls -la -> creates a new 1-level nested table and updates `current`.
	if err := sh.ExecuteLine(ctx, "ls -la"); err != nil {
		t.Fatal(err)
	}
	if st.CurrentTable() == cur {
		t.Fatalf("expected current table to update after ls -la")
	}
	_, lsRows, err := st.Query(ctx, "SELECT name, size FROM current ORDER BY row_id")
	if err != nil {
		t.Fatal(err)
	}
	if len(lsRows) != 2 || lsRows[0][0] != "docs" || lsRows[1][0] != "README.md" {
		t.Fatalf("unexpected ls -la table query: %v", lsRows)
	}

	// Verify 2 tables exist in ts_tables.
	tbls, err := st.ListTables(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tbls) != 2 {
		t.Fatalf("table count = %d, want 2", len(tbls))
	}
}

func TestLRUEvictionRecyclesSpace(t *testing.T) {
	ctx := context.Background()
	st, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Set a small limit to exercise LRU eviction deterministically.
	st.SetMaxBytes(512)

	for i := 0; i < 20; i++ {
		payload := fmt.Sprintf("cmd-%02d-%s", i, strings.Repeat("x", 40))
		if _, err := st.AppendRow(ctx, "s1", int64(i+1), StreamStdin, payload); err != nil {
			t.Fatal(err)
		}
	}

	stats, err := st.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.TotalBytes > 512 {
		t.Fatalf("TotalBytes = %d, exceeds LRU limit 512", stats.TotalBytes)
	}
	if stats.RowCount == 0 || stats.RowCount >= 20 {
		t.Fatalf("expected older rows to be evicted, got RowCount=%d", stats.RowCount)
	}
}

func TestCommandSchemaHeaderAndTabbing(t *testing.T) {
	reg := DefaultRegistry()

	// Without trailing space, no header yet.
	if _, ok := reg.MatchLine("git"); ok {
		t.Fatal("expected no match before trailing space")
	}

	// Typing "git " yields precreated header with SUBCOMMAND as first column.
	schema, ok := reg.MatchLine("git ")
	if !ok {
		t.Fatal("expected match for 'git '")
	}
	cols := schema.Columns()
	if len(cols) < 2 || !strings.HasPrefix(cols[0], "SUBCOMMAND") {
		t.Fatalf("unexpected columns: %v", cols)
	}
	if tok := schema.TabValue(0, 0); tok != "status" {
		t.Fatalf("col 0 tab 0 = %q, want status", tok)
	}
	if tok := schema.TabValue(1, 0); tok != "-m" {
		t.Fatalf("col 1 tab = %q, want -m", tok)
	}
	hdr := schema.RenderHeader(0)
	if !strings.Contains(hdr, "SUBCOMMAND") || !strings.Contains(hdr, "-m") {
		t.Fatalf("unexpected rendered header: %q", hdr)
	}
}

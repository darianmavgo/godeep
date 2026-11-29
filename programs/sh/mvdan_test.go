package sh

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
)

func TestMvdanDefaultShell(t *testing.T) {
	ctx := context.Background()
	ns := vfs.New(ctx, nil)
	ns.Mount("ram", memfs.New("ram"))

	var out bytes.Buffer
	env := Env{
		FS:  ns,
		Sh:  NewState(),
		Out: &out,
	}

	// 1. Variable persistence across interactive lines + arithmetic $((...)) + $(...).
	if err := runLine(ctx, env, nil, `X=40`); err != nil {
		t.Fatalf("assign X: %v", err)
	}
	if err := runLine(ctx, env, nil, `echo "ans=$((X + 2))"`); err != nil {
		t.Fatalf("echo arithmetic: %v", err)
	}
	if got := strings.TrimSpace(out.String()); got != "ans=42" {
		t.Fatalf("got %q, want %q", got, "ans=42")
	}

	// 2. Redirection (> and >>) into godeep's ram: VFS + reading back via cat builtin.
	out.Reset()
	if err := runLine(ctx, env, nil, `echo hello > ram:/greet.txt && echo world >> ram:/greet.txt`); err != nil {
		t.Fatalf("redirect to ram: %v", err)
	}
	if err := runLine(ctx, env, nil, `cat ram:/greet.txt`); err != nil {
		t.Fatalf("cat ram:/greet.txt: %v", err)
	}
	if got := strings.TrimSpace(out.String()); got != "hello\nworld" {
		t.Fatalf("cat output = %q, want %q", got, "hello\nworld")
	}
}

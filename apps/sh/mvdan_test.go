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

func TestMvdanNavigation(t *testing.T) {
	ctx := context.Background()
	ns := vfs.New(ctx, nil)
	ns.Mount("ram", memfs.New("ram"))
	ns.Mount("GODEEPDATA", memfs.New("GODEEPDATA"))

	var out bytes.Buffer
	env := Env{
		FS:  ns,
		Sh:  NewState(),
		Out: &out,
	}

	run := func(cmd string) string {
		t.Helper()
		out.Reset()
		if err := runLine(ctx, env, nil, cmd); err != nil {
			t.Fatalf("%q failed: %v (out=%q)", cmd, err, out.String())
		}
		return strings.TrimSpace(out.String())
	}

	if got := run("pwd"); got != "/Volumes/GODEEPDATA" {
		t.Fatalf("initial pwd = %q, want /Volumes/GODEEPDATA", got)
	}
	run("mkdir sub")
	run("cd sub")
	if got := run("pwd"); got != "/Volumes/GODEEPDATA/sub" {
		t.Fatalf("pwd after cd sub = %q, want /Volumes/GODEEPDATA/sub", got)
	}
	run("echo hi > hello.txt")
	if got := run("ls"); !strings.Contains(got, "hello.txt") {
		t.Fatalf("ls in sub = %q, want hello.txt", got)
	}
	if got := run("cat hello.txt"); got != "hi" {
		t.Fatalf("cat hello.txt = %q, want hi", got)
	}
	run("cd /Volumes")
	if got := run("pwd"); got != "/Volumes" {
		t.Fatalf("pwd after cd /Volumes = %q, want /Volumes", got)
	}
	if got := run("ls"); !strings.Contains(got, "GODEEPDATA/") {
		t.Fatalf("ls /Volumes = %q, want GODEEPDATA/", got)
	}
	run("cd /")
	if got := run("pwd"); got != "/" {
		t.Fatalf("pwd after cd / = %q, want /", got)
	}
	if got := run("ls -la"); !strings.Contains(got, "Volumes/") || !strings.Contains(got, "ram/") || strings.Contains(got, "GODEEPDATA/") {
		t.Fatalf("ls / = %q, want macOS root with Volumes/ and ram/ (and drives under /Volumes/)", got)
	}
	run("cd ram")
	if got := run("pwd"); got != "/ram" {
		t.Fatalf("pwd after cd ram = %q, want /ram", got)
	}
}

package sh

import (
	"bytes"
	"context"
	"io/fs"
	"strings"
	"testing"

	_ "godeep/apps/coreutils"
	"godeep/fs/memfs"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
)

func newPolishEnv(t *testing.T) (context.Context, Env, *memfs.FS, *bytes.Buffer) {
	t.Helper()
	ctx := context.Background()
	ns := vfs.New(ctx, nil)
	ram := memfs.New("ram")
	ns.Mount("ram", ram)
	var out bytes.Buffer
	env := Env{
		FS:    ns,
		Sh:    NewState(),
		Table: proc.NewTable(),
		Out:   &out,
	}
	return ctx, env, ram, &out
}

func TestMkdirP(t *testing.T) {
	ctx, env, ram, out := newPolishEnv(t)

	// Nested directory creation with -p (and no literal "-p" folder created).
	if err := runLine(ctx, env, nil, "mkdir -p /ram/a/b/c"); err != nil {
		t.Fatalf("mkdir -p /ram/a/b/c: %v", err)
	}
	if _, err := fs.Stat(ram, "-p"); err == nil {
		t.Fatal("mkdir -p created a literal '-p' directory")
	}
	if fi, err := fs.Stat(ram, "a/b/c"); err != nil || !fi.IsDir() {
		t.Fatalf("expected /ram/a/b/c to be a directory: fi=%v err=%v", fi, err)
	}

	// Idempotent re-run succeeds silently.
	out.Reset()
	if err := runLine(ctx, env, nil, "mkdir -p /ram/a/b/c"); err != nil {
		t.Fatalf("idempotent mkdir -p: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("idempotent mkdir -p printed %q, want empty", out.String())
	}

	// --parents and combined -pv flags.
	out.Reset()
	if err := runLine(ctx, env, nil, "mkdir --parents /ram/x/y/z"); err != nil {
		t.Fatalf("mkdir --parents: %v", err)
	}
	if fi, err := fs.Stat(ram, "x/y/z"); err != nil || !fi.IsDir() {
		t.Fatalf("expected /ram/x/y/z dir: %v", err)
	}

	out.Reset()
	if err := runLine(ctx, env, nil, "mkdir -pv /ram/v1/v2"); err != nil {
		t.Fatalf("mkdir -pv: %v", err)
	}
	if fi, err := fs.Stat(ram, "v1/v2"); err != nil || !fi.IsDir() {
		t.Fatalf("expected /ram/v1/v2 dir: %v", err)
	}
	if !strings.Contains(out.String(), "v1") || !strings.Contains(out.String(), "v1/v2") {
		t.Fatalf("mkdir -pv output = %q, want v1 and v1/v2", out.String())
	}

	// Fails if a path component is an existing regular file.
	if err := ram.WriteFile("plain.txt", []byte("hi\n")); err != nil {
		t.Fatal(err)
	}
	if err := runLine(ctx, env, nil, "mkdir -p /ram/plain.txt/sub"); err == nil {
		t.Fatal("mkdir -p through a regular file succeeded, want error")
	}
}

func TestWhich(t *testing.T) {
	ctx, env, _, out := newPolishEnv(t)

	// Shell builtin (godeep builtin).
	out.Reset()
	if err := runLine(ctx, env, nil, "which mkdir"); err != nil {
		t.Fatalf("which mkdir: %v", err)
	}
	if got := strings.TrimSpace(out.String()); !strings.Contains(got, "mkdir") || !strings.Contains(got, "builtin") {
		t.Fatalf("which mkdir = %q, want builtin", got)
	}

	// POSIX/mvdan shell builtin.
	out.Reset()
	if err := runLine(ctx, env, nil, "which cd"); err != nil {
		t.Fatalf("which cd: %v", err)
	}
	if got := strings.TrimSpace(out.String()); !strings.Contains(got, "cd") || !strings.Contains(got, "builtin") {
		t.Fatalf("which cd = %q, want builtin", got)
	}

	// Registered GoDeep program (prog.Lookup).
	out.Reset()
	if err := runLine(ctx, env, nil, "which grep"); err != nil {
		t.Fatalf("which grep: %v", err)
	}
	if got := strings.TrimSpace(out.String()); !strings.Contains(got, "grep") || !strings.Contains(got, "program") {
		t.Fatalf("which grep = %q, want godeep program", got)
	}

	// Missing command returns exit status 1.
	out.Reset()
	err := runLine(ctx, env, nil, "which definitely_not_a_command_xyz")
	if exitStatus(err) != 1 {
		t.Fatalf("which missing: err=%v (status %d), want status 1", err, exitStatus(err))
	}

	// Mixed found + missing still prints found and returns exit status 1.
	out.Reset()
	err = runLine(ctx, env, nil, "which -a mkdir definitely_not_a_command_xyz")
	if exitStatus(err) != 1 {
		t.Fatalf("which mixed: err=%v (status %d), want status 1", err, exitStatus(err))
	}
	if !strings.Contains(out.String(), "mkdir") {
		t.Fatalf("which mixed output = %q, want mkdir", out.String())
	}
}

func TestGrepPOSIXFlags(t *testing.T) {
	ctx, env, ram, out := newPolishEnv(t)

	sample := "alpha one\nBeta TWO\ngamma 3\nDELTA four\nalpha 5\n"
	if err := ram.WriteFile("sample.txt", []byte(sample)); err != nil {
		t.Fatal(err)
	}
	if err := ram.WriteFile("other.txt", []byte("nothing here\nbeta match\n")); err != nil {
		t.Fatal(err)
	}

	run := func(cmd string) string {
		t.Helper()
		out.Reset()
		if err := runLine(ctx, env, nil, cmd); err != nil {
			t.Fatalf("%q failed: %v (out=%q)", cmd, err, out.String())
		}
		return out.String()
	}

	// -E extended regex (alternation + quantifier) over stdin.
	got := run(`cat /ram/sample.txt | grep -E 'alpha|gamma'`)
	if got != "alpha one\ngamma 3\nalpha 5\n" {
		t.Fatalf("grep -E = %q", got)
	}

	// Combined -Ei (extended + case-insensitive) and -n (line numbers).
	got = run(`cat /ram/sample.txt | grep -Ein 'beta|delta'`)
	if got != "2:Beta TWO\n4:DELTA four\n" {
		t.Fatalf("grep -Ein = %q", got)
	}

	// -v (invert match) + -c (count).
	got = run(`cat /ram/sample.txt | grep -vc alpha`)
	if got != "3\n" {
		t.Fatalf("grep -vc = %q", got)
	}

	// -q (quiet): matches -> exit 0, no output; no match -> exit 1, no output.
	out.Reset()
	if err := runLine(ctx, env, nil, `cat /ram/sample.txt | grep -qE 'gamma [0-9]+'`); err != nil {
		t.Fatalf("grep -qE match: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("grep -qE printed %q, want empty", out.String())
	}

	out.Reset()
	err := runLine(ctx, env, nil, `cat /ram/sample.txt | grep -qE 'no_such_pattern'`)
	if exitStatus(err) != 1 {
		t.Fatalf("grep -qE miss: err=%v (status %d), want status 1", err, exitStatus(err))
	}
	if out.Len() != 0 {
		t.Fatalf("grep -qE miss printed %q, want empty", out.String())
	}

	// -l (files with matches) across VFS files.
	got = run(`grep -li beta /ram/sample.txt /ram/other.txt`)
	if got != "/ram/sample.txt\n/ram/other.txt\n" {
		t.Fatalf("grep -li files = %q", got)
	}

	// Direct file argument with -n.
	got = run(`grep -n 'gamma' /ram/sample.txt`)
	if got != "3:gamma 3\n" {
		t.Fatalf("grep -n file = %q", got)
	}
}

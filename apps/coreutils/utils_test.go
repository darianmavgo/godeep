package coreutils

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
)

func testCtxAndProc(t *testing.T, args []string, stdin string) (context.Context, *proc.Proc, *bytes.Buffer, *memfs.FS) {
	t.Helper()
	ram := memfs.New("ram")
	ns := vfs.New(context.Background(), nil)
	ns.Mount("ram", ram)
	ctx := vfs.NewContext(context.Background(), ns)
	var out bytes.Buffer
	p := &proc.Proc{
		Args:   args,
		Dir:    "/ram",
		Stdin:  strings.NewReader(stdin),
		Stdout: &out,
	}
	return ctx, p, &out, ram
}

func TestCutFieldsAndChars(t *testing.T) {
	ctx, p, out, _ := testCtxAndProc(t, []string{"-d", ":", "-f", "1,3"}, "root:x:0:0\ndaemon:x:1:1\nnocolon\n")
	if err := cutProg(ctx, p); err != nil {
		t.Fatalf("cut -d: -f1,3: %v", err)
	}
	want := "root:0\ndaemon:1\nnocolon\n"
	if out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}

	ctx, p, out, _ = testCtxAndProc(t, []string{"-d", ":", "-s", "-f", "2-"}, "a:b:c\nnocolon\n")
	if err := cutProg(ctx, p); err != nil {
		t.Fatalf("cut -s -f2-: %v", err)
	}
	if out.String() != "b:c\n" {
		t.Fatalf("got %q, want %q", out.String(), "b:c\n")
	}

	ctx, p, out, _ = testCtxAndProc(t, []string{"-c", "1-3,6"}, "abcdefg\n")
	if err := cutProg(ctx, p); err != nil {
		t.Fatalf("cut -c: %v", err)
	}
	if out.String() != "abcf\n" {
		t.Fatalf("got %q, want %q", out.String(), "abcf\n")
	}
}

func TestTrTranslateDeleteSqueeze(t *testing.T) {
	ctx, p, out, _ := testCtxAndProc(t, []string{"a-z", "A-Z"}, "hello 123\n")
	if err := trProg(ctx, p); err != nil {
		t.Fatalf("tr a-z A-Z: %v", err)
	}
	if out.String() != "HELLO 123\n" {
		t.Fatalf("got %q, want %q", out.String(), "HELLO 123\n")
	}

	ctx, p, out, _ = testCtxAndProc(t, []string{"-d", "[:digit:]"}, "a1b2c3\n")
	if err := trProg(ctx, p); err != nil {
		t.Fatalf("tr -d [:digit:]: %v", err)
	}
	if out.String() != "abc\n" {
		t.Fatalf("got %q, want %q", out.String(), "abc\n")
	}

	ctx, p, out, _ = testCtxAndProc(t, []string{"-s", " "}, "a   b    c\n")
	if err := trProg(ctx, p); err != nil {
		t.Fatalf("tr -s ' ': %v", err)
	}
	if out.String() != "a b c\n" {
		t.Fatalf("got %q, want %q", out.String(), "a b c\n")
	}
}

func TestDiffUnifiedAndBrief(t *testing.T) {
	ctx, p, out, ram := testCtxAndProc(t, []string{"-u", "a.txt", "b.txt"}, "")
	if err := ram.WriteFile("a.txt", []byte("one\ntwo\nthree\n")); err != nil {
		t.Fatal(err)
	}
	if err := ram.WriteFile("b.txt", []byte("one\nTWO\nthree\n")); err != nil {
		t.Fatal(err)
	}
	err := diffProg(ctx, p)
	var exitErr exitStatusErr
	if !errors.As(err, &exitErr) || exitErr.ExitStatus() != 1 {
		t.Fatalf("expected exit status 1, got %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "--- a.txt\n+++ b.txt\n") || !strings.Contains(got, "-two\n+TWO\n") {
		t.Fatalf("unexpected diff output:\n%s", got)
	}

	// Identical files return nil.
	ctx, p, out, ram = testCtxAndProc(t, []string{"a.txt", "a.txt"}, "")
	_ = ram.WriteFile("a.txt", []byte("same\n"))
	if err := diffProg(ctx, p); err != nil {
		t.Fatalf("identical files should return nil, got %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("expected empty output for identical files, got %q", out.String())
	}

	// Brief mode.
	ctx, p, out, ram = testCtxAndProc(t, []string{"-q", "a.txt", "b.txt"}, "")
	_ = ram.WriteFile("a.txt", []byte("x\n"))
	_ = ram.WriteFile("b.txt", []byte("y\n"))
	err = diffProg(ctx, p)
	if !errors.As(err, &exitErr) || exitErr.ExitStatus() != 1 {
		t.Fatalf("expected exit status 1, got %v", err)
	}
	if out.String() != "Files a.txt and b.txt differ\n" {
		t.Fatalf("got %q", out.String())
	}
}

func TestTouchCreateAndPreserve(t *testing.T) {
	ctx, p, _, ram := testCtxAndProc(t, []string{"new.txt", "existing.txt"}, "")
	if err := ram.WriteFile("existing.txt", []byte("keep")); err != nil {
		t.Fatal(err)
	}
	if err := touchProg(ctx, p); err != nil {
		t.Fatalf("touch: %v", err)
	}
	if _, err := fs.Stat(ram, "new.txt"); err != nil {
		t.Fatalf("expected new.txt to exist: %v", err)
	}
	data, err := fs.ReadFile(ram, "existing.txt")
	if err != nil || string(data) != "keep" {
		t.Fatalf("existing.txt should be preserved, got %q err=%v", data, err)
	}

	// -c does not create missing files.
	ctx, p, _, ram = testCtxAndProc(t, []string{"-c", "missing.txt"}, "")
	if err := touchProg(ctx, p); err != nil {
		t.Fatalf("touch -c: %v", err)
	}
	if _, err := fs.Stat(ram, "missing.txt"); err == nil {
		t.Fatal("touch -c should not create missing.txt")
	}
}

func TestDuSummaryAndBytes(t *testing.T) {
	ctx, p, out, ram := testCtxAndProc(t, []string{"-b", "-s", "/ram/sub"}, "")
	if err := ram.Mkdir("sub"); err != nil {
		t.Fatal(err)
	}
	if err := ram.WriteFile("sub/a.txt", []byte("12345")); err != nil {
		t.Fatal(err)
	}
	if err := ram.WriteFile("sub/b.txt", []byte("6789012345")); err != nil {
		t.Fatal(err)
	}
	if err := duProg(ctx, p); err != nil {
		t.Fatalf("du -b -s: %v", err)
	}
	want := "15\t/ram/sub\n"
	if out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}

	ctx, p, out, ram = testCtxAndProc(t, []string{"-h", "/ram/big.bin"}, "")
	if err := ram.WriteFile("big.bin", make([]byte, 2048)); err != nil {
		t.Fatal(err)
	}
	if err := duProg(ctx, p); err != nil {
		t.Fatalf("du -h: %v", err)
	}
	if out.String() != "2.0K\t/ram/big.bin\n" {
		t.Fatalf("got %q, want %q", out.String(), "2.0K\t/ram/big.bin\n")
	}
}

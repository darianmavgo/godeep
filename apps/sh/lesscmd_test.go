package sh

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
)

func TestLessNonTTYPassthroughAndHelp(t *testing.T) {
	ns := vfs.New(context.Background(), nil)
	m := memfs.New("ram")
	if err := m.WriteFile("hello.txt", []byte("one\ntwo\nthree\n")); err != nil {
		t.Fatal(err)
	}
	ns.Mount("ram", m)

	var out bytes.Buffer
	env := Env{FS: ns, Out: &out}

	// File passthrough when stdout is not a TTY.
	if err := lessCmd(context.Background(), env, nil, []string{"ram:hello.txt"}); err != nil {
		t.Fatalf("lessCmd file: %v", err)
	}
	if out.String() != "one\ntwo\nthree\n" {
		t.Fatalf("got %q", out.String())
	}

	// Stdin passthrough when piped.
	out.Reset()
	env.In = strings.NewReader("piped line\n")
	if err := lessCmd(context.Background(), env, nil, nil); err != nil {
		t.Fatalf("lessCmd stdin: %v", err)
	}
	if out.String() != "piped line\n" {
		t.Fatalf("got %q", out.String())
	}

	// --help prints usage.
	out.Reset()
	env.In = nil
	if err := lessCmd(context.Background(), env, nil, []string{"--help"}); err != nil {
		t.Fatalf("lessCmd --help: %v", err)
	}
	if !strings.Contains(out.String(), "usage: less") {
		t.Fatalf("expected usage text, got %q", out.String())
	}

	// Missing filename without stdin returns error.
	if err := lessCmd(context.Background(), env, nil, nil); err == nil {
		t.Fatalf("expected error for missing filename")
	}
}

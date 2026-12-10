// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package fresh_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"cmd/internal/fresh"
)

const hello = `package main

import (
	"fmt"
	"strings"
)

var m = map[string]int{"a": 1}

func main() { fmt.Println(strings.ToUpper("hello"), m) }
`

// TestBuild builds a program three times in one process, with the go
// command and its tools in-process and an empty build cache each time
// (so the standard library it needs, assembly included, is compiled and
// linked in-process every time), and compares each with the go
// command's own build, byte for byte.
func TestBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the standard library three times")
	}
	goroot := os.Getenv("GOROOT")
	if goroot == "" {
		t.Skip("GOROOT is not set")
	}
	gocmd := filepath.Join(goroot, "bin", "go")
	dir := t.TempDir()
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module hello\n\ngo 1.27\n")
	write("hello.go", hello)
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOFLAGS", "")

	goinproc := filepath.Join(t.TempDir(), "goinproc")
	cmd := exec.Command(gocmd, "build", "-ldflags=-fresh="+fresh.GoCommand, "-o", goinproc, "cmd/go/inproc/internal/goinproc")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building goinproc: %v\n%s", err, out)
	}

	want := filepath.Join(dir, "exec.bin")
	cmd = exec.Command(gocmd, "build", "-trimpath", "-o", want, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOCACHE="+t.TempDir())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	const runs = 3
	var args []string
	for i := range runs {
		if i > 0 {
			args = append(args, "--")
		}
		args = append(args, "build", "-trimpath", "-o", fmt.Sprintf("inproc%d.bin", i), ".")
	}
	cmd = exec.Command(goinproc, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOINPROC_CACHE="+t.TempDir())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("goinproc: %v\n%s", err, out)
	}
	a, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	for i := range runs {
		got := filepath.Join(dir, fmt.Sprintf("inproc%d.bin", i))
		b, err := os.ReadFile(got)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a, b) {
			t.Errorf("run %d: in-process build differs from the go command's (%d vs %d bytes)", i+1, len(b), len(a))
			continue
		}
		out, err := exec.Command(got).Output()
		if err != nil || strings.TrimSpace(string(out)) != "HELLO map[a:1]" {
			t.Errorf("run %d: %s: %q, %v", i+1, got, out, err)
		}
	}
}

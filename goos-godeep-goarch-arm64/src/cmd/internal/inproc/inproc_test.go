// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package inproc_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	_ "cmd/asm/inproc"
	_ "cmd/compile/inproc"
	"cmd/go/invoke"
	"cmd/internal/inproc"
	_ "cmd/link/inproc"
)

const hello = `package main

import (
	"fmt"
	"strings"
)

var m = map[string]int{"a": 1}

func main() { fmt.Println(strings.ToUpper("hello"), m) }
`

type exitCode int

// goMain runs the go command in this process, its tools in-process too.
func goMain(t *testing.T, args ...string) (code int) {
	t.Helper()
	prev := os.ExitHook
	os.ExitHook = func(c int) { panic(exitCode(c)) }
	defer func() {
		os.ExitHook = prev
		if r := recover(); r != nil {
			c, ok := r.(exitCode)
			if !ok {
				panic(r)
			}
			code = int(c)
		}
	}()
	invoke.Main(append([]string{"go"}, args...))
	return 0
}

// TestBuild builds a program with the go command and its tools in this
// process, from an empty build cache (so the standard library it needs,
// assembly included, is compiled and linked in-process), and compares it
// with the go command's own build, byte for byte.
func TestBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the standard library")
	}
	for _, tool := range []string{"compile", "asm", "link"} {
		if !inproc.Registered(tool) {
			t.Fatalf("%s is not registered", tool)
		}
	}
	goroot := os.Getenv("GOROOT")
	if goroot == "" {
		t.Skip("GOROOT is not set")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module hello\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hello.go"), []byte(hello), 0o644); err != nil {
		t.Fatal(err)
	}
	// The go command reads some of its environment when its packages
	// start (CGO_ENABLED into its build context): both builds get the
	// test's own.
	t.Setenv("GOTOOLCHAIN", "local")

	want := filepath.Join(dir, "exec.bin")
	cmd := exec.Command(filepath.Join(goroot, "bin", "go"), "build", "-trimpath", "-o", want, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOCACHE="+t.TempDir())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	for run := 1; run <= 2; run++ {
		got := filepath.Join(dir, fmt.Sprintf("inproc%d.bin", run))
		t.Setenv("GOCACHE", t.TempDir())
		t.Chdir(dir)
		args := []string{"build", "-trimpath", "-o", got}
		if os.Getenv("INPROC_X") != "" {
			args = append(args, "-x")
		}
		if code := goMain(t, append(args, ".")...); code != 0 {
			t.Fatalf("run %d: go build in-process: exit status %d", run, code)
		}
		a, err := os.ReadFile(want)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(got)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a, b) {
			t.Fatalf("run %d: in-process build differs from exec build (%d vs %d bytes)", run, len(b), len(a))
		}
		out, err := exec.Command(got).Output()
		if err != nil || string(out) != "HELLO map[a:1]\n" {
			t.Fatalf("run %d: %s: %q, %v", run, got, out, err)
		}
	}
}

// TestVersion runs each tool's -V=full twice, the go command's first
// question to a tool.
func TestVersion(t *testing.T) {
	for _, tool := range []string{"compile", "asm", "link"} {
		for run := 1; run <= 2; run++ {
			var out bytes.Buffer
			err := inproc.Run(tool, "", nil, []string{"/tool/" + tool, "-V=full"}, &out)
			if err != nil || !strings.HasPrefix(out.String(), tool+" version ") {
				t.Errorf("%s -V=full (run %d): %v\n%s", tool, run, err, out.String())
			}
		}
	}
}

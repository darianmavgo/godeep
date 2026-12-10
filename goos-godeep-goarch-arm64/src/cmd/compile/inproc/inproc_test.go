// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package inproc

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const src = `package p

import (
	"fmt"
	"strings"
)

type T struct{ A, B int }

func (t T) String() string { return fmt.Sprintf("%d-%d", t.A, t.B) }

func Join(xs []string) string { return strings.ToUpper(strings.Join(xs, ",")) }

func Sum(xs ...int) (s int) {
	for _, x := range xs {
		s += x
	}
	return
}

var M = map[string]T{"a": {1, 2}}
`

// The compiler run twice in this process writes what the compile
// program writes.
func TestTwice(t *testing.T) {
	dir := t.TempDir()
	if d := os.Getenv("INPROC_KEEP"); d != "" {
		dir = d
	}
	if err := os.WriteFile(filepath.Join(dir, "p.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	gotool := filepath.Join(os.Getenv("GOROOT"), "bin", "go")
	out, err := exec.Command(gotool, "list", "-export", "-f", "packagefile {{.ImportPath}}={{.Export}}", "-deps", "fmt", "strings").Output()
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range strings.Split(string(out), "\n") {
		if !strings.HasSuffix(l, "=") && l != "" {
			lines = append(lines, l)
		}
	}
	cfg := filepath.Join(dir, "importcfg")
	if err := os.WriteFile(cfg, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	args := func(o string) []string {
		return []string{"-o", filepath.Join(dir, o), "-p", "p", "-importcfg", cfg, "-pack", "-trimpath", dir, filepath.Join(dir, "p.go")}
	}
	cmd := exec.Command(gotool, append([]string{"tool", "compile"}, args("exec.a")...)...)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("exec compile: %v\n%s", err, b)
	}
	want, _ := os.ReadFile(filepath.Join(dir, "exec.a"))
	for i := 1; i <= 3; i++ {
		name := "run" + string(rune('0'+i)) + ".a"
		if c := Main(args(name)); c != 0 {
			t.Fatalf("run %d: exit %d", i, c)
		}
		got, _ := os.ReadFile(filepath.Join(dir, name))
		if !bytes.Equal(got, want) {
			t.Errorf("run %d: %d bytes, exec wrote %d; first difference at %d", i, len(got), len(want), firstDiff(got, want))
		}
	}
}

func firstDiff(a, b []byte) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}

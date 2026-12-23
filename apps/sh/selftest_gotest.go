package sh

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path"
	"strings"
	"time"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

// testGoTest runs `go test` in this kernel: the go command compiles the
// tests to WebAssembly and each test binary runs as a Proc of its own
// (apps/gocmd program_godeep.go). The passing test reads and writes files,
// uses a timer and sees a missing file as one; the failing test must fail
// the command and show its message.
func testGoTest(ctx context.Context, env Env) error {
	if guestTarget(env) == "host" {
		return skipf("the hosted go command starts the host's tools")
	}
	if env.Table == nil {
		return skipf("no process table")
	}
	gocmd, ok := prog.Lookup("go")
	if !ok {
		return skipf("no go command in this kernel")
	}
	const dir = "/tmp/selftest-gotest"
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, body := range map[string]string{
		"go.mod": "module hello\n\ngo 1.27\n",
		"hello_test.go": `package hello

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFiles(t *testing.T) {
	b, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(t.TempDir(), "copy")
	if err := os.WriteFile(copied, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(copied); err != nil || string(got) != string(b) {
		t.Fatalf("read back %q, %v", got, err)
	}
	if _, err := os.Stat("missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
}

func TestTimer(t *testing.T) { <-time.After(time.Millisecond) }

func TestFails(t *testing.T) {
	if os.Getenv("SELFTEST_FAIL") != "" {
		t.Fatal("failed as asked")
	}
}
`} {
		if err := os.WriteFile(path.Join(dir, name), []byte(body), 0o644); err != nil {
			return err
		}
	}
	gotest := func(environ ...string) (string, time.Duration, error) {
		var log bytes.Buffer
		t0 := time.Now()
		p := env.Table.Spawn(ctx, 0, proc.Spec{
			Name:   "go",
			Args:   []string{"-C", dir, "test", "-count=1", "-v", "."},
			Env:    append(environ, "GOCACHE="+dir+"/cache"),
			Stdout: &log,
			Main:   gocmd.Main,
		})
		err := p.Wait(ctx)
		return log.String(), time.Since(t0), err
	}
	out, took, err := gotest()
	if err != nil {
		return fmt.Errorf("go test: %v\n%s", err, out)
	}
	for _, want := range []string{"--- PASS: TestFiles", "--- PASS: TestTimer", "--- PASS: TestFails", "\nok "} {
		if !strings.Contains(out, want) {
			return fmt.Errorf("go test: no %q in\n%s", want, out)
		}
	}
	bad, again, err := gotest("SELFTEST_FAIL=1")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil || !strings.Contains(bad, "failed as asked") || !strings.Contains(bad, "--- FAIL: TestFails") {
		return fmt.Errorf("the failing test: %v\n%s", err, bad)
	}
	return passed{note: fmt.Sprintf("3 tests as WebAssembly from an empty cache: %v; again, one failing: %v",
		took.Round(time.Millisecond), again.Round(time.Millisecond))}
}

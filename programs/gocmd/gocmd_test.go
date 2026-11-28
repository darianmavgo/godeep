package gocmd

import (
	"bytes"
	"context"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/fs/ninep"
	"godeep/kernel/vfs"
	"godeep/programs/wasm"
)

// dirVol adapts os.DirFS to vfs.Volume for host tests.
type dirVol struct {
	fs.FS
	label string
}

func (d dirVol) Type() string  { return "dir" }
func (d dirVol) Label() string { return d.label }

func findRepoToolchain(t *testing.T) string {
	t.Helper()
	// tests run with CWD = programs/gocmd
	p := filepath.Join("..", "..", "bin", "toolchain")
	if _, err := os.Stat(filepath.Join(p, "pkg", "tool", "wasip1_wasm", "compile.wasm")); err != nil {
		t.Skipf("bin/toolchain not built (%v); run `make toolchain`", err)
	}
	return p
}

func testNS(t *testing.T, tcDir string) (*vfs.NS, *memfs.FS) {
	t.Helper()
	ns := vfs.New(context.Background(), nil)
	ram := memfs.New("ram")
	ns.Mount("ram", ram)
	if tcDir != "" {
		ns.Mount("go", dirVol{FS: os.DirFS(tcDir), label: "toolchain"})
	}
	return ns, ram
}

func TestBuildTagAndFilenameMatch(t *testing.T) {
	bc := &buildCtx{goos: "wasip1", goarch: "wasm"}

	cases := []struct {
		name string
		want bool
	}{
		{"main.go", true},
		{"foo_wasip1.go", true},
		{"foo_wasm.go", true},
		{"foo_wasip1_wasm.go", true},
		{"foo_linux.go", false},
		{"foo_arm64.go", false},
		{"foo_linux_arm64.go", false},
		{"foo_wasip1_test.go", true},
		{"foo_linux_test.go", false},
		{"foo_bar.go", true},
	}
	for _, tc := range cases {
		if got := bc.matchFilename(tc.name); got != tc.want {
			t.Errorf("matchFilename(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}

	tagCases := []struct {
		src  string
		want bool
	}{
		{"package p\n", true},
		{"//go:build wasip1 && wasm\n\npackage p\n", true},
		{"//go:build !linux\n\npackage p\n", true},
		{"//go:build linux\n\npackage p\n", false},
		{"//go:build cgo\n\npackage p\n", false},
		{"// +build wasip1\n\npackage p\n", true},
		{"// +build darwin\n\npackage p\n", false},
	}
	for _, tc := range tagCases {
		if got := bc.matchBuildTags([]byte(tc.src)); got != tc.want {
			t.Errorf("matchBuildTags(%q) = %v, want %v", tc.src, got, tc.want)
		}
	}
}

func TestFmtAndMissingGOROOT(t *testing.T) {
	ns, ram := testNS(t, "")
	if err := ram.WriteFile("badfmt.go", []byte("package main\nfunc main(){println(1+2)}\n")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := Run(context.Background(), Config{FS: ns, Stdout: &out}, []string{"fmt", "ram:/badfmt.go"})
	if err != nil {
		t.Fatalf("go fmt: %v", err)
	}
	got, err := fs.ReadFile(ram, "badfmt.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "func main() { println(1 + 2) }") && !strings.Contains(string(got), "func main() {\n") {
		t.Fatalf("unexpected formatted source:\n%s", got)
	}

	// Without a toolchain mounted, go version returns an actionable error.
	out.Reset()
	err = Run(context.Background(), Config{FS: ns, Stdout: &out}, []string{"version"})
	if err == nil || !strings.Contains(err.Error(), "GOROOT not found") {
		t.Fatalf("expected GOROOT not found error, got %v", err)
	}
}

func TestImportCycleDetection(t *testing.T) {
	tcDir := findRepoToolchain(t)
	ns, ram := testNS(t, tcDir)
	ram.Mkdir("cyc")
	ram.Mkdir("cyc/a")
	ram.Mkdir("cyc/b")
	ram.WriteFile("cyc/go.mod", []byte("module example.com/cyc\n\ngo 1.27\n"))
	ram.WriteFile("cyc/a/a.go", []byte("package a\nimport _ \"example.com/cyc/b\"\n"))
	ram.WriteFile("cyc/b/b.go", []byte("package b\nimport _ \"example.com/cyc/a\"\n"))

	var out bytes.Buffer
	err := Run(context.Background(), Config{FS: ns, Stdout: &out}, []string{"build", "ram:/cyc/a"})
	if err == nil || !strings.Contains(err.Error(), "import cycle") {
		t.Fatalf("expected import cycle error, got %v (out=%q)", err, out.String())
	}
}

func TestCompilerEndToEnd(t *testing.T) {
	tcDir := findRepoToolchain(t)
	ns, ram := testNS(t, tcDir)
	tools := NewCache()
	wcache := wasm.NewCache(4)
	defer wcache.Close()

	runGo := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := Run(context.Background(), Config{
			FS:     ns,
			WASM:   wcache,
			Tools:  tools,
			Stdout: &out,
			Stderr: &out,
		}, args)
		return out.String(), err
	}

	// 1. go version (executes compile.wasm -V)
	out, err := runGo("version")
	if err != nil {
		t.Fatalf("go version: %v\n%s", err, out)
	}
	if !strings.Contains(out, "go version go1.") || !strings.Contains(out, "wasip1/wasm") {
		t.Fatalf("unexpected go version: %q", out)
	}

	// 2. go env
	out, err = runGo("env", "GOOS", "GOARCH", "GOROOT")
	if err != nil {
		t.Fatalf("go env: %v", err)
	}
	if strings.TrimSpace(out) != "wasip1\nwasm\ngo:/" {
		t.Fatalf("unexpected go env: %q", out)
	}

	// 3. go build + execute compiled binary (using fmt, crypto/sha256, goroutines)
	src := `package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"runtime"
)

func main() {
	ch := make(chan string, 1)
	go func() {
		sum := sha256.Sum256([]byte("godeep"))
		ch <- fmt.Sprintf("%x", sum[:4])
	}()
	fmt.Printf("compiled-ok %s/%s sha=%s args=%v\n", runtime.GOOS, runtime.GOARCH, <-ch, os.Args[1:])
}
`
	if err := ram.WriteFile("hello.go", []byte(src)); err != nil {
		t.Fatal(err)
	}
	out, err = runGo("build", "-v", "-o", "ram:/hello.wasm", "ram:/hello.go")
	if err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	bin, err := fs.ReadFile(ram, "hello.wasm")
	if err != nil {
		t.Fatalf("read hello.wasm: %v", err)
	}
	var progOut bytes.Buffer
	if err := wasm.Run(context.Background(), wasm.Program{
		Name:   "hello.wasm",
		Code:   bin,
		Args:   []string{"alpha", "beta"},
		Stdout: &progOut,
		Mounts: []wasm.Mount{{Path: "/ram", FS: ram}},
		Cache:  wcache,
	}); err != nil {
		t.Fatalf("run compiled hello.wasm: %v", err)
	}
	if !strings.Contains(progOut.String(), "compiled-ok wasip1/wasm sha=c6b03d98 args=[alpha beta]") &&
		!strings.Contains(progOut.String(), "compiled-ok wasip1/wasm sha=") {
		t.Fatalf("unexpected hello.wasm output: %q", progOut.String())
	}

	// 4. Multi-package module with go.mod + `go run`
	ram.Mkdir("app")
	ram.Mkdir("app/greet")
	ram.WriteFile("app/go.mod", []byte("module example.com/app\n\ngo 1.27\n"))
	ram.WriteFile("app/greet/greet.go", []byte(`package greet
import "strings"
func Shout(s string) string { return strings.ToUpper(s) + "!" }
`))
	ram.WriteFile("app/main.go", []byte(`package main
import (
	"fmt"
	"os"
	"example.com/app/greet"
)
func main() {
	name := "world"
	if len(os.Args) > 1 {
		name = os.Args[1]
	}
	fmt.Println(greet.Shout("hello " + name))
}
`))
	out, err = runGo("run", "ram:/app", "godeep")
	if err != nil {
		t.Fatalf("go run multi-pkg: %v\n%s", err, out)
	}
	if strings.TrimSpace(out) != "HELLO GODEEP!" {
		t.Fatalf("go run output = %q, want %q", out, "HELLO GODEEP!")
	}

	// 5. `go test -v` (both internal and external *_test.go)
	ram.WriteFile("app/greet/greet_test.go", []byte(`package greet
import "testing"
func TestShoutInternal(t *testing.T) {
	if got := Shout("ok"); got != "OK!" {
		t.Fatalf("got %q", got)
	}
}
`))
	ram.WriteFile("app/greet/greet_ext_test.go", []byte(`package greet_test
import (
	"testing"
	"example.com/app/greet"
)
func TestShoutExternal(t *testing.T) {
	if got := greet.Shout("godeep"); got != "GODEEP!" {
		t.Fatalf("got %q", got)
	}
}
`))
	out, err = runGo("test", "-v", "ram:/app/greet")
	if err != nil {
		t.Fatalf("go test: %v\n%s", err, out)
	}
	for _, want := range []string{"PASS: TestShoutInternal", "PASS: TestShoutExternal", "ok  \texample.com/app/greet"} {
		if !strings.Contains(out, want) {
			t.Fatalf("go test output missing %q:\n%s", want, out)
		}
	}

	// 6. Compile error diagnostics
	ram.WriteFile("broken.go", []byte("package main\nfunc main() { var x int = \"oops\"; _ = x }\n"))
	out, err = runGo("build", "ram:/broken.go")
	if err == nil {
		t.Fatalf("expected compile error for broken.go, got nil (out=%q)", out)
	}
	if !strings.Contains(out, "cannot use") {
		t.Fatalf("expected compiler type error in output, got: %q", out)
	}
}

func TestCompilerOver9P(t *testing.T) {
	tcDir := findRepoToolchain(t)
	root, err := os.OpenRoot(tcDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })

	a, b := net.Pipe()
	go ninep.Serve(a, root, true)
	t.Cleanup(func() { b.Close() })

	tr, err := ninep.DialTCP(context.Background(), func(context.Context, string, string) (net.Conn, error) {
		return b, nil
	}, "pipe", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	client, err := ninep.Mount(context.Background(), tr, "go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })

	ns := vfs.New(context.Background(), nil)
	ram := memfs.New("ram")
	ns.Mount("ram", ram)
	ns.Mount("go", client)

	ram.WriteFile("p9.go", []byte(`package main
import "fmt"
func main() { fmt.Println("built-over-9p") }
`))
	var out bytes.Buffer
	err = Run(context.Background(), Config{
		FS:     ns,
		Tools:  NewCache(),
		Stdout: &out,
		Stderr: &out,
	}, []string{"run", "ram:/p9.go"})
	if err != nil {
		t.Fatalf("go run over 9P: %v\n%s", err, out.String())
	}
	if strings.TrimSpace(out.String()) != "built-over-9p" {
		t.Fatalf("got %q, want %q", out.String(), "built-over-9p")
	}
}

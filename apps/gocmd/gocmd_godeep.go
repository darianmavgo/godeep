//go:build godeep

package gocmd

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"sync"
	"syscall"

	"cmd/go/inproc"
	"cmd/go/invoke"
	"runtime/godeep"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
)

//go:embed goroot.zip
var gorootZip []byte

func init() {
	prog.Register(prog.Program{
		Name:  "go",
		Usage: "go [command] [arguments]: the go command, compiled into this kernel",
		Main:  goMain,
	})
}

// One go command at a time: it keeps its flags and exit status in package
// globals, the way it does in a fresh process.
var mu sync.Mutex

const helloTest = `package root

import "testing"

func TestAdd(t *testing.T) {
	if 1+1 != 2 {
		t.Fatal("math")
	}
}
`

type exitCode int

var (
	stdlibMu    sync.Mutex
	stdlibReady bool
)

// installStdlib unpacks the embedded GOROOT into /goroot: the sources of
// testing and every package it imports (src/...), and the assembler's
// headers (pkg/include). The rest of GOROOT is still absent.
func needsStdlib(args []string) bool {
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		switch a {
		case "test", "build", "run", "list", "vet", "fmt", "doc", "install", "generate":
			return true
		default:
			return false
		}
	}
	return false
}

func installStdlib() error {
	stdlibMu.Lock()
	defer stdlibMu.Unlock()
	if stdlibReady {
		return nil
	}
	r, err := zip.NewReader(bytes.NewReader(gorootZip), int64(len(gorootZip)))
	if err != nil {
		return err
	}
	nfiles := 0
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := path.Clean(f.Name)
		if name == "." || path.IsAbs(name) || strings.HasPrefix(name, "../") || name == ".." {
			continue
		}
		dst := path.Join("/goroot", name) // src/... and pkg/include/...
		if err := os.MkdirAll(path.Dir(dst), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		body, rerr := io.ReadAll(rc)
		rc.Close()
		if rerr != nil {
			return rerr
		}
		if err := os.WriteFile(dst, body, 0o644); err != nil {
			return err
		}
		nfiles++
	}
	if nfiles == 0 {
		return fmt.Errorf("stdlib zip contained no files")
	}
	stdlibReady = true
	return nil
}

// goMain runs the go command's own main in this process. Its stdout and
// stderr come back to this proc. os.Exit comes back as a status instead of
// powering the machine off.
func goMain(ctx context.Context, p *proc.Proc) (err error) {
	mu.Lock()
	defer mu.Unlock()

	prevStdio := godeep.Stdio
	prevHook := os.ExitHook
	godeep.Stdio = func(fd int, b []byte) (int, error, bool) {
		if p.Stdout == nil {
			return len(b), nil, true
		}
		n, werr := p.Stdout.Write(b)
		return n, werr, true
	}
	os.ExitHook = func(code int) { panic(exitCode(code)) }
	defer func() {
		godeep.Stdio = prevStdio
		os.ExitHook = prevHook
	}()
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if c, ok := r.(exitCode); ok {
			if c != 0 {
				err = fmt.Errorf("exit status %d", int(c))
			}
			return
		}
		panic(r)
	}()

	// The go command stats GOROOT before it will do anything else.
	// The directory is empty until a source tree is mounted there.
	_ = syscall.Mkdir("/goroot", 0o755)
	_ = syscall.Mkdir("/goroot/src", 0o755)
	if needsStdlib(p.Args) {
		if p.Stdout != nil && !stdlibReady {
			fmt.Fprintf(p.Stdout, "go: unpacking GOROOT\n")
		}
		if err := installStdlib(); err != nil && p.Stdout != nil {
			fmt.Fprintf(p.Stdout, "go: stdlib: %v\n", err)
		}
	}
	// Build products and a tiny module the go command can see. The
	// syscall file system is not the shell's volumes, so this is the
	// tree `go test` reads when the working directory is /.
	if os.Getenv("GOCACHE") == "" {
		_ = os.Setenv("GOCACHE", "/tmp/gocache")
	}
	if os.Getenv("GOTMPDIR") == "" {
		_ = os.Setenv("GOTMPDIR", "/tmp")
	}
	if os.Getenv("GOPROXY") == "" {
		_ = os.Setenv("GOPROXY", "off")
	}
	_ = os.MkdirAll("/tmp/gocache", 0o755)
	if _, err := os.Stat("/hello_test.go"); err != nil {
		_ = os.WriteFile("/go.mod", []byte("module example.com/root\n\ngo 1.27\n"), 0o644)
		_ = os.WriteFile("/hello_test.go", []byte(helloTest), 0o644)
	}
	invoke.MainTools(append([]string{"go"}, p.Args...), inproc.Tools, toolRunner(ctx, p))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}

// toolRunner runs the go command's tools (compile, asm, link) in this
// kernel: each run is a child Proc of the go command named after the tool,
// so ps shows it and it is accounted, and it runs with its packages as a
// new process of it would have them (cmd/go/inproc, linked with -fresh).
func toolRunner(ctx context.Context, p *proc.Proc) func(name, dir string, env, args []string, out io.Writer) error {
	return func(name, dir string, env, args []string, out io.Writer) error {
		if err := ctx.Err(); err != nil {
			return err // go was killed: start no more tools
		}
		var runErr error
		child := p.Spawn(proc.Spec{Name: name, Args: args[1:], Stdout: out, Main: func(ctx context.Context, tp *proc.Proc) error {
			runErr = inproc.Run(name, dir, env, args, tp.Stdout, func(f func()) bool {
				return tp.Go(func(context.Context) { f() })
			})
			return runErr
		}})
		err := child.Wait(context.Background())
		if runErr != nil {
			return runErr
		}
		return err
	}
}

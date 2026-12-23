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
	"godeep/kernel/vfs"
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

	// Apply caller environment variables (e.g. GOOS=linux GOARCH=arm64 go build)
	// for the duration of this command, restoring prior values on return.
	type savedEnv struct {
		key string
		val string
		had bool
	}
	var restoreEnv []savedEnv
	for _, kv := range p.Env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		prev, had := os.LookupEnv(k)
		restoreEnv = append(restoreEnv, savedEnv{key: k, val: prev, had: had})
		_ = os.Setenv(k, v)
	}
	defer func() {
		for i := len(restoreEnv) - 1; i >= 0; i-- {
			s := restoreEnv[i]
			if s.had {
				_ = os.Setenv(s.key, s.val)
			} else {
				_ = os.Unsetenv(s.key)
			}
		}
	}()

	// The caller's volumes, under /mnt for as long as this command runs:
	// sources, GOCACHE and -o can be on a disk (GODEEPDATA:/bin/hello is
	// /mnt/GODEEPDATA/bin/hello).
	args := p.Args
	if ns, ok := vfs.FromContext(ctx); ok {
		mounted, undo := mountVolumes(ctx, ns)
		defer undo()
		isMounted := func(vol string) bool { return mounted[vol] }
		args = volumeArgs(args, isMounted)
		if p.Dir != "" && p.Dir != "/" {
			dir := volumePath(p.Dir, isMounted)
			if prevDir, err := os.Getwd(); err == nil {
				if os.Chdir(dir) == nil {
					defer os.Chdir(prevDir)
				}
			}
		}
		// make toolchain-sync's GOROOT on GODEEPDATA: the whole standard
		// library, for this command (GOROOT set by the caller wins).
		if mounted["GODEEPDATA"] && os.Getenv("GOROOT") == "" {
			if _, err := os.Stat(diskGOROOT + "/VERSION"); err == nil {
				os.Setenv("GOROOT", diskGOROOT)
				defer os.Unsetenv("GOROOT")
			}
		}
	}
	// Programs the go command runs are WebAssembly here (program_godeep.go).
	if runsProgram(args) && os.Getenv("GOOS") == "" && os.Getenv("GOARCH") == "" {
		os.Setenv("GOOS", "wasip1")
		os.Setenv("GOARCH", "wasm")
		defer os.Unsetenv("GOOS")
		defer os.Unsetenv("GOARCH")
	}
	diskRoot := os.Getenv("GOROOT") == diskGOROOT

	// The go command stats GOROOT before it will do anything else.
	// The directory is empty until a source tree is mounted there.
	_ = syscall.Mkdir("/goroot", 0o755)
	_ = syscall.Mkdir("/goroot/src", 0o755)
	if !diskRoot && needsStdlib(args) {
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
	invoke.MainPrograms(append([]string{"go"}, args...), inproc.Tools, toolRunner(ctx, p), programRunner(p))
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

// diskGOROOT is where make toolchain-sync puts GOROOT (GODEEPDATA:/go/root).
const diskGOROOT = mountDir + "/GODEEPDATA/go/root"

// mountVolumes mounts each of ns's volumes at /mnt/NAME in the Go runtime's
// file system, which package os (and so the go command) uses. undo
// unmounts them: the next go command may come from a shell with other
// volumes.
func mountVolumes(ctx context.Context, ns *vfs.NS) (mounted map[string]bool, undo func()) {
	mounted = map[string]bool{}
	var dirs []string
	for _, name := range ns.Names(ctx) {
		if name == "" || strings.ContainsAny(name, "/:") {
			continue
		}
		dir := path.Join(mountDir, name)
		if err := syscall.Mount(dir, volume{ns: ns, name: name}); err != nil {
			continue
		}
		mounted[name] = true
		dirs = append(dirs, dir)
	}
	return mounted, func() {
		for _, d := range dirs {
			_ = syscall.Unmount(d)
		}
	}
}

// volume is one of the shell's volumes as a syscall.Mounter. The volume is
// opened at each call (the namespace keeps it open), so a disk that is
// not there fails the file operation, not the mount.
type volume struct {
	ns   *vfs.NS
	name string
}

func (v volume) files() (vfs.Files, error) {
	vol, err := v.ns.Open(v.ns.Context(), v.name)
	return vfs.Files{V: vol}, err
}

func mountStat(st vfs.FileStat) syscall.MountStat {
	return syscall.MountStat{Name: st.Name, Size: st.Size, Dir: st.Dir, Mode: st.Mode, Mtime: st.Mtime}
}

func (v volume) Stat(name string) (syscall.MountStat, error) {
	f, err := v.files()
	if err != nil {
		return syscall.MountStat{}, err
	}
	st, err := f.Stat(name)
	return mountStat(st), err
}

func (v volume) ReadDir(name string) ([]syscall.MountStat, error) {
	f, err := v.files()
	if err != nil {
		return nil, err
	}
	list, err := f.ReadDir(name)
	out := make([]syscall.MountStat, len(list))
	for i, st := range list {
		out[i] = mountStat(st)
	}
	return out, err
}

func (v volume) ReadAt(name string, p []byte, off int64) (int, error) {
	f, err := v.files()
	if err != nil {
		return 0, err
	}
	return f.ReadAt(name, p, off)
}

func (v volume) WriteAt(name string, p []byte, off int64) (int, error) {
	f, err := v.files()
	if err != nil {
		return 0, err
	}
	return f.WriteAt(name, p, off)
}

func (v volume) Create(name string) error {
	f, err := v.files()
	if err != nil {
		return err
	}
	return f.Create(name)
}

func (v volume) Truncate(name string, size int64) error {
	f, err := v.files()
	if err != nil {
		return err
	}
	return f.Truncate(name, size)
}

func (v volume) Mkdir(name string) error {
	f, err := v.files()
	if err != nil {
		return err
	}
	return f.Mkdir(name)
}

func (v volume) Remove(name string) error {
	f, err := v.files()
	if err != nil {
		return err
	}
	return f.Remove(name)
}

func (v volume) Rename(from, to string) error {
	f, err := v.files()
	if err != nil {
		return err
	}
	return f.Rename(from, to)
}

package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
	"godeep/kernel/vfs"
)

// runMvdan parses and executes a POSIX/Bash shell line using mvdan.cc/sh/v3,
// dispatching commands to godeep's builtins and registered programs (proc.Spawn)
// and routing file I/O through godeep's capability VFS (*vfs.NS).
func runMvdan(ctx context.Context, env Env, p *proc.Proc, line string) error {
	if strings.TrimSpace(line) == "" {
		return nil
	}
	file, err := syntax.NewParser().Parse(strings.NewReader(line), "")
	if err != nil {
		return err
	}

	r, err := getOrCreateRunner(env, p)
	if err != nil {
		return err
	}

	// Update per-command stdio so redirections / pipes / subshells see the
	// current env.out(). Any reader works as stdin: godeep's copy of mvdan
	// (third_party/mvdan-sh) pipes in memory, never through os.Pipe.
	var in io.Reader
	if env.In != nil {
		in = env.In
	} else if p != nil && p.Stdin != nil {
		in = p.Stdin
	}
	out := env.out()
	if err := interp.StdIO(in, out, out)(r); err != nil {
		return err
	}

	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()
	var interrupted atomic.Bool
	if env.TTY != nil {
		done := make(chan struct{})
		defer close(done)
		intr := env.TTY.Interrupts()
		watch := func() {
			select {
			case <-intr:
				interrupted.Store(true)
				runCancel()
			case <-done:
			case <-ctx.Done():
			}
		}
		if p != nil {
			p.Go(func(context.Context) { watch() })
		} else {
			go watch()
		}
	}

	err = r.Run(runCtx, file)
	if interrupted.Load() {
		if env.Sh != nil {
			env.Sh.mu.Lock()
			env.Sh.status = 130
			env.Sh.mu.Unlock()
		}
		return errInterrupted
	}
	if err != nil {
		var status interp.ExitStatus
		if errors.As(err, &status) {
			if env.Sh != nil {
				env.Sh.mu.Lock()
				env.Sh.status = int(status)
				env.Sh.mu.Unlock()
			}
			if status == 0 {
				return nil
			}
			if status == 130 {
				return errInterrupted
			}
			return statusErr(int(status))
		}
		return err
	}
	if env.Sh != nil {
		env.Sh.mu.Lock()
		env.Sh.status = 0
		env.Sh.mu.Unlock()
	}
	return nil
}

func getOrCreateRunner(env Env, p *proc.Proc) (*interp.Runner, error) {
	if env.Sh != nil {
		env.Sh.mu.Lock()
		if env.Sh.runner != nil {
			r := env.Sh.runner
			env.Sh.mu.Unlock()
			return r, nil
		}
		env.Sh.mu.Unlock()
	}

	initDir := env.Cwd
	if initDir == "" {
		initDir = "/"
		if env.FS != nil {
			if _, err := env.FS.Open(context.Background(), "GODEEPDATA"); err == nil {
				initDir = "/Volumes/GODEEPDATA"
			}
		}
	}

	opts := []interp.RunnerOption{
		interp.ExecHandlers(godeepExecHandler(env, p)),
		interp.OpenHandler(godeepOpenHandler(env)),
		interp.ReadDirHandler2(godeepReadDirHandler(env)),
		interp.StatHandler(godeepStatHandler(env)),
		interp.AccessHandler(godeepAccessHandler(env)),
	}
	if env.Sh != nil {
		opts = append(opts, interp.Env(shellEnviron{env.Sh, expand.ListEnviron(os.Environ()...)}))
	}
	r, err := interp.New(opts...)
	if err != nil {
		return nil, err
	}
	r.Dir = initDir

	if env.Sh != nil {
		env.Sh.mu.Lock()
		env.Sh.runner = r
		env.Sh.mu.Unlock()
	}
	return r, nil
}

func godeepExecHandler(baseEnv Env, parent *proc.Proc) func(interp.ExecHandlerFunc) interp.ExecHandlerFunc {
	return func(_ interp.ExecHandlerFunc) interp.ExecHandlerFunc {
		return func(ctx context.Context, args []string) error {
			if len(args) == 0 {
				return nil
			}
			hc := interp.HandlerCtx(ctx)
			name := args[0]
			rest := args[1:]

			stdin := hc.Stdin
			if stdin == nil {
				if baseEnv.In != nil {
					stdin = baseEnv.In
				} else if parent != nil {
					stdin = parent.Stdin
				}
			}

			// 1. godeep shell builtins (ps, ls, cat, desktop, pbcopy, pbpaste, adt, enable, ...).
			if b, ok := builtins[name]; ok {
				cmdEnv := baseEnv
				cmdEnv.In = stdin
				cmdEnv.Out = hc.Stdout
				cmdEnv.Cwd = hc.Dir
				if err := b.run(ctx, cmdEnv, parent, rest); err != nil {
					if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
						return err
					}
					if isClosedPipeErr(err) {
						return nil
					}
					var ec exitCoder
					if !errors.As(err, &ec) && !errors.Is(err, errInterrupted) {
						fmt.Fprintf(hc.Stderr, "%s: %v\n", name, err)
					}
					return interp.ExitStatus(exitStatus(err))
				}
				return nil
			}

			// 2. Registered godeep programs (prog.Register) via proc.Spawn.
			if pg, ok := prog.Lookup(name); ok && baseEnv.Table != nil {
				parentPID := 0
				if parent != nil {
					parentPID = parent.PID
				}
				var procEnv []string
				if hc.Env != nil {
					hc.Env.Each(func(k string, vr expand.Variable) bool {
						if vr.Exported && vr.Set {
							procEnv = append(procEnv, k+"="+vr.String())
						}
						return true
					})
				}
				child := baseEnv.Table.Spawn(programContext(ctx, baseEnv), parentPID, proc.Spec{
					Name:   name,
					Args:   rest,
					Dir:    strings.ReplaceAll(hc.Dir, "\\", "/"),
					Env:    procEnv,
					Stdin:  stdin,
					Stdout: hc.Stdout,
					Main:   pg.Main,
				})
				if err := child.Wait(ctx); err != nil {
					if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
						return err
					}
					if isClosedPipeErr(err) {
						return nil
					}
					var ec exitCoder
					if !errors.As(err, &ec) && !errors.Is(err, errInterrupted) {
						fmt.Fprintf(hc.Stderr, "%s: %v\n", name, err)
					}
					return interp.ExitStatus(exitStatus(err))
				}
				return nil
			}

			// 3. A WASI program stored in godeep.db (table wasm_app), run by wazero.
			if app, ok, err := wasmByName(ctx, baseEnv, name); err != nil {
				fmt.Fprintf(hc.Stderr, "%s: %v\n", name, err)
				return interp.ExitStatus(1)
			} else if ok {
				if err := runWasm(ctx, baseEnv, parent, app, rest, stdin, hc.Stdout); err != nil {
					if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
						return err
					}
					if isClosedPipeErr(err) {
						return nil
					}
					fmt.Fprintf(hc.Stderr, "%s: %v\n", name, err)
					return interp.ExitStatus(exitStatus(err))
				}
				return nil
			}

			fmt.Fprintf(hc.Stderr, "%s: command not found\n", name)
			return interp.ExitStatus(127)
		}
	}
}

func isClosedPipeErr(err error) bool {
	if errors.Is(err, io.ErrClosedPipe) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "pipe has been ended") ||
		strings.Contains(msg, "pipe is being closed")
}

// isVolumesDir reports whether target resolved from cwd refers to /Volumes.
func isVolumesDir(cwd, target string) bool {
	t := strings.ReplaceAll(target, "\\", "/")
	if t == "" || t == "." {
		t = cwd
	} else if !strings.HasPrefix(t, "/") {
		if cwd == "" {
			cwd = "/"
		}
		t = path.Join(cwd, t)
	}
	return path.Clean(t) == "/Volumes"
}

// resolveShellPath resolves a macOS-style path ("/Volumes/GODEEPDATA/godeep",
// "/ram/notes.txt", or relative to env.Cwd; legacy "VOLUME:PATH" still accepted)
// into a volume name and an io/fs path. When the target is "/" or "/Volumes",
// isRoot is true.
func resolveShellPath(env Env, p string) (vol, rel string, isRoot bool, err error) {
	p = strings.ReplaceAll(p, "\\", "/")
	if p == "~" {
		p = "/"
	} else if strings.HasPrefix(p, "~/") {
		p = "/" + strings.TrimPrefix(p, "~/")
	}
	// Strip host Windows drive prefix (e.g. "C:/Volumes/...") if mvdan's filepath.Abs added one.
	if len(p) >= 2 && p[1] == ':' && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && (len(p) == 2 || p[2] == '/') {
		p = p[2:]
		if p == "" {
			p = "/"
		}
	}
	if i := strings.IndexByte(p, ':'); i >= 0 {
		// mvdan's absPath prepends cwd ("/" or "/GODEEPDATA/") to VOLUME:PATH
		// because it doesn't start with '/'. Strip any directory prefix before
		// the volume name.
		if slash := strings.LastIndexByte(p[:i], '/'); slash >= 0 {
			p = p[slash+1:]
		}
		v, r, err := vfs.Split(p)
		return v, r, false, err
	}
	if p == "" {
		p = "."
	}
	if !strings.HasPrefix(p, "/") {
		cwd := strings.ReplaceAll(env.Cwd, "\\", "/")
		if len(cwd) >= 2 && cwd[1] == ':' && ((cwd[0] >= 'A' && cwd[0] <= 'Z') || (cwd[0] >= 'a' && cwd[0] <= 'z')) {
			cwd = cwd[2:]
		}
		if cwd == "" {
			cwd = "/"
		}
		p = path.Join(cwd, p)
	} else {
		p = path.Clean(p)
	}
	if p == "/" || p == "." || p == "/Volumes" {
		return "", ".", true, nil
	}
	trimmed := strings.TrimPrefix(p, "/Volumes/")
	trimmed = strings.TrimPrefix(trimmed, "/")
	v, rest, _ := strings.Cut(trimmed, "/")
	return v, vfs.Clean(rest), false, nil
}

func godeepOpenHandler(env Env) interp.OpenHandlerFunc {
	return func(ctx context.Context, p string, flag int, perm os.FileMode) (io.ReadWriteCloser, error) {
		if p == "/dev/null" {
			return devNull{}, nil
		}
		if env.FS == nil {
			return nil, fmt.Errorf("%s: no filesystems", p)
		}
		hc := interp.HandlerCtx(ctx)
		volName, rel, isRoot, err := resolveShellPath(Env{FS: env.FS, Cwd: hc.Dir}, p)
		if err != nil {
			return nil, err
		}
		if isRoot {
			return nil, fmt.Errorf("%s: is a directory", p)
		}
		writing := flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE) != 0
		if writing {
			vol, err := env.FS.Open(ctx, volName)
			if err != nil {
				return nil, err
			}
			wfs, ok := vol.(vfs.Writable)
			if !ok || !vfs.IsWritable(vol) {
				return nil, fmt.Errorf("%s: read-only volume", p)
			}
			var initial []byte
			if flag&os.O_APPEND != 0 {
				if existing, err := fs.ReadFile(vol, rel); err == nil {
					initial = existing
				}
			}
			return &vfsWriteCloser{wfs: wfs, rel: rel, buf: bytes.NewBuffer(initial)}, nil
		}
		vol, err := env.FS.Open(ctx, volName)
		if err != nil {
			return nil, err
		}
		data, err := fs.ReadFile(vol, rel)
		if err != nil {
			return nil, err
		}
		return &vfsReadCloser{r: bytes.NewReader(data)}, nil
	}
}

func godeepReadDirHandler(env Env) interp.ReadDirHandlerFunc2 {
	return func(ctx context.Context, p string) ([]fs.DirEntry, error) {
		if env.FS == nil {
			return nil, fs.ErrNotExist
		}
		hc := interp.HandlerCtx(ctx)
		volName, rel, isRoot, err := resolveShellPath(Env{FS: env.FS, Cwd: hc.Dir}, p)
		if err != nil {
			return nil, err
		}
		if isRoot {
			inVolumes := isVolumesDir(hc.Dir, p)
			names := env.FS.Names(ctx)
			ents := make([]fs.DirEntry, 0, len(names)+1)
			if !inVolumes {
				ents = append(ents, rootDirEntry{name: "Volumes"})
			}
			for _, n := range names {
				if inVolumes != vfs.IsRootVolume(n) {
					ents = append(ents, rootDirEntry{name: n})
				}
			}
			return ents, nil
		}
		vol, err := env.FS.Open(ctx, volName)
		if err != nil {
			return nil, err
		}
		return fs.ReadDir(vol, rel)
	}
}

func godeepStatHandler(env Env) interp.StatHandlerFunc {
	return func(ctx context.Context, p string, followSymlinks bool) (fs.FileInfo, error) {
		if env.FS == nil {
			return nil, fs.ErrNotExist
		}
		hc := interp.HandlerCtx(ctx)
		volName, rel, isRoot, err := resolveShellPath(Env{FS: env.FS, Cwd: hc.Dir}, p)
		if err != nil {
			return nil, err
		}
		if isRoot {
			return rootDirInfo{name: "/"}, nil
		}
		vol, err := env.FS.Open(ctx, volName)
		if err != nil {
			return nil, err
		}
		info, err := fs.Stat(vol, rel)
		if err != nil {
			return nil, err
		}
		// mvdan's cd checks the directory execute bit; FAT/memfs may omit it.
		if info.IsDir() && info.Mode()&0111 == 0 {
			return dirExecInfo{info}, nil
		}
		return info, nil
	}
}

type dirExecInfo struct{ fs.FileInfo }

func (d dirExecInfo) Mode() fs.FileMode { return d.FileInfo.Mode() | 0555 }

func godeepAccessHandler(env Env) interp.AccessHandlerFunc {
	return func(ctx context.Context, p string, mode interp.AccessMode) error {
		if env.FS == nil {
			return fs.ErrNotExist
		}
		hc := interp.HandlerCtx(ctx)
		volName, rel, isRoot, err := resolveShellPath(Env{FS: env.FS, Cwd: hc.Dir}, p)
		if err != nil {
			return err
		}
		if isRoot {
			return nil
		}
		vol, err := env.FS.Open(ctx, volName)
		if err != nil {
			return err
		}
		if _, err := fs.Stat(vol, rel); err != nil {
			return err
		}
		return nil
	}
}

type rootDirInfo struct{ name string }

func (r rootDirInfo) Name() string       { return r.name }
func (r rootDirInfo) Size() int64        { return 0 }
func (r rootDirInfo) Mode() fs.FileMode  { return fs.ModeDir | 0555 }
func (r rootDirInfo) ModTime() time.Time { return time.Time{} }
func (r rootDirInfo) IsDir() bool        { return true }
func (r rootDirInfo) Sys() any           { return nil }

type rootDirEntry struct{ name string }

func (r rootDirEntry) Name() string               { return r.name }
func (r rootDirEntry) IsDir() bool                { return true }
func (r rootDirEntry) Type() fs.FileMode          { return fs.ModeDir }
func (r rootDirEntry) Info() (fs.FileInfo, error) { return rootDirInfo{name: r.name}, nil }

type devNull struct{}

func (devNull) Read([]byte) (int, error)  { return 0, io.EOF }
func (devNull) Write(p []byte) (int, error) { return len(p), nil }
func (devNull) Close() error              { return nil }

type vfsReadCloser struct {
	r *bytes.Reader
}

func (f *vfsReadCloser) Read(p []byte) (int, error)  { return f.r.Read(p) }
func (f *vfsReadCloser) Write([]byte) (int, error)   { return 0, errors.New("read-only file") }
func (f *vfsReadCloser) Close() error                { return nil }

type vfsWriteCloser struct {
	wfs vfs.Writable
	rel string
	buf *bytes.Buffer
}

func (f *vfsWriteCloser) Read([]byte) (int, error)  { return 0, io.EOF }
func (f *vfsWriteCloser) Write(p []byte) (int, error) { return f.buf.Write(p) }
func (f *vfsWriteCloser) Close() error              { return f.wfs.WriteFile(f.rel, f.buf.Bytes()) }

// shellEnviron is the POSIX runner's environment underneath its own
// assignments: the shell's variables (the ones setenv saves in godeep.db
// and every shell starts with, pkg/settings), then the process's.
type shellEnviron struct {
	sh   *State
	base expand.Environ
}

func (e shellEnviron) Get(name string) expand.Variable {
	e.sh.mu.Lock()
	v, ok := e.sh.vars[name]
	e.sh.mu.Unlock()
	if ok {
		return expand.Variable{Set: true, Exported: true, Kind: expand.String, Str: v}
	}
	if name == "HOME" {
		return expand.Variable{Set: true, Exported: true, Kind: expand.String, Str: "/"}
	}
	return e.base.Get(name)
}

func (e shellEnviron) Each(fn func(name string, vr expand.Variable) bool) {
	e.sh.mu.Lock()
	vars := maps.Clone(e.sh.vars)
	e.sh.mu.Unlock()
	for k, v := range vars {
		if !fn(k, expand.Variable{Set: true, Exported: true, Kind: expand.String, Str: v}) {
			return
		}
	}
	e.base.Each(func(name string, vr expand.Variable) bool {
		if _, ok := vars[name]; ok {
			return true
		}
		return fn(name, vr)
	})
}

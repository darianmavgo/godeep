package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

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
	// current env.In / env.out().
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

	err = r.Run(ctx, file)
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
			return fmt.Errorf("exit status %d", status)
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

	r, err := interp.New(
		interp.ExecHandlers(godeepExecHandler(env, p)),
		interp.OpenHandler(godeepOpenHandler(env)),
		interp.ReadDirHandler2(godeepReadDirHandler(env)),
		interp.StatHandler(godeepStatHandler(env)),
	)
	if err != nil {
		return nil, err
	}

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

			// 1. godeep shell builtins (ps, ls, cat, desktop, pbcopy, pbpaste, adt, enable, ...).
			if b, ok := builtins[name]; ok {
				cmdEnv := baseEnv
				cmdEnv.In = hc.Stdin
				cmdEnv.Out = hc.Stdout
				if err := b.run(ctx, cmdEnv, parent, rest); err != nil {
					if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
						return err
					}
					fmt.Fprintf(hc.Stderr, "%s: %v\n", name, err)
					return interp.ExitStatus(1)
				}
				return nil
			}

			// 2. Registered godeep programs (prog.Register) via proc.Spawn.
			if pg, ok := prog.Lookup(name); ok && baseEnv.Table != nil {
				parentPID := 0
				if parent != nil {
					parentPID = parent.PID
				}
				child := baseEnv.Table.Spawn(ctx, parentPID, proc.Spec{
					Name:   name,
					Args:   rest,
					Stdin:  hc.Stdin,
					Stdout: hc.Stdout,
					Main:   pg.Main,
				})
				if err := child.Wait(ctx); err != nil {
					if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
						return err
					}
					fmt.Fprintf(hc.Stderr, "%s: %v\n", name, err)
					return interp.ExitStatus(1)
				}
				return nil
			}

			fmt.Fprintf(hc.Stderr, "%s: command not found\n", name)
			return interp.ExitStatus(127)
		}
	}
}

func godeepOpenHandler(env Env) interp.OpenHandlerFunc {
	return func(ctx context.Context, path string, flag int, perm os.FileMode) (io.ReadWriteCloser, error) {
		if path == "/dev/null" {
			return devNull{}, nil
		}
		if env.FS == nil || !strings.Contains(path, ":") {
			return nil, fmt.Errorf("%s: no such file or volume (use VOLUME:PATH)", path)
		}
		writing := flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE) != 0
		if writing {
			vol, rel, err := env.FS.Resolve(ctx, path)
			if err != nil {
				return nil, err
			}
			wfs, ok := vol.(vfs.Writable)
			if !ok {
				return nil, fmt.Errorf("%s: read-only volume", path)
			}
			var initial []byte
			if flag&os.O_APPEND != 0 {
				if existing, err := fs.ReadFile(vol, rel); err == nil {
					initial = existing
				}
			}
			return &vfsWriteCloser{wfs: wfs, rel: rel, buf: bytes.NewBuffer(initial)}, nil
		}
		vol, rel, err := env.FS.Resolve(ctx, path)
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
	return func(ctx context.Context, path string) ([]fs.DirEntry, error) {
		if env.FS == nil || !strings.Contains(path, ":") {
			return nil, fs.ErrNotExist
		}
		vol, rel, err := env.FS.Resolve(ctx, path)
		if err != nil {
			return nil, err
		}
		return fs.ReadDir(vol, rel)
	}
}

func godeepStatHandler(env Env) interp.StatHandlerFunc {
	return func(ctx context.Context, path string, followSymlinks bool) (fs.FileInfo, error) {
		if env.FS == nil || !strings.Contains(path, ":") {
			return nil, fs.ErrNotExist
		}
		vol, rel, err := env.FS.Resolve(ctx, path)
		if err != nil {
			return nil, err
		}
		return fs.Stat(vol, rel)
	}
}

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

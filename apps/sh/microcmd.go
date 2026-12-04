//go:build !plan9

package sh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	micro "github.com/micro-editor/micro/v2/godeep"

	"godeep/kernel/proc"
)

func init() {
	builtins["micro"] = builtin{"micro [OPTION]... VOLUME:PATH...: the micro editor (^S save, ^Q quit, ^E command bar, ^G help)", microCmd}
}

// microCmd runs micro (third_party/micro) on the terminal. micro works on
// paths through package os, which in godeep is a private scratch tree, so
// each file is copied there first and every save is copied back to its
// volume within a second (and once more when micro quits).
func microCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	if env.TTY == nil || env.In != nil || env.Out != nil {
		return errors.New("micro needs the terminal (not a pipe or redirection)")
	}
	tmp := os.TempDir()
	if err := os.MkdirAll(tmp, 0o777); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(tmp, "micro-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	files := filepath.Join(dir, "files")
	config := filepath.Join(dir, "config")
	if err := os.MkdirAll(config, 0o777); err != nil {
		return err
	}

	st := &microStage{env: env, files: files, synced: map[string][]byte{}, names: map[string]string{}}
	margs := []string{"-config-dir", config}
	optionValue := false // the previous argument was -option (it takes a value)
	for _, a := range args {
		switch {
		case optionValue:
			optionValue = false
			margs = append(margs, a)
			continue
		case strings.HasPrefix(a, "-"):
			if a != "-version" && a != "-options" && a != "-debug" && a != "-profile" && a != "-clean" {
				optionValue = true
			}
			margs = append(margs, a)
			continue
		case strings.HasPrefix(a, "+"):
			margs = append(margs, a) // +LINE[:COL] or +/REGEX
			continue
		}
		local, err := st.stage(ctx, a)
		if err != nil {
			return err
		}
		margs = append(margs, local)
	}

	t := &microTTY{ctx: ctx, env: env}
	var panicked any
	runCtx, stopSync := context.WithCancel(ctx)
	defer stopSync()
	p.Go(func(context.Context) {
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-tick.C:
				st.sync(ctx)
				t.checkSize()
			}
		}
	})
	err = micro.Run(ctx, micro.Options{
		Args: margs,
		TTY:  t,
		Out:  env.TTY,
		ReadLine: func() (string, error) {
			return env.TTY.ReadLine(ctx)
		},
		Go: func(fn func()) {
			p.Go(func(context.Context) {
				defer func() {
					// micro's own recover covers its editor loop; this keeps a
					// panic during start-up from killing the shell
					if r := recover(); r != nil {
						panicked = r
					}
				}()
				fn()
			})
		},
	})
	stopSync()
	st.sync(ctx)
	if panicked != nil {
		fmt.Fprintf(env.TTY, "micro: panic: %v\n", panicked)
	}
	for _, e := range st.errs {
		fmt.Fprintf(env.TTY, "micro: %v\n", e)
	}
	return err
}

// microStage maps godeep files into micro's scratch tree and back.
type microStage struct {
	env    Env
	files  string            // scratch root: files/VOLUME/PATH
	mu     sync.Mutex        // the sync goroutine and the final sync
	synced map[string][]byte // scratch path -> contents last on the volume
	names  map[string]string // scratch path -> VOLUME:PATH
	errs   []error
}

// stage copies arg (VOLUME:PATH or a shell path) into the scratch tree and
// returns micro's path for it. A file that doesn't exist yet stays absent,
// and micro creates it on the first save.
func (s *microStage) stage(ctx context.Context, arg string) (string, error) {
	vol, rel, isRoot, err := resolveShellPath(s.env, arg)
	if err != nil {
		return "", err
	}
	if isRoot || vol == "" {
		return "", fmt.Errorf("%s: not a file on a volume", arg)
	}
	local := filepath.Join(s.files, vol, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(local), 0o777); err != nil {
		return "", err
	}
	fsys, frel, err := openPath(ctx, s.env, arg)
	if err != nil {
		return "", err
	}
	data, err := fs.ReadFile(fsys, frel)
	switch {
	case err == nil:
		if err := os.WriteFile(local, data, 0o666); err != nil {
			return "", err
		}
		s.synced[local] = data
	case errors.Is(err, fs.ErrNotExist):
	default:
		return "", err
	}
	s.names[local] = vol + ":" + rel
	return local, nil
}

// sync writes every scratch file micro changed back to its volume. Files
// saved under other names in the scratch tree go to the same volume.
func (s *microStage) sync(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	filepath.WalkDir(s.files, func(local string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(local, "~") {
			return nil
		}
		data, err := os.ReadFile(local)
		if err != nil {
			return nil
		}
		if old, ok := s.synced[local]; ok && bytes.Equal(old, data) {
			return nil
		}
		name, ok := s.names[local]
		if !ok {
			rel, err := filepath.Rel(s.files, local)
			if err != nil {
				return nil
			}
			vol, rest, _ := strings.Cut(filepath.ToSlash(rel), "/")
			name = vol + ":" + path.Clean(rest)
			s.names[local] = name
		}
		w, wrel, err := writable(ctx, s.env, name)
		if err == nil {
			err = w.WriteFile(wrel, data)
		}
		if err != nil {
			s.errs = append(s.errs, fmt.Errorf("saving %s: %w", name, err))
			s.synced[local] = data // report once per change
			return nil
		}
		s.synced[local] = data
		return nil
	})
}

// microTTY is the godeep terminal as tcell sees it: the TTY's raw byte
// stream while micro is on screen.
type microTTY struct {
	ctx context.Context
	env Env

	mu         sync.Mutex
	raw        <-chan byte
	release    func()
	stop       chan struct{}
	cols, rows int    // from the terminal's reply when the TTY doesn't know
	early      []byte // typed while the size query waited
	resized    func()
	lastC      int
	lastR      int
}

var errMicroStopped = errors.New("terminal released")

func (t *microTTY) Start() error {
	raw, release, err := t.env.TTY.Raw()
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.raw, t.release, t.stop = raw, release, make(chan struct{})
	if c, _ := t.env.TTY.Size(); c == 0 && t.cols == 0 {
		t.cols, t.rows, t.early = terminalSize(t.ctx, t.env, raw)
	}
	t.lastC, t.lastR = t.sizeLocked()
	return nil
}

func (t *microTTY) Stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.release != nil {
		t.release()
		close(t.stop)
		t.release, t.raw = nil, nil
	}
}

func (t *microTTY) Read(b []byte) (int, error) {
	t.mu.Lock()
	if len(t.early) > 0 {
		n := copy(b, t.early)
		t.early = t.early[n:]
		t.mu.Unlock()
		return n, nil
	}
	raw, stop := t.raw, t.stop
	t.mu.Unlock()
	if raw == nil {
		return 0, errMicroStopped
	}
	select {
	case c := <-raw:
		b[0] = c
		n := 1
		for n < len(b) {
			select {
			case c := <-raw:
				b[n] = c
				n++
			default:
				return n, nil
			}
		}
		return n, nil
	case <-stop:
		return 0, errMicroStopped
	case <-t.ctx.Done():
		return 0, t.ctx.Err()
	}
}

func (t *microTTY) Write(b []byte) (int, error) { return t.env.TTY.Write(b) }

func (t *microTTY) Size() (int, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sizeLocked()
}

func (t *microTTY) sizeLocked() (int, int) {
	if c, r := t.env.TTY.Size(); c > 0 && r > 0 {
		return c, r
	}
	return t.cols, t.rows
}

func (t *microTTY) NotifyResize(resized func()) {
	t.mu.Lock()
	t.resized = resized
	t.mu.Unlock()
}

// checkSize tells tcell when an SSH window or the console changed size.
func (t *microTTY) checkSize() {
	t.mu.Lock()
	c, r := t.sizeLocked()
	changed := c != t.lastC || r != t.lastR
	t.lastC, t.lastR = c, r
	fn := t.resized
	t.mu.Unlock()
	if changed && fn != nil {
		fn()
	}
}

package godev

import (
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Hot reload, in place of air and its .air*.toml files: poll the sources'
// modification times, and when one changes rebuild and restart.

// watch is one hot-reload loop.
type watch struct {
	dirs  []string // under the repository
	exts  []string // file extensions that count (.go, .s, â€¦)
	skip  []string // directories never looked in
	build func(r *Run) error
	start func(r *Run) *exec.Cmd // the program to (re)start; nil: none (godev hot boots the VM in build)
}

func init() {
	add("hot", "rebuild and reboot the Parallels VM whenever a .go/.s/.c/.h changes (starts clipd)", func(r *Run, _ []string) error {
		startClipd(r)
		return hotLoop(r, watch{
			dirs: []string{"."},
			exts: []string{".go", ".s", ".c", ".h"},
			skip: []string{"bin", "docs", "examples", "goos-godeep-goarch-arm64", ".git"},
			build: func(r *Run) error {
				return r.With().Do("parallels")
			},
		})
	})
	add("hot-gofar", "rebuild and restart godeep gofar --gui on 127.0.0.1:8088 whenever apps/gofar or cmd/gofar changes", func(r *Run, _ []string) error {
		bin := hostBin() + "/godeep" + exe(runtime.GOOS)
		return hotLoop(r, watch{
			dirs:  []string{"apps/gofar", "cmd/gofar"},
			exts:  []string{".go", ".html", ".css", ".js"},
			build: func(r *Run) error { return r.With().Do("hosted") },
			start: func(r *Run) *exec.Cmd {
				return r.cmdIn(r.root, r.Path(bin), "gofar", "--gui", "--no-open", "-addr", "127.0.0.1:8088")
			},
		})
	})
	add("hot-hosted", "rebuild and restart godeep whenever a .go/.s changes (the Windows Gio window, or the terminal)", func(r *Run, _ []string) error {
		bin := hostBin() + "/godeep" + exe(runtime.GOOS)
		return hotLoop(r, watch{
			dirs:  []string{"."},
			exts:  []string{".go", ".s"},
			skip:  []string{"bin", "docs", "examples", "goos-godeep-goarch-arm64", ".git"},
			build: func(r *Run) error { return r.With().Do("hosted") },
			start: func(r *Run) *exec.Cmd { return r.cmdIn(r.root, r.Path(bin)) },
		})
	})
	add("gooutside-hot", "rebuild and rerun godeep gooutside ($GOOUTSIDE_ADDR $GOOUTSIDE_SUB [CMD]) when the client changes", func(r *Run, _ []string) error {
		bin := "bin/hot/godeep" + exe(runtime.GOOS)
		return hotLoop(r, watch{
			dirs:  []string{"cmd/godeep", "pkg/gooutside"},
			exts:  []string{".go"},
			build: func(r *Run) error { return r.Go(nil, "build", "-o", bin, "./cmd/godeep") },
			start: func(r *Run) *exec.Cmd {
				args := []string{"gooutside", r.V("GOOUTSIDE_ADDR"), r.V("GOOUTSIDE_SUB")}
				if r.V("GOOUTSIDE_SUB") == "exec" {
					cmd := r.V("CMD")
					if cmd == "" {
						cmd = "ps"
					}
					args = append(args, cmd)
				}
				return r.cmdIn(r.root, r.Path(bin), args...)
			},
		})
	})
	add("logrecv-hot", "rebuild and restart godeep logrecv whenever tools/logrecv changes", func(r *Run, _ []string) error {
		bin := "bin/hot/godeep" + exe(runtime.GOOS)
		return hotLoop(r, watch{
			dirs:  []string{"tools/logrecv"},
			exts:  []string{".go", ".html"},
			build: func(r *Run) error { return r.Go(nil, "build", "-o", bin, "./cmd/godeep") },
			start: func(r *Run) *exec.Cmd {
				return r.cmdIn(r.root, r.Path(bin), "logrecv")
			},
		})
	})
}

// hotLoop builds, starts, and does it again on every change until ^C.
func hotLoop(r *Run, w watch) error {
	var child *exec.Cmd
	stop := func() {
		if child == nil || child.Process == nil {
			return
		}
		interrupt(child.Process)
		done := make(chan struct{})
		go func() { child.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
			child.Process.Kill()
			<-done
		}
		child = nil
	}
	defer stop()
	last := snapshot(r, w)
	for {
		stamp := time.Now().Format("15:04:05")
		if err := w.build(r); err != nil {
			fmt.Fprintf(os.Stderr, "[%s] hot: build failed: %v (waiting for the next change)\n", stamp, err)
		} else if w.start != nil {
			stop()
			child = w.start(r)
			child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
			if err := child.Start(); err != nil {
				fmt.Fprintf(os.Stderr, "[%s] hot: %v\n", stamp, err)
				child = nil
			} else {
				fmt.Fprintf(os.Stderr, "[%s] hot: running %s\n", stamp, filepath.Base(child.Path))
			}
		}
		fmt.Fprintf(os.Stderr, "[%s] hot: watching %s (^C stops)\n", time.Now().Format("15:04:05"), strings.Join(w.dirs, " "))
	wait:
		for {
			select {
			case <-r.ctx.Done():
				return nil
			case <-time.After(500 * time.Millisecond):
			}
			if s := snapshot(r, w); s != last {
				time.Sleep(300 * time.Millisecond) // let an editor finish saving
				last = snapshot(r, w)
				break wait
			}
		}
	}
}

// snapshot sums the watched files' names, sizes and times: any edit,
// new file or deletion changes it.
func snapshot(r *Run, w watch) string {
	var b strings.Builder
	for _, d := range w.dirs {
		filepath.WalkDir(r.Path(d), func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if e.IsDir() {
				for _, s := range w.skip {
					if e.Name() == s && p != r.Path(d) {
						return filepath.SkipDir
					}
				}
				return nil
			}
			if strings.HasSuffix(p, "_test.go") || !hasExt(p, w.exts) {
				return nil
			}
			if fi, err := e.Info(); err == nil {
				fmt.Fprintf(&b, "%s %d %d\n", p, fi.Size(), fi.ModTime().UnixNano())
			}
			return nil
		})
	}
	return b.String()
}

func hasExt(p string, exts []string) bool {
	for _, e := range exts {
		if strings.HasSuffix(p, e) {
			return true
		}
	}
	return false
}

// startClipd runs the clipboard bridge for the session unless something
// already listens on :5641. It ends with godev.
func startClipd(r *Run) {
	if c, err := net.DialTimeout("tcp", "127.0.0.1:5641", 200*time.Millisecond); err == nil {
		c.Close()
		return
	}
	c := r.cmdIn(r.root, "go", "run", "./cmd/godeep", "clipd")
	if err := c.Start(); err == nil {
		fmt.Fprintln(os.Stderr, "hot: clipd on :5641")
	}
}

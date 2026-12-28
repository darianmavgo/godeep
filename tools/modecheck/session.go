package main

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/darianmavgo/gomium/web/debuglog"
)

// session opens Chrome in a window for a person, with a new profile of its own,
// and writes what it does into dir until the window is closed. Nothing drives
// this Chrome, and no switch tells sites that it is watched. The logs have the
// cookies as they are: dir is for a private place.
func session(o logOptions, want, dir string, args []string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	dir, err := filepath.Abs(dir) // Chrome has a working folder of its own
	if err != nil {
		return err
	}
	file := func(name string) string { return filepath.Join(dir, name) }
	if _, err := os.Stat(file("net.json.gz")); err == nil {
		return fmt.Errorf("%s has a session already", dir)
	}
	profile, err := os.MkdirTemp("", "modecheck-session-*")
	if err != nil {
		return err
	}
	defer removeSoon(profile)
	capture := "IncludeSensitive"
	if o.private {
		capture = "Default"
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	program, first := o.chrome, []string{}
	if o.behind { // a program can't ask Windows for that itself in Go
		program, first = "cmd", []string{"/c", "start", "/min", "/wait", filepath.FromSlash(o.chrome)}
	}
	cmd := exec.Command(program, append(first, append([]string{"--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check",
		"--enable-logging", "--v=0", "--log-file=" + file("chrome.log"),
		"--log-net-log=" + file("net.json"), "--net-log-capture-mode=" + capture, "--net-log-max-size-mb=2000",
		"--trace-startup=-*,devtools.timeline,blink.user_timing", "--trace-startup-duration=0",
		"--trace-startup-file=" + file("trace.json"), "--trace-startup-format=json"}, args...)...)...)
	if err := cmd.Start(); err != nil {
		return err
	}
	fmt.Printf("%s is open and logs to %s until its window is closed (process %d)\n", o.chrome, dir, cmd.Process.Pid)
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err = <-ended:
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		<-ended
		err = errors.New("stopped before the window was closed: the logs may lack their end")
	}
	var serr error
	events, browser, rerr := readLogs(dir, !o.private, func(offset float64) (kept []ticks) {
		kept, serr = readStorage(profile, !o.private, offset)
		return kept
	})
	rerr = errors.Join(rerr, serr)
	if rerr == nil {
		rerr = writeLog(file("chromium.jsonl"), events)
		fmt.Printf("%s: %d events\n", browser, len(events))
	}
	err = errors.Join(err, rerr)
	for _, name := range []string{"net.json", "trace.json", "chrome.log", "chromium.jsonl"} {
		err = errors.Join(err, pack(file(name)))
	}
	return err
}

// readLogs reads the logs of Chrome in dir, with what else is known of it.
func readLogs(dir string, whole bool, more func(offset float64) []ticks) (events []debuglog.Event, browser string, err error) {
	open := func(name string, read func(io.Reader) error) {
		f, oerr := os.Open(filepath.Join(dir, name))
		if oerr != nil {
			err = errors.Join(err, oerr)
			return
		}
		defer f.Close()
		err = errors.Join(err, read(f))
	}
	var net, trace, console, others []ticks
	var offset float64
	open("net.json", func(r io.Reader) (err error) { net, browser, offset, err = readNet(r, whole); return })
	open("trace.json", func(r io.Reader) (err error) { trace, err = readTrace(r); return })
	open("chrome.log", func(r io.Reader) (err error) { console, err = readConsole(r, offset, time.Now()); return })
	if err != nil {
		return nil, browser, err
	}
	if more != nil {
		others = more(offset)
	}
	return inOrder(browser, net, trace, console, others), browser, nil
}

const mostInAFile = 90 << 20 // GitHub takes no file over 100 MB

// pack compresses the file at path, in parts if one would be too large:
// cat NAME.gz* | gzip -d. The file itself goes when that is done.
func pack(path string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	p := &parts{path: path + ".gz"}
	z := gzip.NewWriter(p)
	_, err = io.Copy(z, in)
	in.Close()
	if err = errors.Join(err, z.Close(), p.Close()); err != nil {
		return err
	}
	removeSoon(path)
	return nil
}

type parts struct {
	path string
	f    *os.File
	n    int
	size int
}

func (p *parts) Write(b []byte) (int, error) {
	if p.f == nil || p.size+len(b) > mostInAFile {
		if err := p.Close(); err != nil {
			return 0, err
		}
		name := p.path
		if p.n++; p.n > 1 {
			name += fmt.Sprintf(".%02d", p.n)
		}
		f, err := os.Create(name)
		if err != nil {
			return 0, err
		}
		p.f, p.size = f, 0
	}
	n, err := p.f.Write(b)
	p.size += n
	return n, err
}

func (p *parts) Close() error {
	if p.f == nil {
		return nil
	}
	f := p.f
	p.f = nil
	return f.Close()
}

// removeSoon deletes dir; the children of a browser hold it for a moment.
func removeSoon(dir string) {
	for range 100 {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	fmt.Fprintln(os.Stderr, "modecheck: could not delete", dir)
}

func versionOK(browser, want string, any bool) error {
	if any || browser == want {
		return nil
	}
	return fmt.Errorf("this is %s, and Gomium is measured against %s: name another program with -chrome, or allow it with -any-version", browser, want)
}

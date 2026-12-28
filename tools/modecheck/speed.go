package main

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/pprof"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"godeep/apps/gomium"
	"godeep/apps/gomium/gomiumgio"
	"godeep/pkg/panel"
	"github.com/darianmavgo/gomium/web/cookies"
	"github.com/darianmavgo/gomium/web/fetch"
)

// How long saved sites take to load in both browsers, by what each tells its
// pages. The site is served by this program, and each load is by a browser of
// its own that has nothing in its cache. Gomium is its window, with all but the
// last step of drawing.

// timesScript is what a page knows of its own loading, in milliseconds.
const timesScript = `(() => { const n = performance.getEntriesByType("navigation")[0] || {}, p = performance.getEntriesByName("first-contentful-paint")[0];
	return JSON.stringify({Answer: n.responseStart || 0, Parsed: n.domInteractive || 0, Ready: n.domContentLoadedEventStart || 0, Load: n.loadEventStart || 0, Picture: p ? p.startTime : 0, Files: performance.getEntriesByType("resource").length}) })()`

type loadTimes struct {
	Answer, Picture, Parsed, Ready, Load float64 // milliseconds
	Files                                int
	Busy                                 float64 // of Chromium's main thread
	CPU                                  float64 // of all of Gomium's threads
}

const (
	speedAt   = "GODEEP_SPEED_AT" // for the program that is Gomium: the server, and the certificate it has
	speedCert = "GODEEP_SPEED_CERT"
)

// speed measures sites, each runs times in turns, and prints the middle ones.
func speed(o logOptions, sites []string, runs int) error {
	if err := os.MkdirAll(o.out, 0o755); err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(w, "site\tbrowser\tanswer\tpicture\tDOMContentLoaded\tload\tfiles\tbusy\t")
	var errs []error
	for _, site := range sites {
		var of [2][]loadTimes
		for range runs {
			for i, run := range []func(context.Context, logOptions, *logSite) (loadTimes, error){chromeTimes, gomiumTimes} {
				t, err := func() (loadTimes, error) {
					ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
					defer cancel()
					s, err := openLogSite(site)
					if err != nil {
						return loadTimes{}, err
					}
					defer s.close()
					if s.saved == nil {
						return loadTimes{}, errors.New("isn't a saved site")
					}
					return run(ctx, o, s)
				}()
				if err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", site, err))
					continue
				}
				of[i] = append(of[i], t)
			}
		}
		for i, name := range []string{"Chromium", "Gomium"} {
			mid := func(f func(loadTimes) float64) string {
				var l []float64
				for _, t := range of[i] {
					if v := f(t); v > 0 {
						l = append(l, v)
					}
				}
				if len(l) == 0 {
					return "-"
				}
				slices.Sort(l)
				return fmt.Sprintf("%.0f", math.Round(l[len(l)/2]))
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t\n", filepath.Base(site), name, mid(func(t loadTimes) float64 { return t.Answer }), mid(func(t loadTimes) float64 { return t.Picture }),
				mid(func(t loadTimes) float64 { return t.Ready }), mid(func(t loadTimes) float64 { return t.Load }), mid(func(t loadTimes) float64 { return float64(t.Files) }), mid(func(t loadTimes) float64 { return t.Busy + t.CPU }))
		}
		w.Flush()
	}
	fmt.Println("Milliseconds, the middle of the runs. Busy is Chromium's main thread, but all threads of Gomium.")
	return errors.Join(errs...)
}

func chromeTimes(ctx context.Context, o logOptions, s *logSite) (t loadTimes, err error) {
	dir, err := os.MkdirTemp("", "modecheck-speed-*")
	if err != nil {
		return t, err
	}
	defer removeSoon(dir)
	pin, err := thePin()
	if err != nil {
		return t, err
	}
	cmd := exec.CommandContext(ctx, o.chrome, "--headless=new", "--mute-audio", "--user-data-dir="+dir, "--no-first-run",
		"--no-default-browser-check", "--ignore-certificate-errors-spki-list="+pin, "--window-size=1280,800", "--disable-extensions",
		"--disable-background-networking", "--disable-component-update", "--disable-sync", "--remote-debugging-port=0",
		"--host-resolver-rules=MAP * "+s.saved.at+" , EXCLUDE localhost , EXCLUDE 127.0.0.1", "about:blank")
	if err := cmd.Start(); err != nil {
		return t, err
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	tools, err := attach(ctx, dir)
	if err != nil {
		return t, err
	}
	defer tools.close()
	if err := tools.open(ctx, s.start); err != nil {
		return t, err
	}
	if err := tools.send(ctx, tools.tab, "Performance.enable", nil); err != nil {
		return t, err
	}
	err = s.settled(ctx, time.Sleep, func() (string, error) {
		m, err := tools.call(ctx, tools.tab, "Runtime.evaluate", map[string]any{"expression": timesScript})
		text, _ := m.Result.Result.Value.(string)
		return text, err
	}, &t)
	m, merr := tools.call(ctx, tools.tab, "Performance.getMetrics", nil)
	for _, v := range m.Result.Metrics {
		if v.Name == "TaskDuration" {
			t.Busy = v.Value * 1000
		}
	}
	return t, errors.Join(err, merr)
}

// settled waits until the page has loaded and asks for nothing more, and reads its times.
func (l *logSite) settled(ctx context.Context, wait func(time.Duration), eval func() (string, error), t *loadTimes) error {
	for begun := time.Now(); ; {
		l.quiet(ctx, wait)
		text, err := eval()
		if err == nil && text != "" {
			err = json.Unmarshal([]byte(text), t)
		}
		if err == nil && t.Load > 0 || ctx.Err() != nil || time.Since(begun) > 2*longest {
			return err
		}
	}
}

func gomiumTimes(ctx context.Context, o logOptions, s *logSite) (t loadTimes, err error) {
	self, err := os.Executable()
	if err != nil {
		return t, err
	}
	cert, err := theCert()
	if err != nil {
		return t, err
	}
	args := []string{"-mode", o.mode, "-speed"}
	if o.profile {
		args = append(args, "-profile", "-out", o.out)
	}
	cmd := exec.CommandContext(ctx, self, append(args, s.start)...)
	cmd.Env = append(os.Environ(), speedAt+"="+s.saved.at, speedCert+"="+base64.StdEncoding.EncodeToString(cert.Leaf.Raw))
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return t, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return t, err
	}
	if err := cmd.Start(); err != nil {
		return t, err
	}
	// It is asked for its times by a line, as it can't see when the server rests.
	lines := json.NewDecoder(out)
	err = s.settled(ctx, time.Sleep, func() (string, error) {
		if _, err := io.WriteString(in, "?\n"); err != nil {
			return "", err
		}
		var text string
		err := lines.Decode(&text)
		return text, err
	}, &t)
	in.Close()
	err = errors.Join(err, cmd.Wait())
	if cmd.ProcessState != nil {
		t.CPU = float64((cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()).Milliseconds())
	}
	return t, err
}

// speedOfGomium is the program that gomiumTimes starts: it opens a window that
// isn't shown on target, and answers each line with what the page says.
func speedOfGomium(o logOptions, target string) error {
	der, err := base64.StdEncoding.DecodeString(os.Getenv(speedCert))
	if err != nil {
		return err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	x509.SetFallbackRoots(pool)
	if o.profile {
		u, _, _ := strings.Cut(strings.TrimPrefix(target, "https://"), "/")
		f, err := os.Create(filepath.Join(o.out, u+".pprof"))
		if err != nil {
			return err
		}
		defer f.Close()
		if err := pprof.StartCPUProfile(f); err != nil {
			return err
		}
		defer pprof.StopCPUProfile()
	}
	ctx := context.Background()
	m, err := gomium.ModeHere(ctx, nil, o.mode)
	if err != nil {
		return err
	}
	at := os.Getenv(speedAt)
	f := &fetch.Fetcher{Cookies: cookies.NewCookieJar(), Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, at)
	}}
	f.SetMode(m)
	rgb := func(r, g, b uint8) color.NRGBA { return color.NRGBA{R: r, G: g, B: b, A: 0xff} }
	win := gomiumgio.New(panel.Theme(rgb(0x2b, 0x2d, 0x31), rgb(0xe8, 0xea, 0xed), rgb(0x00, 0xbc, 0xd7), nil, nil),
		gomiumgio.Options{Fetcher: f, Go: func(_ string, fn func()) { go fn() }}, target)
	defer win.Closed()

	asked := make(chan bool)
	go func() {
		defer close(asked)
		var b [1]byte
		for {
			if _, err := os.Stdin.Read(b[:]); err != nil {
				return
			}
			if b[0] == '\n' {
				asked <- true
			}
		}
	}()
	var ops op.Ops
	var router input.Router
	waiting := false
	for {
		begun := time.Now()
		ops.Reset()
		win.Frame(layout.Context{Ops: &ops, Now: begun, Source: router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(1280, 900))})
		router.Frame(&ops)
		if waiting {
			if p := win.Page(); p != nil && p.Runtime != nil { // else it is at work
				text, err := p.EvalConsole(timesScript)
				if err != nil {
					return err
				}
				// A console shows text in quotes.
				if err := json.NewEncoder(os.Stdout).Encode(json.RawMessage(text)); err != nil {
					return err
				}
				waiting = false
			}
		}
		// As a screen with 60 pictures a second, and only when there is something new.
		rest := time.Hour
		if t, ok := router.WakeupTime(); ok {
			rest = time.Until(t)
		}
		if waiting {
			rest = 0
		}
		time.Sleep(time.Until(begun.Add(time.Second / 60)))
		rest -= time.Since(begun)
		select {
		case <-win.Wake():
		case <-time.After(rest):
		case _, ok := <-asked:
			if !ok {
				return nil
			}
			waiting = true
		}
	}
}

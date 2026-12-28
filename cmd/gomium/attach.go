package gomium

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"godeep/apps/gomium"
	"godeep/apps/gomium/gomiumgio"
	"godeep/board/inherited"
	"godeep/fs/hostdir"
	"godeep/pkg/panel"
	"github.com/darianmavgo/gomium/web/devtools/attach"

	"image/color"
)

// attaching lets clients from outside drive the browser: --remote-debugging-port and
// --remote-debugging-pipe. Main has seen to it that the data isn't the person's own.
type attaching struct {
	b     *browser
	all   *gomiumgio.Profiles
	alone func(name string) *gomiumgio.Profile

	mu    sync.Mutex
	on    bool
	stops []func()
	err   error
}

// begin is told of each profile that gets a window. The first one of a start is what clients
// have if they name none.
func (a *attaching) begin(p *gomiumgio.Profile) {
	a.mu.Lock()
	defer a.mu.Unlock()
	o := a.b.opts
	if a.on || !o.Attaches() {
		return
	}
	a.on = true
	start := func(_ string, fn func()) { go fn() }
	served := a.all.ServeOutside(p, &gomiumgio.Outside{
		Open:    func(p *gomiumgio.Profile, made func(*gomiumgio.Window)) { a.b.openFor(p, "", made) },
		Context: a.alone,
		Go:      start,
	})
	if o.DebugPipe {
		in, out, err := pipes(o)
		if err != nil {
			a.err = errors.Join(a.err, fmt.Errorf("--remote-debugging-pipe: %w", err))
			served.Do(func() { served.Quit() })
		} else {
			ctx, stop := context.WithCancel(a.b.ctx)
			a.stops = append(a.stops, stop)
			go func() {
				_ = attach.Pipe(ctx, served, in, out, start)
				if ctx.Err() == nil { // the one that began the browser has gone
					served.Do(func() { served.Quit() })
				}
			}()
		}
	}
	if o.DebugPort < 0 {
		return
	}
	l, err := attach.Listen(o.DebugPort)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Cannot start http server for devtools.", err)
		return
	}
	s := attach.Serve(l, served, strings.Split(o.DebugOrigins, ","), start)
	a.stops = append(a.stops, s.Close)
	fmt.Fprintf(os.Stderr, "\nDevTools listening on %s\n", s.Address())
	if o.DebugPort == 0 {
		if err := writeOver(filepath.Join(hostdir.UserData(), "DevToolsActivePort"), s.ActivePort()); err != nil {
			fmt.Fprintln(os.Stderr, "Error writing DevTools active port to file", err)
		}
	}
}

// writeOver takes the place of what is there, a link too.
func writeOver(path, text string) error {
	f, err := os.CreateTemp(filepath.Dir(path), "port")
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// end lets the clients go.
func (a *attaching) end() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, stop := range a.stops {
		stop()
	}
	if a.on {
		a.all.ServeOutside(nil, nil)
	}
	a.stops, a.on = nil, false
}

func (a *attaching) failed() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.err
}

// pipes are what the client writes to and reads from.
func pipes(o *gomium.CLIOptions) (in, out *os.File, err error) {
	if o.DebugPipes == "" {
		if in, err = inherited.File(3); err == nil {
			out, err = inherited.File(4)
		}
		return in, out, err
	}
	first, second, _ := strings.Cut(o.DebugPipes, ",")
	a, err1 := strconv.ParseUint(strings.TrimSpace(first), 10, 64)
	b, err2 := strconv.ParseUint(strings.TrimSpace(second), 10, 64)
	if err := errors.Join(err1, err2); err != nil {
		return nil, nil, err
	}
	if in, err = inherited.Handle(a); err == nil {
		out, err = inherited.Handle(b)
	}
	return in, out, err
}

// headless runs a window that isn't on the screen until it is closed. It asks nobody anything and
// makes no sound.
func (b *browser) headless(profile *gomiumgio.Profile, target string, made func(*gomiumgio.Window)) error {
	rgb := func(r, g, b uint8) color.NRGBA { return color.NRGBA{R: r, G: g, B: b, A: 0xff} }
	th := panel.Theme(rgb(0x2b, 0x2d, 0x31), rgb(0xe8, 0xea, 0xed), rgb(0x00, 0xbc, 0xd7), nil, nil)
	closed := make(chan struct{})
	size := image.Point{}
	if b.opts.Sized {
		size = image.Pt(b.opts.Width, b.opts.Height)
	}
	at := gomiumgio.NewUnshown(size, float32(b.opts.Scale))
	var once sync.Once
	var w *gomiumgio.Window
	w = gomiumgio.New(th, gomiumgio.Options{
		ReadFile:   func(_ context.Context, path string) ([]byte, error) { return os.ReadFile(path) },
		DownloadTo: downloadTo,
		NewWindow:  b.open,
		Profile:    profile,
		Store:      b.st,
		Unseen:     true,

		Place:      at.Place,
		Shape:      at.Shape(),
		Fullscreen: at.Fullscreen(),

		AllowPopups: b.opts.AllPopups,
		NoVP9:       !gomium.VP9(b.ctx, b.st, false),
		Go:          func(_ string, fn func()) { go fn() },
		Close: func() {
			if w.MayClose() {
				once.Do(func() { close(closed) })
			}
		},
	}, target)
	if made != nil {
		made(w)
	}
	w.Headless(b.ctx, at, closed)
	w.Closed()
	return nil
}

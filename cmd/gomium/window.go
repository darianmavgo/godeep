package gomium

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"image/color"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/app"
	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/op"

	"godeep/apps/gomium"
	"godeep/apps/gomium/gomiumgio"
	"godeep/board/keyboard"
	"godeep/board/speakers"
	"godeep/fs/hostdir"
	"godeep/pkg/panel"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/cookies"
	"github.com/darianmavgo/gomium/web/debuglog"
	"github.com/darianmavgo/gomium/web/devtools"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

// window is Gomium's window without godeep's desktop around it.
// saveAs saves in the Downloads folder.
func saveAs(mode fs.FileMode) func(context.Context, string, []byte) (string, error) {
	return func(_ context.Context, name string, data []byte) (string, error) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return saveIn(filepath.Join(home, "Downloads"), name, data, mode)
	}
}

// beginDownload begins one in the Downloads folder.
func beginDownload(_ context.Context, name string) (gomiumgio.DownloadFile, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	f, err := beginIn(filepath.Join(home, "Downloads"), name)
	if err != nil {
		return nil, err
	}
	return f, nil
}

// downloadTo begins one in a folder that a client of the developer tools has named.
func downloadTo(_ context.Context, folder, name string) (gomiumgio.DownloadFile, error) {
	folder, err := filepath.Abs(folder)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return nil, err
	}
	f, err := beginIn(folder, name)
	if err != nil {
		return nil, err
	}
	f.over = true
	return f, nil
}

func window(opts *gomium.CLIOptions) {
	if opts.Headless { // there is no system to give the main goroutine to
		if err := runWindow(context.Background(), opts, hostStore(false)); err != nil {
			fmt.Fprintln(os.Stderr, "gomium:", err)
			os.Exit(1)
		}
		return
	}
	go func() {
		if err := runWindow(context.Background(), opts, hostStore(false)); err != nil {
			fmt.Fprintln(os.Stderr, "gomium:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}()
	app.Main()
}

// logFile writes a debug log as it comes: a host's file can grow.
type logFile struct {
	mu    sync.Mutex
	f     *os.File
	w     *bufio.Writer
	saved time.Time
}

func (l *logFile) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n, err := l.w.Write(b)
	if time.Since(l.saved) > time.Second { // a window can stay open for long, or end badly
		l.saved = time.Now()
		err = errors.Join(err, l.w.Flush())
	}
	return n, err
}

func (l *logFile) close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return errors.Join(l.w.Flush(), l.f.Close())
}

func runWindow(ctx context.Context, opts *gomium.CLIOptions, st *settings.Store) (err error) {
	m, err := gomium.ModeHere(ctx, st, opts.Mode)
	if err != nil {
		return err
	}
	var l *debuglog.Log
	if opts.DebugLog != "" {
		file, ferr := os.Create(opts.DebugLog)
		if ferr != nil {
			return ferr
		}
		out := &logFile{f: file, w: bufio.NewWriterSize(file, 1<<16)}
		defer func() { err = errors.Join(err, out.close()) }()
		l = debuglog.New(out, "Gomium as "+m.Name+" "+m.Get("browser_identity.version"))
		if opts.DebugSecrets {
			l.WithSecrets()
		}
	}
	target := opts.Target
	if target == "" {
		target = gomiumgio.HomeURL
	}
	var f *fetch.Fetcher // of the normal windows, from the first one on
	fresh := func(m *mode.Mode) *fetch.Fetcher {
		f := &fetch.Fetcher{Cookies: cookies.NewCookieJar()}
		if opts.Headless { // Chromium says so too
			m = m.With("browser_identity.user_agent", strings.Replace(m.Get("browser_identity.user_agent"), " Chrome/", " HeadlessChrome/", 1))
		}
		if opts.Driven() {
			f.Automated = func(time.Time) bool { return true }
		}
		f.SetMode(m)
		f.SetDebug(l)
		return f
	}
	b := &browser{ctx: ctx, opts: opts, st: st}
	all := gomiumgio.Profiles{Restarted: func() {
		f = nil
		b.lets.end()
	}}
	alone := func(name string) *gomiumgio.Profile {
		return all.UseIncognito(name, func() *fetch.Fetcher {
			if f != nil {
				return fresh(f.Mode())
			}
			return fresh(devtools.Flagged(ctx, st, m))
		})
	}
	b.lets = &attaching{b: b, all: &all, alone: alone}
	b.profile = func(incognito bool) *gomiumgio.Profile {
		var p *gomiumgio.Profile
		if incognito {
			p = alone(m.WithoutPreferences())
		} else {
			p = all.Use(m.WithoutPreferences(), func() *fetch.Fetcher {
				if f == nil {
					f = fresh(devtools.Flagged(ctx, st, m))
				}
				return f
			})
		}
		b.lets.begin(p)
		return p
	}
	b.open(target, opts.Incognito, nil)
	err = b.wait()
	b.lets.end()
	return errors.Join(err, b.lets.failed())
}

// browser is the windows of this program. They share one profile, and the
// program ends with the last of them.
type browser struct {
	ctx     context.Context
	opts    *gomium.CLIOptions
	st      *settings.Store
	profile func(incognito bool) *gomiumgio.Profile
	lets    *attaching

	wg  sync.WaitGroup
	mu  sync.Mutex
	err error
}

// open opens one more window. The one that asks for it is still open.
func (b *browser) open(target string, incognito bool, made func(*gomiumgio.Window)) {
	b.openFor(b.profile(incognito), target, made) // the profile before the window that asks can close
}

func (b *browser) openFor(profile *gomiumgio.Profile, target string, made func(*gomiumgio.Window)) {
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		run := b.window
		if b.opts.Headless {
			run = b.headless
		}
		if err := run(profile, target, made); err != nil {
			b.mu.Lock()
			b.err = errors.Join(b.err, err)
			b.mu.Unlock()
		}
	}()
}

func (b *browser) wait() error {
	b.wg.Wait()
	return b.err
}

// window runs a window until it is closed.
func (b *browser) window(profile *gomiumgio.Profile, target string, made func(*gomiumgio.Window)) error {
	win := new(app.Window)
	title := "Gomium"
	if profile.Incognito() {
		title = gomiumgio.IncognitoTitle
	}
	win.Option(app.Title(title), app.Size(1400, 900))
	var handle atomic.Uintptr
	frame := ownFrame(win)
	rgb := func(r, g, b uint8) color.NRGBA { return color.NRGBA{R: r, G: g, B: b, A: 0xff} }
	// The colors of godeep's default style, kernel/wm/styles/godeep.gss.
	th := panel.Theme(rgb(0x2b, 0x2d, 0x31), rgb(0xe8, 0xea, 0xed), rgb(0x00, 0xbc, 0xd7), nil, nil)
	gopt := gomiumgio.Options{
		AllowPopups:    b.opts.AllPopups,
		ReadFile:       func(_ context.Context, path string) ([]byte, error) { return os.ReadFile(path) },
		SaveDownload:   saveAs(0o644),
		CreateDownload: beginDownload,
		DownloadTo:     downloadTo,
		SaveAs:         func(ctx context.Context, path string) (string, error) { return askSavePath(ctx, handle.Load(), path) },
		WriteFile:      writeFile,
		ChooseFolder:   func(ctx context.Context) (string, error) { return folderPath(ctx, handle.Load()) },
		OpenFolder:     func(path string) (devtools.Folder, error) { return hostdir.OpenFolder(path) },
		ChooseFiles: func(ctx context.Context, ask content.FileAsk) ([]content.ChosenFile, error) {
			return chooseFiles(ctx, handle.Load(), ask)
		},
		Files:     &gomiumgio.FileManager{Exists: isFile, Show: showFile, Delete: os.Remove, SaveOwn: saveAs(0o600)},
		NewWindow: b.open,

		CopiesPictures: runtime.GOOS == "windows",
		AltGr:          func(n key.Name, shift bool) bool { return keyboard.AltGr(string(n), shift) },

		Profile:   profile,
		Store:     b.st,
		NoVP9:     !gomium.VP9(b.ctx, b.st, false),
		MediaLog:  func(s string) { fmt.Fprintln(os.Stderr, "gomium:", s) },
		Go:        func(_ string, fn func()) { go fn() },
		Close:     func() { win.Perform(system.ActionClose) },
		Raise:     func() { win.Perform(system.ActionRaise) },
		OpenFloat: b.float,
		OpenTools: b.tools,

		Frame: frame.strip,
		Place: func() (gomiumgio.Place, bool) {
			p, ok := win.Place()
			return gomiumgio.Place(p), ok
		},
		Shape:      frame.shape(),
		Fullscreen: &gomiumgio.Fullscreen{Set: frame.setFull, On: frame.isFull},
	}
	if out := speakers.New(); out != nil && !b.opts.MuteAudio {
		out.Log = gopt.MediaLog
		gopt.Sound, gopt.SoundDelay, gopt.SoundClock = out.Play, out.Delay(), out.Delay
	}
	w := gomiumgio.New(th, gopt, target)
	if made != nil {
		made(w)
	}
	defer w.Closed()
	go func() {
		for range w.Wake() {
			win.Invalidate()
		}
	}()
	var ops, unseen op.Ops
	var iconApplied bool
	for {
		ev := win.Event()
		if h, ok := handleOf(ev); ok {
			handle.Store(h)
			if !iconApplied && h != 0 {
				setWindowIcon(h)
				iconApplied = true
			}
		}
		switch e := ev.(type) {
		case app.DestroyEvent:
			return e.Err
		case *app.ClosingEvent:
			if !w.MayClose() {
				e.Abort()
			}
		case app.ConfigEvent:
			frame.configured(e.Config)
			if e.Config.Focused {
				w.Active()
			}
		case app.FrameEvent:
			if e.Unseen {
				w.Unseen(app.NewContext(&unseen, e))
				e.Frame(&ops) // as it was: what has the focus keeps it
				continue
			}
			frame.dp = float64(e.Metric.PxPerDp)
			w.Frame(app.NewContext(&ops, e))
			e.Frame(&ops)
		}
	}
}

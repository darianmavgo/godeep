package sh

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"io/fs"
	"math/rand/v2"
	"net"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/layout"
	"gioui.org/widget/material"

	"godeep/apps/gomium"
	"godeep/apps/gomium/gomiumgio"
	"godeep/apps/sqliter"
	"godeep/drivers/apple/macaudio"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/kernel/wm"
	webcookies "github.com/darianmavgo/gomium/web/cookies"
	"github.com/darianmavgo/gomium/web/devtools"
	webfetch "github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/webrtc"
)

func init() {
	builtins["gomium"] = builtin{
		"gomium [SWITCHES] [URL|PATH]: the browser, in a window of the desktop (--headless with --dump-dom or --screenshot=PATH needs none)",
		browseCmd,
	}
	builtins["gofar"] = builtin{"gofar: Gomium, by the name it had until 2026-12-24", browseCmd}
	builtins["browse"] = builtin{
		"browse URL|PATH: open with Gomium (a window in the desktop)",
		browseCmd,
	}
	builtins["open"] = builtin{
		"open PATH|URL: open a local file or URL with Gomium (a window in the desktop)",
		browseCmd,
	}
}

// openLocal opens the files that file: URLs in pages name.
func openLocal(env Env) func(context.Context, string) (fs.File, error) {
	return func(ctx context.Context, path string) (fs.File, error) {
		f, rel, err := openPath(ctx, env, path)
		if err != nil {
			return nil, err
		}
		return f.Open(rel)
	}
}

func gomiumDial(env Env) func(ctx context.Context, networkName, addr string) (net.Conn, error) {
	return func(dctx context.Context, networkName, addr string) (net.Conn, error) {
		n, err := network(dctx, env)
		if err != nil {
			return nil, err
		}
		if networkName == "" {
			networkName = "tcp"
		}
		return n.Dial(dctx, networkName, addr)
	}
}

// gomiumRead reads files of the shell's volumes.
func gomiumRead(env Env) func(ctx context.Context, path string) ([]byte, error) {
	return func(ctx context.Context, path string) ([]byte, error) {
		f, rel, err := openPath(ctx, env, path)
		if err != nil {
			return nil, err
		}
		return fs.ReadFile(f, rel)
	}
}

func browseCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	opts, err := gomium.ParseCLIArgs(args)
	if err != nil {
		return err
	}
	if opts.Help {
		_, err := fmt.Fprintln(env.out(), gomium.CLIUsage)
		return err
	}
	if opts.SignInLog {
		st, err := godeepDB(ctx, env)
		if err != nil {
			return err
		}
		return gomium.PrintSignInLog(ctx, st, env.out())
	}
	if opts.AboutModes() {
		st, _ := godeepDB(ctx, env)
		return gomium.RunModes(ctx, opts, st, env.out())
	}
	if opts.Headless {
		if st, err := godeepDB(ctx, env); err == nil && st != nil {
			imageSecrets(ctx, st)
		}
		return gomium.RunHeadless(ctx, opts, webTermEnv(ctx, env, p, false))
	}
	// SQLite files are Sqliter's.
	if opts.Target != "" && webfetch.SchemeOf(opts.Target) == "" && !strings.Contains(opts.Target, "://") {
		if _, ok := sqliter.ParseBanquet(opts.Target); ok {
			return sqliterCmd(ctx, env, p, []string{opts.Target})
		}
	}
	if env.OpenGio == nil {
		return errors.New("gomium: the window needs the desktop; here use --headless with --dump-dom or --screenshot, or webterm")
	}
	return openGomiumWindow(ctx, env, cmp.Or(opts.Target, gomiumgio.HomeURL), opts, env.OpenGio, nil)
}

// openGomiumWindow opens Gomium on target in a Gio window of the desktop, in
// the mode of opts and with its debug log
// (open is Env.OpenGio). made, if there is one, gets it before its first frame.
// The window's loads run on kernel threads; each
// reads through the window's own context, so closing it stops them.
func openGomiumWindow(ctx context.Context, env Env, target string, opts *gomium.CLIOptions, open func(context.Context, string, func(*material.Theme, func()) GioApp) error, made func(*gomiumgio.Window)) error {
	read := gomiumRead(env)
	st, _ := godeepDB(ctx, env)
	if st != nil {
		imageSecrets(ctx, st)
	}
	m, err := gomium.ModeHere(ctx, st, opts.Mode)
	if err != nil {
		if opts.Mode != "" {
			return err
		}
		fmt.Fprintln(env.errOut(), "gomium:", err)
	}
	newFetcher := func() *webfetch.Fetcher {
		f := &webfetch.Fetcher{
			Cookies:   webcookies.NewCookieJar(),
			Dial:      gomiumDial(env),
			Now:       wallNow(env),
			OpenLocal: openLocal(env),
			Automated: env.Driven.since,
		}
		f.SetMode(devtools.Flagged(context.Background(), st, m))
		return f
	}
	// All windows of a mode are one browser. One with a log is apart from them,
	// so that the log is about this window.
	profile, webFetcher := (*gomiumgio.Profile)(nil), (*webfetch.Fetcher)(nil)
	var debug *gomium.DebugFile
	if opts.DebugLog != "" {
		webFetcher = newFetcher()
		debug = gomium.DebugTo(webFetcher, opts.DebugLog, opts.DebugSecrets, func(path string, data []byte) error {
			return writeShellFile(context.Background(), env, path, data)
		})
		if err := debug.Save(); err != nil { // better now than when the window closes
			return err
		}
		debug.Keep(proc.Kthread)
		if opts.Incognito {
			profile = (*gomiumgio.Profiles)(nil).UseIncognito("", func() *webfetch.Fetcher { return webFetcher })
		}
	} else if opts.Incognito {
		profile = env.Browsers.UseIncognito(m.WithoutPreferences(), newFetcher)
	} else {
		profile = env.Browsers.Use(m.WithoutPreferences(), newFetcher)
	}
	// The window is built later, when ctx may have ended with the command.
	vp9 := pageVP9(ctx, env)
	sound := pageSound(env)
	if opts != nil && opts.MuteAudio {
		sound = nil
	}
	var float func(*gomiumgio.Floating)
	var tools func(*gomiumgio.ToolsWindow)
	if env.desk != nil {
		float = func(f *gomiumgio.Floating) {
			if env.desk.openFloating(f) != nil {
				f.Closed()
			}
		}
		tools = func(w *gomiumgio.ToolsWindow) {
			if env.desk.openTools(w) != nil {
				proc.Kthread("gomium-devtools", w.Closed) // which waits for the frame that asks
			}
		}
	}
	built := false
	title := "Gomium"
	if opts.Incognito {
		title = gomiumgio.IncognitoTitle
	}
	err = open(context.Background(), title, func(th *material.Theme, close func()) GioApp {
		built = true
		app := &gomiumApp{}
		app.Window = gomiumgio.New(th, gomiumgio.Options{
			Fullscreen: &gomiumgio.Fullscreen{Set: app.setFull, On: app.isFull},
			Frame:      &gomiumgio.Frame{Room: app.barRoom, Free: app.barFree},
			Place:      app.place,
			OpenFile: func(target string) bool {
				db, ok := sqliterTarget(context.Background(), env, target)
				if ok {
					proc.Kthread("gomium-openfile", func() { _ = openSqliterWindow(context.Background(), env, db, open) })
				}
				return ok
			},
			ReadFile: read,
			SaveDownload: func(dctx context.Context, filename string, data []byte) (string, error) {
				return saveGomiumDownload(dctx, env, filename, data)
			},
			CreateDownload: func(dctx context.Context, filename string) (gomiumgio.DownloadFile, error) {
				return createGomiumDownload(dctx, env, filename)
			},
			DownloadTo: func(dctx context.Context, folder, filename string) (gomiumgio.DownloadFile, error) {
				return gomiumDownloadTo(dctx, env, folder, filename)
			},
			ChooseFiles:    fileChooser(env),
			Fetcher:        webFetcher,
			Profile:        profile,
			Store:          st,
			Sound:          sound,
			SoundDelay:     macaudio.Delay,
			VideoDecoder:   pageVideoDecoder(env),
			NoVP9:          !vp9,
			MediaKeys:      env.MediaKeys,
			WriteClipboard: func(text string) { _ = copyClipboard(context.Background(), env, "", []byte(text)) },
			MediaLog:       mediaLog(env),
			Media:          pageDevices{env},
			BindWebRTC: func(bctx context.Context, mgr *webrtc.Manager, pcID string) error {
				return bindGomiumWebRTC(bctx, env, mgr, pcID)
			},
			NewWindow: func(target string, incognito bool, made func(*gomiumgio.Window)) {
				again := *opts
				again.DebugLog = "" // that is about this window
				again.Incognito = incognito
				proc.Kthread("gomium-window", func() { _ = openGomiumWindow(context.Background(), env, target, &again, open, made) })
			},
			OpenFloat: float,
			OpenTools: tools,
			Raise:     app.raise,
			Files:     gomiumFiles(env),
			Notify: func(title, body string) {
				proc.Kthread("gomium-notify", func() { _ = notify(context.Background(), env, "Gomium", title, body, "") })
			},
			OnCustomize: func() {
				proc.Kthread("gomium-settings", func() { _ = open(context.Background(), settingsTitle, newSettingsApp(env, "appearance", "")) })
			},
			OnClosed: func(ctx context.Context) {
				if debug != nil {
					_ = debug.Close(ctx)
				}
			},
			Go:    proc.Kthread,
			Close: close,
		}, target)
		if made != nil {
			made(app.Window)
		}
		return app
	})
	if err != nil && !built && profile != nil {
		profile.Unused()
	}
	return err
}

// gomiumFiles is the shell's volumes and the desktop's Files for downloads.
func gomiumFiles(env Env) *gomiumgio.FileManager {
	f := &gomiumgio.FileManager{Exists: func(p string) bool {
		vol, rel, err := openPath(context.Background(), env, p)
		if err != nil {
			return false
		}
		st, err := fs.Stat(vol, rel)
		return err == nil && !st.IsDir()
	}, Delete: func(p string) error { return deleteFile(context.Background(), env, p) }}
	if env.desk != nil {
		f.Show = func(p string) error {
			proc.Kthread("gomium-files", func() { env.desk.openFiles(context.Background(), p) })
			return nil
		}
	}
	return f
}

// gomiumApp is Gomium with what it asks of its window on the desktop.
type gomiumApp struct {
	*gomiumgio.Window
	ctx context.Context
	win screenWindow
	bar image.Rectangle // the free part of its tab strip, as the desktop knows it
}

// screenWindow is a window that can have the whole screen (*wm.Window).
type screenWindow interface {
	SetFullscreen(ctx context.Context, on bool) error
	Fullscreen(ctx context.Context) (bool, error)
	FrameTimes() (frames int, drawing, presenting time.Duration)
	SetOwnBar(ctx context.Context, free image.Rectangle) error
	OwnBarRoom(ctx context.Context) (left, right int, err error)
	Raise(ctx context.Context) error
	Place(ctx context.Context) (wm.Place, error)
}

// OnScreen gives it the window, before the first frame.
func (a *gomiumApp) OnScreen(ctx context.Context, win screenWindow) {
	a.ctx, a.win = ctx, win
	a.Window.ScreenTimes = win.FrameTimes
	a.barFree(image.Rect(0, 0, 0, int(gomiumgio.StripHeight))) // before it is drawn with a title bar
}

// barFree and barRoom make the tab strip the window's title bar, as in Chromium,
// in the styles that have title bars.
func (a *gomiumApp) barFree(free image.Rectangle) {
	if a.win != nil && free != a.bar && a.win.SetOwnBar(a.ctx, free) == nil {
		a.bar = free
	}
}

func (a *gomiumApp) barRoom(layout.Context) (left, right int) {
	if a.win != nil {
		left, right, _ = a.win.OwnBarRoom(a.ctx)
	}
	return left, right
}

func (a *gomiumApp) raise() {
	if a.win != nil {
		_ = a.win.Raise(a.ctx)
	}
}

// floatingApp is the small window with a video of a page on the desktop.
type floatingApp struct {
	*gomiumgio.Floating
	close func()
}

func (a *floatingApp) Window(ctx context.Context, _ *proc.Proc, win *wm.Window) {
	a.Uses = func(r []image.Rectangle) { _ = win.SetUses(ctx, r) }
}

func (a *floatingApp) Frame(gtx layout.Context) {
	if a.Gone() {
		a.close()
		return
	}
	a.Floating.Frame(gtx)
}

func (dk *desktop) openFloating(f *gomiumgio.Floating) error {
	w, h := f.Size()
	minW, minH := f.MinSize()
	return dk.openGioIn(f.Title(), func(ctx context.Context, scale int) (*wm.Window, error) {
		return dk.m.NewOver(ctx, f.Title(), int(w)*scale, int(h)*scale, f.Shape(), image.Pt(int(minW), int(minH)).Mul(scale))
	}, func(_ *material.Theme, close func()) GioApp { return &floatingApp{f, close} })
}

// toolsApp is a window with Gomium's developer tools on the desktop.
type toolsApp struct {
	*gomiumgio.ToolsWindow
	close func()
}

func (a *toolsApp) Window(ctx context.Context, _ *proc.Proc, win *wm.Window) {
	a.Raise = func() { _ = win.Raise(ctx) }
}

func (a *toolsApp) Frame(gtx layout.Context) {
	if a.Gone() {
		a.close()
		return
	}
	a.ToolsWindow.Frame(gtx)
}

func (dk *desktop) openTools(w *gomiumgio.ToolsWindow) error {
	at := w.Place()
	return dk.openGioSized(w.Title(), image.Pt(int(at.Width), int(at.Height)), func(_ *material.Theme, close func()) GioApp { return &toolsApp{w, close} })
}

func (a *gomiumApp) place() (gomiumgio.Place, bool) {
	if a.win == nil {
		return gomiumgio.Place{}, false
	}
	p, err := a.win.Place(a.ctx)
	return gomiumgio.Place(p), err == nil
}

func (a *gomiumApp) setFull(on bool) {
	if a.win != nil {
		_ = a.win.SetFullscreen(a.ctx, on)
	}
}

func (a *gomiumApp) isFull() bool {
	if a.win == nil {
		return false
	}
	on, _ := a.win.Fullscreen(a.ctx)
	return on
}

// bindGomiumWebRTC plays the sound of a page's WebRTC connection pcID. What is
// captured goes out by the page (pageDevices), once the person allows it.
func bindGomiumWebRTC(ctx context.Context, env Env, mgr *webrtc.Manager, pcID string) error {
	if mgr == nil || env.Dev == nil {
		return nil
	}
	id, err := strconv.Atoi(pcID)
	if err != nil {
		return fmt.Errorf("webrtc: invalid peer id %q: %w", pcID, err)
	}
	var cfg webrtc.MediaBridgeConfig
	if spk, ok := find[*macaudio.Card](env); ok && spk != nil {
		cfg.AudioSink = spk
	}
	if cfg.AudioSink == nil {
		return nil
	}
	cfg.Spawn = func(fn func(context.Context)) {
		proc.Kthread("gomium-webrtc-media", func() {
			fn(ctx)
		})
	}
	br, err := mgr.BindMedia(id, cfg)
	if err != nil {
		return err
	}
	return br.Start(ctx)
}

func saveGomiumDownload(ctx context.Context, env Env, filename string, data []byte) (string, error) {
	f, err := createGomiumDownload(ctx, env, filename)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		f.Drop()
		return "", err
	}
	return f.Keep()
}

// gomiumDownload is a file in the folder for downloads that is still coming. Until
// it is whole its name is as Chromium has it, so that nobody takes it for the file.
type gomiumDownload struct {
	vol       vfs.Writable
	dir, base string // the folder on vol, and as a path of the shell
	part      string // in dir
	name      string // that it is to have
	file      io.WriteCloser
	buf       *bufio.Writer
	over      bool // it takes the place of a file with that name
}

// downloadNames is held from looking for a free name until a file has it.
var downloadNames sync.Mutex

func createGomiumDownload(ctx context.Context, env Env, filename string) (*gomiumDownload, error) {
	d := &gomiumDownload{base: "/Volumes/GODEEPDATA/Downloads", name: gomiumgio.SanitizeDownloadFilename(filename)}
	var err error
	if d.vol, d.dir, err = writable(ctx, env, d.base); err != nil {
		d.base = "ram:/Downloads"
		if d.vol, d.dir, err = writable(ctx, env, d.base); err != nil {
			return nil, err
		}
	}
	_ = d.vol.Mkdir(d.dir)
	return d, d.begin()
}

// gomiumDownloadTo begins one in a folder that a client of the developer tools has named.
func gomiumDownloadTo(ctx context.Context, env Env, folder, filename string) (*gomiumDownload, error) {
	d := &gomiumDownload{base: strings.TrimSuffix(folder, "/"), name: gomiumgio.SanitizeDownloadFilename(filename), over: true}
	var err error
	if d.vol, d.dir, err = writable(ctx, env, d.base); err != nil {
		return nil, err
	}
	_ = d.vol.Mkdir(d.dir)
	return d, d.begin()
}

func (d *gomiumDownload) begin() (err error) {
	downloadNames.Lock()
	defer downloadNames.Unlock()
	d.part = dedupeDownloadName(d.vol, d.dir, fmt.Sprintf("Unconfirmed %d.crdownload", rand.IntN(1e6)))
	if d.file, err = d.vol.Create(path.Join(d.dir, d.part)); err != nil {
		return err
	}
	d.buf = bufio.NewWriterSize(d.file, 1<<20) // a volume may write each part for itself
	return nil
}

func (d *gomiumDownload) Write(p []byte) (int, error) { return d.buf.Write(p) }

// Keep gives the file its name, or one with a number if another has that.
func (d *gomiumDownload) Keep() (string, error) {
	if err := cmp.Or(d.buf.Flush(), d.file.Close()); err != nil {
		_ = d.vol.Remove(path.Join(d.dir, d.part))
		return "", err
	}
	downloadNames.Lock()
	defer downloadNames.Unlock()
	name := d.name
	if d.over {
		_ = d.vol.Remove(path.Join(d.dir, name))
	} else {
		name = dedupeDownloadName(d.vol, d.dir, name)
	}
	if err := d.vol.Rename(path.Join(d.dir, d.part), path.Join(d.dir, name)); err != nil {
		_ = d.vol.Remove(path.Join(d.dir, d.part))
		return "", err
	}
	return d.base + "/" + name, nil
}

func (d *gomiumDownload) Drop() {
	_ = d.file.Close()
	_ = d.vol.Remove(path.Join(d.dir, d.part))
}

func dedupeDownloadName(f fs.FS, dir, filename string) string {
	if _, err := fs.Stat(f, path.Join(dir, filename)); err != nil {
		return filename
	}
	ext := path.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	if stem == "" {
		stem = filename
		ext = ""
	}
	for i := 1; i < 10000; i++ {
		cand := fmt.Sprintf("%s (%d)%s", stem, i, ext)
		if _, err := fs.Stat(f, path.Join(dir, cand)); err != nil {
			return cand
		}
	}
	return filename
}

package sh

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"path"
	"strconv"
	"strings"
	"time"

	"gioui.org/widget/material"

	"godeep/apps/gomium"
	"godeep/apps/gomium/gomiumgio"
	"godeep/apps/sqliter"
	"godeep/drivers/apple/aop"
	"godeep/drivers/apple/isp"
	"godeep/drivers/apple/macaudio"
	"godeep/kernel/proc"
	webcookies "godeep/pkg/web/cookies"
	webfetch "godeep/pkg/web/fetch"
	"godeep/pkg/web/webrtc"
	"godeep/pkg/yuv"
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
	return openGomiumWindow(ctx, env, cmp.Or(opts.Target, gomiumgio.HomeURL), opts, env.OpenGio)
}

// openGomiumWindow opens Gomium on target in a Gio window of the desktop, in
// the mode of opts and with its debug log
// (open is Env.OpenGio). The window's loads run on kernel threads; each
// reads through the window's own context, so closing it stops them.
func openGomiumWindow(ctx context.Context, env Env, target string, opts *gomium.CLIOptions, open func(context.Context, string, func(*material.Theme, func()) GioApp) error) error {
	read := gomiumRead(env)
	st, _ := godeepDB(ctx, env)
	jar := webcookies.NewCookieJar()
	webFetcher := &webfetch.Fetcher{
		Cookies:   jar,
		Dial:      gomiumDial(env),
		Now:       wallNow(env),
		OpenLocal: openLocal(env),
		Automated: env.Driven.since,
	}
	m, err := st.BrowserMode(ctx, opts.Mode)
	if err != nil {
		if opts.Mode != "" {
			return err
		}
		fmt.Fprintln(env.errOut(), "gomium:", err)
	}
	webFetcher.SetMode(m)
	var debug *gomium.DebugFile
	if opts.DebugLog != "" {
		debug = gomium.DebugTo(webFetcher, opts.DebugLog, opts.DebugSecrets, func(path string, data []byte) error {
			return writeShellFile(context.Background(), env, path, data)
		})
		if err := debug.Save(); err != nil { // better now than when the window closes
			return err
		}
		debug.Keep(proc.Kthread)
	}
	// The window is built later, when ctx may have ended with the command.
	vp9 := pageVP9(ctx, env)
	return open(context.Background(), "Gomium", func(th *material.Theme, close func()) GioApp {
		app := &gomiumApp{}
		app.Window = gomiumgio.New(th, gomiumgio.Options{
			Fullscreen: &gomiumgio.Fullscreen{Set: app.setFull, On: app.isFull},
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
			Fetcher:      webFetcher,
			Store:        st,
			Sound:        pageSound(env),
			SoundDelay:   macaudio.Delay,
			VideoDecoder: pageVideoDecoder(env),
			NoVP9:        !vp9,
			MediaLog:     mediaLog(env),
			BindWebRTC: func(bctx context.Context, mgr *webrtc.Manager, pcID string) error {
				return bindGomiumWebRTC(bctx, env, mgr, pcID)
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
		return app
	})
}

// gomiumApp is Gomium with what it asks of its window on the desktop.
type gomiumApp struct {
	*gomiumgio.Window
	ctx context.Context
	win screenWindow
}

// screenWindow is a window that can have the whole screen (*wm.Window).
type screenWindow interface {
	SetFullscreen(ctx context.Context, on bool) error
	Fullscreen(ctx context.Context) (bool, error)
	FrameTimes() (frames int, drawing, presenting time.Duration)
}

// OnScreen gives it the window, before the first frame.
func (a *gomiumApp) OnScreen(ctx context.Context, win screenWindow) {
	a.ctx, a.win = ctx, win
	a.Window.ScreenTimes = win.FrameTimes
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

// ispCameraAdapter adapts drivers/apple/isp.Camera to webrtc.CameraSource.
type ispCameraAdapter struct {
	cam *isp.Camera
}

func (a ispCameraAdapter) Stream(ctx context.Context, f func(*yuv.Image) bool) error {
	var first time.Time
	return a.cam.Stream(ctx, func(fr isp.Frame) bool {
		if fr.Width <= 0 || fr.Height <= 0 || fr.StrideY < fr.Width {
			return true
		}
		ySize := fr.StrideY * fr.Height
		uvRows := (fr.Height + 1) / 2
		uvStride := fr.StrideUV
		if uvStride <= 0 {
			uvStride = fr.StrideY
		}
		uvSize := uvStride * uvRows
		if len(fr.NV12) < ySize+uvSize {
			return true
		}
		if first.IsZero() && !fr.At.IsZero() {
			first = fr.At
		}
		var at time.Duration
		if !first.IsZero() && !fr.At.IsZero() && fr.At.After(first) {
			at = fr.At.Sub(first)
		}
		yPlane := fr.NV12[:ySize]
		uvPlane := fr.NV12[ySize : ySize+uvSize]
		stride := fr.StrideY
		if uvStride != stride {
			repacked := make([]byte, stride*uvRows)
			copyW := min(stride, uvStride)
			for r := range uvRows {
				copy(repacked[r*stride:r*stride+copyW], uvPlane[r*uvStride:r*uvStride+copyW])
			}
			uvPlane = repacked
		}
		return f(&yuv.Image{
			Width:  fr.Width,
			Height: fr.Height,
			Depth:  8,
			Stride: stride,
			Y:      yPlane,
			CbCr:   uvPlane,
			Matrix: 6, // BT.601 limited range
			At:     at,
		})
	})
}

// bindGomiumWebRTC attaches real M1 Pro hardware media capabilities
// (drivers/apple/isp.Camera, drivers/apple/aop.Mic, drivers/apple/macaudio.Card)
// to a live WebRTC PeerConnection created by JavaScript in Gomium.
func bindGomiumWebRTC(ctx context.Context, env Env, mgr *webrtc.Manager, pcID string) error {
	if mgr == nil || env.Dev == nil {
		return nil
	}
	id, err := strconv.Atoi(pcID)
	if err != nil {
		return fmt.Errorf("webrtc: invalid peer id %q: %w", pcID, err)
	}
	var cfg webrtc.MediaBridgeConfig
	if cam, ok := find[*isp.Camera](env); ok && cam != nil {
		cfg.Camera = ispCameraAdapter{cam: cam}
	}
	if mic, ok := find[*aop.Mic](env); ok && mic != nil {
		cfg.Mic = mic
	}
	if spk, ok := find[*macaudio.Card](env); ok && spk != nil {
		cfg.AudioSink = spk
	}
	if cfg.Camera == nil && cfg.Mic == nil && cfg.AudioSink == nil {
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
	clean := gomiumgio.SanitizeDownloadFilename(filename)
	w, relDir, err := writable(ctx, env, "/Volumes/GODEEPDATA/Downloads")
	basePrefix := "/Volumes/GODEEPDATA/Downloads"
	if err != nil {
		w, relDir, err = writable(ctx, env, "ram:/Downloads")
		basePrefix = "ram:/Downloads"
		if err != nil {
			return "", err
		}
	}
	_ = w.Mkdir(relDir)

	candidate := dedupeDownloadName(w, relDir, clean)
	relPath := path.Join(relDir, candidate)
	if err := w.WriteFile(relPath, data); err != nil {
		return "", err
	}
	return basePrefix + "/" + candidate, nil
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

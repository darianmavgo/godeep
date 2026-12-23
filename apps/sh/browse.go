package sh

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"html"
	"image"
	"image/color"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"gioui.org/widget/material"

	"godeep/apps/gofar"
	"godeep/apps/gofar/gofargio"
	"godeep/drivers/apple/aop"
	"godeep/drivers/apple/isp"
	"godeep/drivers/apple/macaudio"
	"godeep/kernel/dev"
	"godeep/kernel/font"
	"godeep/kernel/gpu"
	"godeep/kernel/input"
	"godeep/kernel/proc"
	"godeep/pkg/settings"
	webcookies "godeep/pkg/web/cookies"
	webfetch "godeep/pkg/web/fetch"
	"godeep/pkg/web/webrtc"
	"godeep/pkg/youtube"
	"godeep/pkg/yuv"
)

func init() {
	builtins["gofar"] = builtin{
		"gofar [OPTIONS] [URL|PATH|BANQUET ...]: GoFar browser & imroc/req CLI (-t text, -r raw, -l links, -i headers, -v dump, -X/-H/-d/-o/--impersonate/--http3/--no-cache); bare `gofar [URL]` in the desktop opens a window",
		browseCmd,
	}
	builtins["browse"] = builtin{
		"browse URL|PATH: open with GoFar (a window in the desktop)",
		browseCmd,
	}
	builtins["open"] = builtin{
		"open PATH|URL: open a local file or URL with GoFar (a window in the desktop)",
		browseCmd,
	}
}

// gofarHome is what a GoFar window opens without a target.
const gofarHome = gofargio.HomeURL

type docLine struct {
	text    string
	heading bool
	link    bool
}

// gofarIO is how GoFar reads files (the shell's volumes) and the network.
func gofarIO(env Env) (readLocal func(ctx context.Context, path string) ([]byte, error), fetch func(context.Context, string) ([]byte, error)) {
	readLocal = func(ctx context.Context, path string) ([]byte, error) {
		f, rel, err := openPath(ctx, env, path)
		if err != nil {
			return nil, err
		}
		return fs.ReadFile(f, rel)
	}
	fetch = func(ctx context.Context, u string) ([]byte, error) {
		return fetchURL(ctx, env, u)
	}
	return readLocal, fetch
}

// gofarTarget makes a domain typed alone ("example.com/about") a https
// URL, unless it is a local file or a Banquet URL into one.
func gofarTarget(target string, exists func(string) bool) string {
	return gofar.NormalizeTarget(target, exists)
}

func gofarDial(env Env) func(ctx context.Context, networkName, addr string) (net.Conn, error) {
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

func browseCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	opts, err := gofar.ParseCLIArgs(args)
	if err != nil {
		return err
	}
	if opts.Help {
		_, err := fmt.Fprintln(env.out(), gofar.CLIUsage)
		return err
	}

	read, fetch := gofarIO(env)
	readLocal := func(path string) ([]byte, error) { return read(ctx, path) }
	writeLocal := func(path string, data []byte) error { return writeShellFile(ctx, env, path, data) }

	// Explicit CLI flags (or multiple targets) run GoFar directly at the command line via imroc/req.
	if opts.WantsCLI() || len(opts.Targets) > 1 {
		var st *settings.Store
		if !opts.NoCache {
			st, _ = godeepDB(ctx, env)
		}
		ro := opts.RequestOptions(env.errOut())
		ro.Dial = gofarDial(env)
		ro.Now = wallNow(env)
		return gofar.RunCLI(ctx, opts, gofar.CLIEnv{
			Out:       env.out(),
			Err:       env.errOut(),
			ReadFile:  readLocal,
			WriteFile: writeLocal,
			Store:     st,
			ReqOpts:   ro,
		})
	}

	if len(opts.Targets) == 0 && env.OpenGio == nil {
		return errors.New(gofar.CLIUsage)
	}
	target := gofarHome
	if len(opts.Targets) == 1 {
		target = opts.Targets[0]
	}
	// In a desktop terminal (not a pipe), GoFar is a window.
	if env.OpenGio != nil && (opts.GUI || (env.In == nil && env.Out == nil)) {
		return openGoFarWindow(ctx, env, target, env.OpenGio)
	}
	target = gofarTarget(target, func(p string) bool { _, err := readLocal(p); return err == nil })

	disp, _, err := findDisplay(env)
	if err != nil {
		opts.Targets = []string{target}
		var st *settings.Store
		if !opts.NoCache {
			st, _ = godeepDB(ctx, env)
		}
		ro := opts.RequestOptions(env.errOut())
		ro.Dial = gofarDial(env)
		ro.Now = wallNow(env)
		return gofar.RunCLI(ctx, opts, gofar.CLIEnv{
			Out:       env.out(),
			Err:       env.errOut(),
			ReadFile:  readLocal,
			WriteFile: writeLocal,
			Store:     st,
			ReqOpts:   ro,
		})
	}

	doc, err := gofar.Open(ctx, target, readLocal, fetch)
	if err != nil {
		return err
	}

	var keys <-chan byte
	if env.TTY != nil {
		rawKeys, release, err := env.TTY.Raw()
		if err == nil {
			defer release()
			keys = rawKeys
		}
	}

	// Fan in pointer/wheel events from input devices so links and scrolling work with the mouse.
	var inputs chan input.Event
	if env.Dev != nil {
		inputs = make(chan input.Event, 64)
		ictx, icancel := context.WithCancel(ctx)
		defer icancel()
		for _, s := range env.Dev.List() {
			if s.State != dev.Ready {
				continue
			}
			for _, src := range input.All(s.Service) {
				ch := src.Subscribe(ictx)
				proc.Kthread("gofar-input", func() {
					for ev := range ch {
						select {
						case inputs <- ev:
						default:
						}
					}
				})
			}
		}
	}

	navigate := func(nctx context.Context, nextTarget string) (*gofar.Document, error) {
		return gofar.Open(nctx, nextTarget, readLocal, fetch)
	}

	return gofar.RenderDisplayInteractive(ctx, disp, keys, inputs, doc, navigate)
}

// openGoFarWindow opens GoFar on target in a Gio window of the desktop
// (open is Env.OpenGio). The window's loads run on kernel threads; each
// reads through the window's own context, so closing it stops them.
func openGoFarWindow(ctx context.Context, env Env, target string, open func(context.Context, string, func(*material.Theme, func()) GioApp) error) error {
	read, fetch := gofarIO(env)
	st, _ := godeepDB(ctx, env)
	jar := webcookies.NewCookieJar()
	reqClient := gofar.NewReqClient(gofar.RequestOptions{
		Impersonate: "chrome",
		Timeout:     30 * time.Second,
		Dial:        gofarDial(env),
		Now:         wallNow(env),
	})
	webFetcher := &webfetch.Fetcher{
		Client:        reqClient,
		Cookies:       jar,
		Impersonate:   "chrome",
		UserAgent:     webfetch.ResolveUserAgent("chrome"),
		Dial:          gofarDial(env),
		Now:           wallNow(env),
		BlockTrackers: true,
	}
	// With a hardware decoder YouTube videos open in the video player.
	// Without one they play in the page, as AV1 decoded in Go.
	var onYouTube, onVideo func(string)
	if findVideoEngine(env) != nil {
		onYouTube = func(u string) { launchYouTubeFromGoFar(env, u) }
		onVideo = func(u string) { launchVideoFromGoFar(env, u) }
	}
	return open(context.Background(), "GoFar", func(th *material.Theme, close func()) GioApp {
		return gofargio.New(th, gofargio.Options{
			Open: func(ctx context.Context, t string) (*gofar.Document, error) {
				readLocal := func(p string) ([]byte, error) { return read(ctx, p) }
				t = gofarTarget(t, func(p string) bool { _, err := readLocal(p); return err == nil })
				return gofar.OpenPage(ctx, t, readLocal, fetch)
			},
			Images: func(ctx context.Context, doc *gofar.Document, put func(string, image.Image)) {
				gofar.LoadImages(ctx, doc, func(p string) ([]byte, error) { return read(ctx, p) }, fetch, put)
			},
			ReadFile: read,
			SaveDownload: func(dctx context.Context, filename string, data []byte) (string, error) {
				return saveGoFarDownload(dctx, env, filename, data)
			},
			Fetcher:      webFetcher,
			Store:        st,
			OnYouTube:    onYouTube,
			OnVideo:      onVideo,
			Sound:        pageSound(env),
			SoundDelay:   macaudio.Delay,
			VideoDecoder: pageVideoDecoder(env),
			BindWebRTC: func(bctx context.Context, mgr *webrtc.Manager, pcID string) error {
				return bindGoFarWebRTC(bctx, env, mgr, pcID)
			},
			OnCustomize: func() {
				proc.Kthread("gofar-settings", func() { _ = open(context.Background(), settingsTitle, newSettingsApp(env, "appearance", "")) })
			},
			Go:    proc.Kthread,
			Close: close,
		}, target)
	})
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

// bindGoFarWebRTC attaches real M1 Pro hardware media capabilities
// (drivers/apple/isp.Camera, drivers/apple/aop.Mic, drivers/apple/macaudio.Card)
// to a live WebRTC PeerConnection created by JavaScript in GoFar.
func bindGoFarWebRTC(ctx context.Context, env Env, mgr *webrtc.Manager, pcID string) error {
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
		proc.Kthread("gofar-webrtc-media", func() {
			fn(ctx)
		})
	}
	br, err := mgr.BindMedia(id, cfg)
	if err != nil {
		return err
	}
	return br.Start(ctx)
}

// launchVideoFromGoFar plays a YouTube card link or inline <video> source URL
// clicked in GoFar on GoDeep's hardware AVD video player.
func launchVideoFromGoFar(env Env, rawURL string) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return
	}
	lower := strings.ToLower(u)
	if youtube.IsYouTubeVideoURL(u) || strings.Contains(lower, "/watch?v=") || strings.Contains(lower, "youtu.be/") {
		launchYouTubeFromGoFar(env, u)
		return
	}
	if strings.HasPrefix(lower, "file://") {
		if pu, err := url.Parse(u); err == nil && pu.Path != "" {
			session.load([]string{pu.Path})
			return
		}
	}
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		session.load([]string{u})
		return
	}
	proc.Kthread("video-gofar", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		hc, cleanup, err := youtubeHTTPClient(ctx, env)
		fail := func(err error) {
			_ = notify(ctx, env, "Video", "Can't play this video", err.Error(), "")
		}
		if err != nil {
			fail(err)
			return
		}
		defer cleanup()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			fail(err)
			return
		}
		// As GoFar's pages do: some sites refuse a video to Go's default name.
		req.Header.Set("User-Agent", webfetch.ResolveUserAgent("chrome"))
		resp, err := hc.Do(req)
		if err != nil {
			fail(err)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			fail(fmt.Errorf("the site answered %s", resp.Status))
			return
		}
		ext := ".mp4"
		if pu, err := url.Parse(u); err == nil {
			if e := strings.ToLower(path.Ext(pu.Path)); e == ".mp4" || e == ".m4v" || e == ".mov" || e == ".webm" || e == ".mkv" {
				ext = e
			}
		}
		h := fnv.New32a()
		_, _ = h.Write([]byte(u))
		dstPath := fmt.Sprintf("ram:/gofar-video-%08x%s", h.Sum32(), ext)
		w, rel, err := writable(ctx, env, dstPath)
		if err != nil {
			fail(err)
			return
		}
		f, err := w.Create(rel)
		if err != nil {
			fail(err)
			return
		}
		const maxVideoBytes = 128 << 20
		_, copyErr := io.Copy(f, io.LimitReader(resp.Body, maxVideoBytes))
		closeErr := f.Close()
		if err := errors.Join(copyErr, closeErr); err != nil {
			fail(err)
			return
		}
		session.load([]string{dstPath})
	})
}

func saveGoFarDownload(ctx context.Context, env Env, filename string, data []byte) (string, error) {
	clean := gofargio.SanitizeDownloadFilename(filename)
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

func fetchURL(ctx context.Context, env Env, u string) ([]byte, error) {
	opts := gofar.RequestOptions{
		Impersonate: "chrome",
		Timeout:     20 * time.Second,
		MaxBytes:    2 << 20,
		Dial:        gofarDial(env),
		Now:         wallNow(env),
	}
	c := gofar.NewReqClient(opts)
	// Through godeep.db's cache table when GODEEPDATA is there.
	if st, err := godeepDB(ctx, env); err == nil {
		return gofar.CachedReqFetch(st, c, opts)(ctx, u)
	}
	return gofar.ReqFetch(c, opts)(ctx, u)
}

// parseHTMLDoc extracts a title and readable wrapped lines from HTML (or plain text).
func parseHTMLDoc(src string) (title string, lines []docLine) {
	var (
		inTag    bool
		tagBuf   strings.Builder
		textBuf  strings.Builder
		inTitle  bool
		skipBody int // inside <script> or <style>
		heading  bool
		inLink   bool
	)

	flush := func() {
		s := strings.TrimSpace(html.UnescapeString(textBuf.String()))
		textBuf.Reset()
		if s == "" {
			return
		}
		// Collapse internal whitespace.
		fields := strings.Fields(s)
		joined := strings.Join(fields, " ")
		if inTitle {
			title = joined
			return
		}
		lines = append(lines, docLine{text: joined, heading: heading, link: inLink})
	}

	for i := 0; i < len(src); i++ {
		ch := src[i]
		if ch == '<' {
			if skipBody == 0 {
				// Keep inline text until block boundary.
			}
			inTag = true
			tagBuf.Reset()
			continue
		}
		if inTag {
			if ch == '>' {
				inTag = false
				tag := strings.ToLower(strings.TrimSpace(tagBuf.String()))
				if sp := strings.IndexAny(tag, " \t\r\n"); sp >= 0 {
					tag = tag[:sp]
				}
				switch tag {
				case "script", "style":
					skipBody++
				case "/script", "/style":
					if skipBody > 0 {
						skipBody--
					}
				case "title":
					flush()
					inTitle = true
				case "/title":
					flush()
					inTitle = false
				case "h1", "h2", "h3":
					flush()
					heading = true
				case "/h1", "/h2", "/h3":
					flush()
					heading = false
					lines = append(lines, docLine{})
				case "p", "/p", "div", "/div", "br", "br/", "tr", "/tr", "pre", "/pre":
					flush()
				case "li":
					flush()
					textBuf.WriteString("• ")
				case "/li":
					flush()
				case "a":
					inLink = true
				case "/a":
					inLink = false
				}
			} else {
				tagBuf.WriteByte(ch)
			}
			continue
		}
		if skipBody == 0 {
			textBuf.WriteByte(ch)
		}
	}
	flush()
	return title, lines
}

func renderDoc(ctx context.Context, disp gpu.Display, keys <-chan byte, title string, lines []docLine) error {
	size := disp.Size()
	surf, err := disp.NewSurface(ctx, size.X, size.Y)
	if err != nil {
		return err
	}
	if err := disp.Show(ctx, surf); err != nil {
		return err
	}

	f, err := font.UI(15)
	if err != nil {
		return err
	}

	bg := color.RGBA{0x1a, 0x1b, 0x26, 0xff}
	fg := color.RGBA{0xc0, 0xca, 0xf5, 0xff}
	accent := color.RGBA{0x7a, 0xa2, 0xf7, 0xff}
	linkCol := color.RGBA{0x7d, 0xcf, 0xff, 0xff}

	lineH := f.Height + 6
	visible := max(1, (size.Y-40)/lineH)
	top := 0

	draw := func() {
		gpu.Fill(surf, surf.Bounds(), bg)
		drawMediaHeader(surf, fmt.Sprintf("%s  (j/k scroll, q/Esc quit)", title))
		y := 36
		for i := top; i < len(lines) && i < top+visible; i++ {
			col := fg
			st := font.Regular
			if lines[i].heading {
				col = accent
				st = font.Bold
			} else if lines[i].link {
				col = linkCol
			}
			f.String(surf.Pix(), surf.Stride(), surf.Bounds(), 16, y, lines[i].text, st, col)
			y += lineH
		}
		_ = surf.Present(ctx, surf.Bounds())
	}

	draw()
	if keys == nil {
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case b, ok := <-keys:
			if !ok {
				return nil
			}
			switch b {
			case 'q', 'Q', 0x1b, 0x03:
				return nil
			case 'j', ' ':
				if top+visible < len(lines) {
					top++
					draw()
				}
			case 'k':
				if top > 0 {
					top--
					draw()
				}
			}
		}
	}
}

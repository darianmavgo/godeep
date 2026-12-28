package gomium

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/cookies"
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/debuglog"
	webdom "github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/v8"
)

// WebTermUsage describes the webterm command (identical in the godeep shell
// and via `godeep webterm` on Linux/macOS/Windows).
const WebTermUsage = `usage: webterm [FLAGS] [URL]
  -w, --width N         CSS viewport width (default 1280)
  -h, --height N        CSS viewport height (default 800)
  --scale N             device pixel scale (default 1)
  --settle DURATION     JS/network settle time after load (default 1s)
  --shot PATH           render viewport PNG to PATH
  --eval EXPR           evaluate JS expression after load (repeatable)
  --cmd LINE            run a webterm command after load (repeatable)
  --json                print structured JSON inspection report
  --fail-on-error       exit non-zero if JS console or network errors occurred
  --no-js               disable JavaScript execution
  --mode NAME           the browser's mode (gomium --modes) instead of gomium162
  --no-db               use in-memory cookies/storage instead of godeep.db
  --repl                stay in interactive terminal REPL after running flags`

// WebTermOptions holds parsed flags for webterm.
type WebTermOptions struct {
	URL         string
	Width       float64
	Height      float64
	Scale       float64
	Settle      time.Duration
	Shot        string
	Evals       []string
	Cmds        []string
	JSON        bool
	FailOnError bool
	NoJS        bool
	NoDB        bool
	REPL        bool
	AsyncImages bool   // load pictures beside the scripts, as the window does
	Dark        bool   // the system has dark colors, as the window says
	Motion      bool   // show transitions and animations as they move, as the window does
	Mode        string // of the browser; "": the one chosen
	NoFreeSound bool   // pages play sound only after a click, as in a new window; for comparisons
	Help        bool
	ChooseFiles content.ChooseFilesFunc // for the file fields of forms
}

// WebTermEnv supplies IO, VFS, network, and godeep.db hooks so webterm runs
// identically inside the godeep kernel shell and on hosted Linux/macOS/Windows.
type WebTermEnv struct {
	In        io.Reader
	Out       io.Writer
	Err       io.Writer
	ReadFile  func(ctx context.Context, path string) ([]byte, error)
	WriteFile func(path string, data []byte) error
	Dial      func(ctx context.Context, network, addr string) (net.Conn, error)
	TLS       *tls.Config // see fetch.Fetcher
	Now       func() time.Time
	Store     *settings.Store
	TTY       bool // true when stdin is an interactive terminal
	// Spawn starts a page's background work (fetches, service workers) on a
	// goroutine accounted to the caller's Proc; see content.Options.Spawn.
	Spawn func(fn func(context.Context))
}

// ParseWebTermArgs parses webterm flags and optional initial URL.
func ParseWebTermArgs(args []string) (*WebTermOptions, error) {
	o := &WebTermOptions{
		Width:  1280,
		Height: 800,
		Scale:  1,
		Settle: time.Second,
	}
	nextVal := func(i *int, flag string) (string, error) {
		if *i+1 >= len(args) {
			return "", fmt.Errorf("webterm: %s needs a value", flag)
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			if i+1 < len(args) {
				o.URL = args[i+1]
			}
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			if o.URL == "" {
				o.URL = a
			}
			continue
		}
		flag, val, hasEq := strings.Cut(a, "=")
		getVal := func() (string, error) {
			if hasEq {
				return val, nil
			}
			return nextVal(&i, flag)
		}
		switch flag {
		case "--help":
			o.Help = true
		case "-w", "--width":
			s, err := getVal()
			if err != nil {
				return nil, err
			}
			n, err := strconv.ParseFloat(s, 64)
			if err != nil || n < 100 {
				return nil, fmt.Errorf("webterm: invalid width %q", s)
			}
			o.Width = n
		case "-h", "--height":
			if !hasEq && (i+1 >= len(args) || strings.HasPrefix(args[i+1], "-")) && flag == "-h" {
				o.Help = true
				continue
			}
			s, err := getVal()
			if err != nil {
				return nil, err
			}
			n, err := strconv.ParseFloat(s, 64)
			if err != nil || n < 100 {
				return nil, fmt.Errorf("webterm: invalid height %q", s)
			}
			o.Height = n
		case "--scale":
			s, err := getVal()
			if err != nil {
				return nil, err
			}
			n, err := strconv.ParseFloat(s, 64)
			if err != nil || n <= 0 || n > 4 {
				return nil, fmt.Errorf("webterm: invalid scale %q", s)
			}
			o.Scale = n
		case "--settle":
			s, err := getVal()
			if err != nil {
				return nil, err
			}
			d, err := time.ParseDuration(s)
			if err != nil || d < 0 {
				return nil, fmt.Errorf("webterm: invalid settle duration %q", s)
			}
			o.Settle = d
		case "--shot":
			s, err := getVal()
			if err != nil {
				return nil, err
			}
			o.Shot = s
		case "--eval":
			s, err := getVal()
			if err != nil {
				return nil, err
			}
			o.Evals = append(o.Evals, s)
		case "--cmd":
			s, err := getVal()
			if err != nil {
				return nil, err
			}
			o.Cmds = append(o.Cmds, s)
		case "--json":
			o.JSON = true
		case "--fail-on-error":
			o.FailOnError = true
		case "--no-js":
			o.NoJS = true
		case "--mode":
			v, err := getVal()
			if err != nil {
				return nil, err
			}
			o.Mode = v
		case "--no-db":
			o.NoDB = true
		case "--repl":
			o.REPL = true
		default:
			return nil, fmt.Errorf("webterm: unknown flag %s", flag)
		}
	}
	return o, nil
}

// WebTermReport is the structured JSON / text summary emitted by `webterm`.
type WebTermReport struct {
	URL           string                 `json:"url"`
	Origin        string                 `json:"origin,omitempty"`
	Title         string                 `json:"title"`
	LoadMS        int64                  `json:"load_ms"`
	Viewport      [2]float64             `json:"viewport"`
	Extent        [2]float64             `json:"extent"`
	ScriptsRun    int                    `json:"scripts_run"`
	ConsoleErrors int                    `json:"console_errors"`
	NetworkErrors int                    `json:"network_errors"`
	Warnings      []string               `json:"warnings,omitempty"`
	Console       []content.ConsoleEntry `json:"console,omitempty"`
	Network       []content.NetworkEntry `json:"network,omitempty"`
	Cookies       map[string]string      `json:"cookies,omitempty"`
	LocalStorage  map[string]string      `json:"local_storage,omitempty"`
	Evals         []WebTermEval          `json:"evals,omitempty"`
	ShotPath      string                 `json:"shot_path,omitempty"`
	TextPreview   string                 `json:"text_preview,omitempty"`
	LinksCount    int                    `json:"links_count"`
	FormsCount    int                    `json:"forms_count"`
}

// WebTermEval records one --eval result in a report.
type WebTermEval struct {
	Expr   string `json:"expr"`
	Result string `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

// WebSession holds an active interactive pure-Go browser session for webterm.
type WebSession struct {
	shared    *content.BroadcastBus // see bus
	scripts   *v8.ScriptCache
	icons     *content.Icons
	opt       *WebTermOptions
	env       WebTermEnv
	fetcher   *fetch.Fetcher
	store     *settings.Store
	stopCache func() <-chan struct{}       // nil: nothing is kept on disk
	stored    map[string]map[string]string // sessionStorage, of all its pages

	page     *content.Page
	focused  *webdom.Node
	scrollY  float64
	loadDur  time.Duration
	history  []string
	histAt   int
	evals    []WebTermEval
	lastShot string
}

// NewWebSession creates a WebSession backed by pkg/web/fetch + godeep.db.
func NewWebSession(ctx context.Context, opt *WebTermOptions, env WebTermEnv) (*WebSession, error) {
	if opt == nil {
		opt = &WebTermOptions{Width: 1280, Height: 800, Scale: 1, Settle: time.Second}
	}
	if env.Out == nil {
		env.Out = io.Discard
	}
	if env.Err == nil {
		env.Err = io.Discard
	}
	var st *settings.Store
	if !opt.NoDB {
		st = env.Store
	}
	jar, err := cookies.OpenCookieJarStore(ctx, st)
	if err != nil {
		jar = cookies.NewCookieJar()
	}
	f := &fetch.Fetcher{
		Cookies:   jar,
		Automated: func(time.Time) bool { return true }, // commands click and type here, not a person
		Now:       env.Now,
		Dial:      env.Dial,
		TLS:       env.TLS,
		ReadLocal: env.ReadFile,
	}
	m, err := ModeHere(ctx, st, opt.Mode)
	if err != nil {
		if opt.Mode != "" {
			return nil, err
		}
		fmt.Fprintln(env.Err, "gomium:", err)
	}
	f.SetMode(m)
	s := &WebSession{
		opt:     opt,
		env:     env,
		fetcher: f,
		store:   st,
		scripts: v8.NewScriptCache(0),
		icons:   content.NewIcons(st),
		stored:  map[string]map[string]string{},
		histAt:  -1,
	}
	if st != nil {
		s.stopCache = KeepOnDisk(f, st, func(_ string, fn func(context.Context)) {
			if env.Spawn != nil {
				env.Spawn(fn)
			} else {
				go fn(ctx)
			}
		})
	}
	return s, nil
}

func (s *WebSession) writeFile(path string, data []byte) error {
	if s.env.WriteFile != nil {
		return s.env.WriteFile(path, data)
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	return os.WriteFile(path, data, 0o644)
}

// Debug has the session log to l what it does (pkg/web/debuglog). Call it
// before the first page.
func (s *WebSession) Debug(l *debuglog.Log) { s.fetcher.SetDebug(l) }

// Eval is the value of a script in the page, as text.
func (s *WebSession) Eval(script string) (string, error) {
	if s.page == nil {
		return "", errors.New("no page loaded")
	}
	return s.page.EvalConsole(script)
}

// Key presses a key and lets it go, as the window does.
func (s *WebSession) Key(ctx context.Context, ev content.KeyInputEvent) error {
	p := s.page
	if p == nil {
		return errors.New("no page loaded")
	}
	if p.Typing(s.focused) || p.TakesArrows(s.focused) {
		return s.handleClickResult(ctx, p.KeyInput(s.focused, ev))
	}
	ev.Down = true
	err := s.handleClickResult(ctx, p.KeyDown(s.focused, ev))
	if s.page == p { // the key hasn't led to another one
		err = errors.Join(err, s.handleClickResult(ctx, p.KeyUp(s.focused, ev)))
	}
	return err
}

// ClickAt clicks at a place in the document while the keys held are down.
func (s *WebSession) ClickAt(ctx context.Context, x, y float64, held content.Held) error {
	p := s.page
	if p == nil {
		return errors.New("no page loaded")
	}
	p.Held = held
	res := p.Click(x, y, s.focused)
	p.Held = content.Held{}
	return s.handleClickResult(ctx, res)
}

// Close releases the current page's JS runtime and sockets.
func (s *WebSession) Close() {
	if s.page != nil {
		_ = s.page.Close()
		s.page = nil
	}
	if s.shared != nil {
		s.shared.Close()
	}
	s.focused = nil
	if s.stopCache != nil {
		select {
		case <-s.stopCache():
		case <-time.After(3 * time.Second): // the files are fetched again
		}
	}
}

// Open loads target into the session, settling timers and async fetches.
func (s *WebSession) Open(ctx context.Context, target string, push bool) error {
	return s.open(ctx, target, push, "")
}

// open is Open with how the page is asked for: content.Options.Cache.
func (s *WebSession) open(ctx context.Context, target string, push bool, cache string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return errors.New("empty URL")
	}
	exists := func(p string) bool {
		if s.env.ReadFile != nil {
			_, err := s.env.ReadFile(ctx, p)
			return err == nil
		}
		_, err := os.Stat(p)
		return err == nil
	}
	target = NormalizeTarget(target, exists)
	if fetch.SchemeOf(target) == "" && !strings.Contains(target, "://") {
		if strings.HasPrefix(target, "/") {
			target = "file://" + target // of a shell's volume, or absolute on this host
		} else if abs, err := filepath.Abs(target); err == nil {
			target = "file://" + filepath.ToSlash(abs)
		} else {
			target = "file://" + target
		}
	}
	start := time.Now()
	p, err := content.LoadWithOptions(ctx, target, content.Options{
		Cache:          cache,
		ViewportWidth:  s.opt.Width,
		ViewportHeight: s.opt.Height,
		PixelRatio:     s.opt.Scale,
		Fetcher:        s.fetcher,
		Store:          s.store,
		SessionStorage: s.stored,
		Broadcast:      s.bus(),
		ScriptCache:    s.scripts,
		Icons:          s.icons,
		NoJS:           s.opt.NoJS,
		ChooseFiles:    s.opt.ChooseFiles,
		WallClock:      true,
		Settle:         s.opt.Settle,
		AsyncImages:    s.opt.AsyncImages,
		DarkMode:       s.opt.Dark,
		Engaged:        s.engaged(),
		Motion:         s.opt.Motion,
		Spawn:          s.env.Spawn,
	})
	if err != nil {
		return err
	}
	s.installPage(p, time.Since(start), push)
	return nil
}

func (s *WebSession) post(ctx context.Context, sub content.FormSubmission) error {
	start := time.Now()
	p, err := content.LoadFormPost(ctx, sub, content.Options{
		ViewportWidth:  s.opt.Width,
		ViewportHeight: s.opt.Height,
		PixelRatio:     s.opt.Scale,
		Fetcher:        s.fetcher,
		Store:          s.store,
		SessionStorage: s.stored,
		Broadcast:      s.bus(),
		ScriptCache:    s.scripts,
		Icons:          s.icons,
		NoJS:           s.opt.NoJS,
		ChooseFiles:    s.opt.ChooseFiles,
		WallClock:      true,
		Settle:         s.opt.Settle,
		AsyncImages:    s.opt.AsyncImages,
		DarkMode:       s.opt.Dark,
		Engaged:        s.engaged(),
		Motion:         s.opt.Motion,
		Spawn:          s.env.Spawn,
	})
	if err != nil {
		return err
	}
	s.installPage(p, time.Since(start), true)
	return nil
}

// engaged is content.Options.Engaged: nil lets pages play sound at once.
func (s *WebSession) engaged() func(*url.URL) bool {
	if !s.opt.NoFreeSound {
		return nil
	}
	return func(*url.URL) bool { return false }
}

// bus is what the pages of the session have together.
func (s *WebSession) bus() *content.BroadcastBus {
	if s.shared == nil {
		s.shared = content.NewBroadcastBus()
		s.shared.ClearsFor(s.fetcher, s.store)
		if s.env.Spawn != nil {
			s.shared.Outlive(context.Background(), s.env.Spawn)
		}
	}
	return s.shared
}

func (s *WebSession) installPage(p *content.Page, dur time.Duration, push bool) {
	if s.page != nil {
		_ = s.page.Close()
	}
	s.page = p
	s.focused = nil
	s.scrollY = 0
	s.loadDur = dur
	s.evals = nil
	s.lastShot = ""
	if push && p.URL != "" {
		s.history = append(s.history[:min(s.histAt+1, len(s.history))], p.URL)
		s.histAt = len(s.history) - 1
	}
	// Run an initial layout so bounding rects and hit-testing are immediately ready.
	p.LayoutBox(s.opt.Width, nil)
}

// Tick pumps posted async JS tasks (fetch/WebSocket/IDB), timers, and rAF for dur.
func (s *WebSession) Tick(ctx context.Context, dur time.Duration) (changes int) {
	if s.page == nil {
		return 0
	}
	deadline := time.Now().Add(dur)
	for {
		if s.opt.Motion {
			s.page.ShowMotion()
		}
		dirty, nextWait, wantsFrame := s.page.Tick()
		if dirty {
			changes++
		}
		if s.page.PendingReload {
			s.page.PendingReload = false
			_ = s.open(ctx, s.page.URL, false, "no-cache")
			return changes + 1
		}
		if s.page.PendingPost != nil {
			sub := *s.page.PendingPost
			s.page.PendingPost = nil
			_ = s.post(ctx, sub)
			return changes + 1
		}
		if s.page.PendingNav != "" {
			nav := s.page.PendingNav
			s.page.PendingNav = ""
			if abs, err := s.page.Resolve(nav); err == nil {
				nav = abs
			}
			_ = s.Open(ctx, nav, true)
			return changes + 1
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return changes
		}
		sleep := 15 * time.Millisecond
		if wantsFrame {
			sleep = 16 * time.Millisecond
		} else if nextWait > 0 && nextWait < sleep {
			sleep = nextWait
		}
		if rem := time.Until(deadline); rem < sleep {
			sleep = rem
		}
		if sleep > 0 {
			select {
			case <-time.After(sleep):
			case <-ctx.Done():
				return changes
			}
		}
	}
}

// Picture is the current scrolled viewport at Scale.
func (s *WebSession) Picture() (*image.NRGBA, error) {
	if s.page == nil {
		return nil, errors.New("no page loaded")
	}
	scale := s.opt.Scale
	if scale <= 0 {
		scale = 1
	}
	w := int(s.opt.Width * scale)
	h := int(s.opt.Height * scale)
	sy := int(s.scrollY * scale)
	buf := image.NewNRGBA(image.Rect(0, sy, w, sy+h))
	s.page.RenderViewport(buf, scale, s.focused)
	return &image.NRGBA{Pix: buf.Pix, Stride: buf.Stride, Rect: image.Rect(0, 0, w, h)}, nil
}

// Screenshot is Picture as a PNG file.
func (s *WebSession) Screenshot(path string) (int, error) {
	outImg, err := s.Picture()
	if err != nil {
		return 0, err
	}
	var enc bytesBuf
	if err := png.Encode(&enc, outImg); err != nil {
		return 0, err
	}
	data := enc.bytes()
	if err := s.writeFile(path, data); err != nil {
		return 0, err
	}
	s.lastShot = path
	return len(data), nil
}

type bytesBuf struct{ b []byte }

func (b *bytesBuf) Write(p []byte) (int, error) { b.b = append(b.b, p...); return len(p), nil }
func (b *bytesBuf) bytes() []byte               { return b.b }

// Report builds a structured snapshot of the current page.
func (s *WebSession) Report() WebTermReport {
	if s.page == nil {
		return WebTermReport{Viewport: [2]float64{s.opt.Width, s.opt.Height}}
	}
	p := s.page
	box := p.LayoutBox(s.opt.Width, s.focused)
	var ew, eh float64
	if box != nil {
		ew, eh = box.Extent()
	}
	_, cErrs, nErrs := p.TelemetrySummary()
	_, links := p.Outline()
	forms := countForms(p.Doc)
	txt := ""
	if body := p.Doc.First("body"); body != nil {
		txt = visibleText(body)
		if len(txt) > 400 {
			txt = txt[:400] + "…"
		}
	}
	return WebTermReport{
		URL:           p.URL,
		Origin:        p.Origin(),
		Title:         p.Title,
		LoadMS:        s.loadDur.Milliseconds(),
		Viewport:      [2]float64{s.opt.Width, s.opt.Height},
		Extent:        [2]float64{ew, eh},
		ScriptsRun:    p.ScriptsRun,
		ConsoleErrors: cErrs,
		NetworkErrors: nErrs,
		Warnings:      p.Warnings,
		Console:       p.ConsoleSnapshot(),
		Network:       p.NetworkSnapshot(),
		Cookies:       p.CookiesSnapshot(),
		LocalStorage:  p.LocalStorageSnapshot(),
		Evals:         s.evals,
		ShotPath:      s.lastShot,
		TextPreview:   txt,
		LinksCount:    len(links),
		FormsCount:    forms,
	}
}

// RunWebTerm runs webterm in batch or interactive REPL mode.
func RunWebTerm(ctx context.Context, opt *WebTermOptions, env WebTermEnv) error {
	if opt.Help {
		_, err := fmt.Fprintln(env.Out, WebTermUsage)
		return err
	}
	sess, err := NewWebSession(ctx, opt, env)
	if err != nil {
		return err
	}
	defer sess.Close()

	if opt.URL != "" {
		if err := sess.Open(ctx, opt.URL, true); err != nil {
			return err
		}
		if !opt.NoJS && opt.Settle > 0 {
			sess.Tick(ctx, min(opt.Settle, 300*time.Millisecond))
		}
	}

	if opt.JSON {
		sess.env.Out = io.Discard // keep stdout pure JSON while running --cmd steps
	}
	for _, cmd := range opt.Cmds {
		if err := sess.Exec(ctx, cmd); err != nil {
			fmt.Fprintf(env.Err, "cmd %q: %v\n", cmd, err)
		}
	}
	sess.env.Out = env.Out
	for _, expr := range opt.Evals {
		if sess.page == nil {
			return errors.New("webterm: --eval requires a loaded URL")
		}
		res, err := sess.page.EvalConsole(expr)
		ev := WebTermEval{Expr: expr, Result: res}
		if err != nil {
			ev.Error = err.Error()
		}
		sess.evals = append(sess.evals, ev)
		sess.Tick(ctx, 100*time.Millisecond)
	}
	if opt.Shot != "" && sess.page != nil {
		if _, err := sess.Screenshot(opt.Shot); err != nil {
			return err
		}
	}

	batch := opt.JSON || opt.Shot != "" || len(opt.Evals) > 0 || len(opt.Cmds) > 0 || opt.FailOnError
	if batch && !opt.REPL {
		rep := sess.Report()
		if opt.JSON {
			enc := json.NewEncoder(env.Out)
			enc.SetIndent("", "  ")
			if err := enc.Encode(rep); err != nil {
				return err
			}
		} else {
			sess.printSummary(env.Out, rep)
		}
		if opt.FailOnError && (rep.ConsoleErrors > 0 || rep.NetworkErrors > 0) {
			return fmt.Errorf("webterm: %d console errors, %d network errors", rep.ConsoleErrors, rep.NetworkErrors)
		}
		return nil
	}

	// Interactive Web Terminal REPL.
	if sess.page != nil {
		sess.printSummary(env.Out, sess.Report())
	} else {
		fmt.Fprintln(env.Out, "GoDeep Web Terminal (pure Go pkg/web). Type 'open URL' or 'help'.")
	}
	if env.In == nil {
		return nil
	}
	sc := bufio.NewScanner(env.In)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for {
		if env.TTY {
			host := "empty"
			if sess.page != nil && sess.page.Base != nil && sess.page.Base.Host != "" {
				host = sess.page.Base.Host
			}
			fmt.Fprintf(env.Out, "webterm[%s]> ", host)
		}
		if !sc.Scan() {
			break
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if line == "quit" || line == "exit" || line == "q" {
			break
		}
		if err := sess.Exec(ctx, line); err != nil {
			fmt.Fprintf(env.Err, "error: %v\n", err)
		}
	}
	return sc.Err()
}

// Exec executes one interactive webterm command line.
func (s *WebSession) Exec(ctx context.Context, line string) error {
	line = strings.TrimSpace(line)
	if line == "" {
		return nil
	}
	if strings.HasPrefix(line, ":") {
		line = "eval " + strings.TrimSpace(line[1:])
	}
	cmd, rest, _ := strings.Cut(line, " ")
	cmd = strings.ToLower(strings.TrimSpace(cmd))
	rest = strings.TrimSpace(rest)

	switch cmd {
	case "help", "?":
		fmt.Fprintln(s.env.Out, `Commands:
  open URL              load URL into the pure-Go browser
  back | reload         navigate back or reload current page
  status | report       show page summary, errors, layout size
  console [errors]      show JS console logs & uncaught exceptions
  errors                show JS console errors + failed network requests
  eval EXPR  (or :EXPR) evaluate JavaScript in the live page
  net [errors]          show network waterfall (method, status, bytes, ms)
  dom [SELECTOR]        inspect DOM nodes matching CSS selector (default body)
  text [SELECTOR]       show visible text of selector or page
  links                 list extracted page links
  forms                 list all form controls and current values
  rect SELECTOR         show CSS bounding box and computed styles
  click SELECTOR | X Y  click element or CSS coordinates
  type [SELECTOR] TEXT  type UTF-8 text into focused or selected input
  key NAME              send Enter, Backspace, Tab, Shift+Tab, Escape
  scroll Y              scroll viewport to CSS pixel Y
  tick [MS]             pump JS timers/fetch/rAF (default 200ms)
  shot [PATH]           save viewport PNG screenshot (default webterm.png)
  cookies | storage     inspect godeep.db cookies or localStorage
  quit                  exit webterm`)
		return nil

	case "open", "go":
		if rest == "" {
			return errors.New("usage: open URL")
		}
		if err := s.Open(ctx, rest, true); err != nil {
			return err
		}
		s.printSummary(s.env.Out, s.Report())
		return nil

	case "back":
		if s.histAt <= 0 {
			return errors.New("no previous page in history")
		}
		s.histAt--
		if err := s.open(ctx, s.history[s.histAt], false, "force-cache"); err != nil {
			return err
		}
		s.printSummary(s.env.Out, s.Report())
		return nil

	case "reload":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		if err := s.open(ctx, s.page.URL, false, "no-cache"); err != nil {
			return err
		}
		s.printSummary(s.env.Out, s.Report())
		return nil

	case "status", "info", "report":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		if rest == "json" {
			enc := json.NewEncoder(s.env.Out)
			enc.SetIndent("", "  ")
			return enc.Encode(s.Report())
		}
		s.printSummary(s.env.Out, s.Report())
		return nil

	case "console":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		filter := strings.ToLower(rest)
		entries := s.page.ConsoleSnapshot()
		n := 0
		for _, e := range entries {
			if filter == "errors" || filter == "error" {
				if e.Level != "error" {
					continue
				}
			} else if filter != "" && e.Level != filter {
				continue
			}
			fmt.Fprintf(s.env.Out, "[%s] %s\n", e.Level, e.Text)
			n++
		}
		if n == 0 {
			fmt.Fprintln(s.env.Out, "(no console entries)")
		}
		return nil

	case "errors":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		count := 0
		for _, e := range s.page.ConsoleSnapshot() {
			if e.Level == "error" {
				fmt.Fprintf(s.env.Out, "JS ERROR: %s\n", e.Text)
				count++
			}
		}
		for _, n := range s.page.NetworkSnapshot() {
			if n.Error != "" || n.Status >= 400 {
				fmt.Fprintf(s.env.Out, "NET ERROR: %s %d %s (%s)\n", n.Method, n.Status, n.URL, n.Error)
				count++
			}
		}
		for _, w := range s.page.Warnings {
			fmt.Fprintf(s.env.Out, "WARN: %s\n", w)
			count++
		}
		if count == 0 {
			fmt.Fprintln(s.env.Out, "0 errors")
		}
		return nil

	case "eval":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		if rest == "" {
			return errors.New("usage: eval EXPR")
		}
		res, err := s.page.EvalConsole(rest)
		if err != nil {
			return err
		}
		fmt.Fprintln(s.env.Out, res)
		s.Tick(ctx, 50*time.Millisecond)
		return nil

	case "net":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		onlyErr := strings.EqualFold(rest, "errors")
		reqs := s.page.NetworkSnapshot()
		for _, r := range reqs {
			if onlyErr && r.Error == "" && r.Status < 400 {
				continue
			}
			errTag := ""
			if r.Error != "" {
				errTag = " ERR=" + r.Error
			}
			fmt.Fprintf(s.env.Out, "%-4s %3d %8dB %4dms %-10s %s%s\n", r.Method, r.Status, r.Bytes, r.DurationMS, r.Kind, r.URL, errTag)
		}
		if len(reqs) == 0 {
			fmt.Fprintln(s.env.Out, "(no network entries)")
		}
		return nil

	case "dom":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		nodes := s.queryNodes(rest)
		if len(nodes) == 0 {
			return fmt.Errorf("no element matches %q", rest)
		}
		for i, n := range nodes {
			if i >= 20 {
				fmt.Fprintf(s.env.Out, "... (%d more)\n", len(nodes)-i)
				break
			}
			printDOMTree(s.env.Out, n, 0, 3)
		}
		return nil

	case "text":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		nodes := s.queryNodes(rest)
		if len(nodes) == 0 {
			return fmt.Errorf("no element matches %q", rest)
		}
		for _, n := range nodes {
			if txt := visibleText(n); txt != "" {
				fmt.Fprintln(s.env.Out, txt)
			}
		}
		return nil

	case "links":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		_, links := s.page.Outline()
		for i, l := range links {
			fmt.Fprintf(s.env.Out, "[%d] %s -> %s\n", i, l.Text, l.Href)
		}
		if len(links) == 0 {
			fmt.Fprintln(s.env.Out, "(no links)")
		}
		return nil

	case "forms":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		n := 0
		s.page.Doc.Walk(func(nd *webdom.Node) {
			if nd.Type != webdom.TypeElement {
				return
			}
			if nd.Tag == "input" || nd.Tag == "textarea" || nd.Tag == "button" || nd.Tag == "select" {
				x, y, w, h, _ := s.page.Rect(nd)
				fmt.Fprintf(s.env.Out, "[%d] <%s type=%q id=%q name=%q value=%q checked=%v> (%.0f,%.0f %.0fx%.0f)\n",
					n, nd.Tag, nd.Get("type"), nd.Get("id"), nd.Get("name"), nd.Get("value"), nd.HasAttr("checked"), x, y, w, h)
				n++
			}
		})
		if n == 0 {
			fmt.Fprintln(s.env.Out, "(no form controls)")
		}
		return nil

	case "rect":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		if rest == "" {
			return errors.New("usage: rect SELECTOR")
		}
		nd := s.firstMatch(rest)
		if nd == nil {
			return fmt.Errorf("no element matches %q", rest)
		}
		x, y, w, h, ok := s.page.Rect(nd)
		fmt.Fprintf(s.env.Out, "<%s> rect=(%.1f, %.1f, %.1fx%.1f) ok=%v display=%q color=%q bg=%q font=%q\n",
			nd.Tag, x, y, w, h, ok,
			s.page.ComputedStyle(nd, "display"),
			s.page.ComputedStyle(nd, "color"),
			s.page.ComputedStyle(nd, "background-color"),
			s.page.ComputedStyle(nd, "font-size"))
		return nil

	case "click":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		if rest == "" {
			return errors.New("usage: click SELECTOR | click X Y")
		}
		var cx, cy float64
		parts := strings.Fields(rest)
		if len(parts) == 2 {
			if x, err1 := strconv.ParseFloat(parts[0], 64); err1 == nil {
				if y, err2 := strconv.ParseFloat(parts[1], 64); err2 == nil {
					cx, cy = x, y
					goto doClick
				}
			}
		}
		{
			nd := s.firstMatch(rest)
			if nd == nil {
				return fmt.Errorf("no element matches %q", rest)
			}
			x, y, w, h, ok := s.page.Rect(nd)
			if !ok {
				return fmt.Errorf("element %q has no layout box", rest)
			}
			cx, cy = x+w/2, y+s.scrollY+h/2
		}
	doClick:
		res := s.page.Click(cx, cy, s.focused)
		return s.handleClickResult(ctx, res)

	case "type":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		if rest == "" {
			return errors.New("usage: type [SELECTOR] TEXT")
		}
		text := rest
		if first, after, ok := strings.Cut(rest, " "); ok && (strings.HasPrefix(first, "#") || strings.HasPrefix(first, ".") || strings.HasPrefix(first, "input") || strings.HasPrefix(first, "textarea")) {
			if nd := s.firstMatch(first); nd != nil {
				s.focused = nd
				text = after
			}
		}
		if s.focused == nil {
			return errors.New("no focused input (pass selector: type #id text)")
		}
		res := s.page.KeyInput(s.focused, content.KeyInputEvent{Text: text})
		return s.handleClickResult(ctx, res)

	case "key":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		k := strings.TrimSpace(rest)
		shift := false
		if strings.HasPrefix(strings.ToLower(k), "shift+") {
			shift = true
			k = k[len("shift+"):]
		}
		switch strings.ToLower(k) {
		case "enter", "return":
			k = "Enter"
		case "backspace", "bs":
			k = "Backspace"
		case "delete", "del":
			k = "Delete"
		case "tab":
			k = "Tab"
		case "esc", "escape":
			k = "Escape"
		}
		res := s.page.KeyInput(s.focused, content.KeyInputEvent{Key: k, Shift: shift})
		return s.handleClickResult(ctx, res)

	case "scroll":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		y, err := strconv.ParseFloat(rest, 64)
		if err != nil || y < 0 {
			return errors.New("usage: scroll Y")
		}
		s.scrollY = y
		s.page.ScrollTo(0, y)
		fmt.Fprintf(s.env.Out, "scrolled to y=%.0f\n", y)
		return nil

	case "tick":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		ms := 200
		if rest != "" {
			if n, err := strconv.Atoi(rest); err == nil && n > 0 {
				ms = n
			}
		}
		n := s.Tick(ctx, time.Duration(ms)*time.Millisecond)
		fmt.Fprintf(s.env.Out, "tick %dms: %d updates\n", ms, n)
		return nil

	case "shot", "screenshot":
		path := rest
		if path == "" {
			path = "webterm.png"
		}
		n, err := s.Screenshot(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(s.env.Out, "saved %s (%d bytes)\n", path, n)
		return nil

	case "cookies":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		ck := s.page.CookiesSnapshot()
		printSortedKV(s.env.Out, ck, "(no cookies)")
		return nil

	case "storage", "localstorage":
		if s.page == nil {
			return errors.New("no page loaded")
		}
		ls := s.page.LocalStorageSnapshot()
		printSortedKV(s.env.Out, ls, "(empty localStorage)")
		return nil

	default:
		return fmt.Errorf("unknown command %q (type 'help')", cmd)
	}
}

func (s *WebSession) handleClickResult(ctx context.Context, res content.ClickResult) error {
	if res.Blur {
		s.focused = nil
	}
	if res.Focus != nil {
		s.focused = res.Focus
	}
	if res.ScrollTo != nil {
		s.scrollY = *res.ScrollTo
		s.page.ScrollTo(0, s.scrollY)
	}
	if res.Post != nil {
		if err := s.post(ctx, *res.Post); err != nil {
			return err
		}
		s.printSummary(s.env.Out, s.Report())
		return nil
	}
	if res.Navigate != "" {
		if err := s.Open(ctx, res.Navigate, true); err != nil {
			return err
		}
		s.printSummary(s.env.Out, s.Report())
		return nil
	}
	s.Tick(ctx, 50*time.Millisecond)
	fmt.Fprintf(s.env.Out, "ok (changed=%v focus=%v)\n", res.Changed, s.focused != nil)
	return nil
}

func (s *WebSession) queryNodes(sel string) []*webdom.Node {
	if s.page == nil || s.page.Doc == nil {
		return nil
	}
	sel = strings.TrimSpace(sel)
	if sel == "" {
		if b := s.page.Doc.First("body"); b != nil {
			return []*webdom.Node{b}
		}
		return []*webdom.Node{s.page.Doc}
	}
	parsed, err := css.ParseSelectors(sel)
	if err != nil || len(parsed) == 0 {
		return nil
	}
	var out []*webdom.Node
	s.page.Doc.Walk(func(n *webdom.Node) {
		if n.Type == webdom.TypeElement && css.MatchAny(parsed, n) {
			out = append(out, n)
		}
	})
	return out
}

func (s *WebSession) firstMatch(sel string) *webdom.Node {
	if nodes := s.queryNodes(sel); len(nodes) > 0 {
		return nodes[0]
	}
	return nil
}

func (s *WebSession) printSummary(w io.Writer, r WebTermReport) {
	fmt.Fprintf(w, "URL:      %s\n", r.URL)
	fmt.Fprintf(w, "Title:    %s\n", r.Title)
	fmt.Fprintf(w, "Layout:   viewport %.0fx%.0f, document %.0fx%.0f, loaded in %dms\n",
		r.Viewport[0], r.Viewport[1], r.Extent[0], r.Extent[1], r.LoadMS)
	fmt.Fprintf(w, "Runtime:  %d scripts, %d console errors, %d network errors, %d warnings, %d links, %d forms\n",
		r.ScriptsRun, r.ConsoleErrors, r.NetworkErrors, len(r.Warnings), r.LinksCount, r.FormsCount)
	if r.ShotPath != "" {
		fmt.Fprintf(w, "Shot:     %s\n", r.ShotPath)
	}
	for _, ev := range r.Evals {
		if ev.Error != "" {
			fmt.Fprintf(w, "Eval:     %s -> ERROR: %s\n", ev.Expr, ev.Error)
		} else {
			fmt.Fprintf(w, "Eval:     %s -> %s\n", ev.Expr, ev.Result)
		}
	}
	if r.ConsoleErrors > 0 {
		fmt.Fprintln(w, "Console Errors:")
		shown := 0
		for _, c := range r.Console {
			if c.Level == "error" {
				fmt.Fprintf(w, "  - %s\n", c.Text)
				shown++
				if shown >= 10 {
					break
				}
			}
		}
	}
	if r.NetworkErrors > 0 {
		fmt.Fprintln(w, "Network Errors:")
		shown := 0
		for _, n := range r.Network {
			if n.Error != "" || n.Status >= 400 {
				fmt.Fprintf(w, "  - %s %d %s (%s)\n", n.Method, n.Status, n.URL, n.Error)
				shown++
				if shown >= 10 {
					break
				}
			}
		}
	}
}

func visibleText(root *webdom.Node) string {
	var b strings.Builder
	var walk func(*webdom.Node)
	walk = func(n *webdom.Node) {
		if n == nil {
			return
		}
		if n.Type == webdom.TypeElement && (n.Tag == "script" || n.Tag == "style" || n.Tag == "noscript") {
			return
		}
		if n.Type == webdom.TypeText {
			b.WriteString(n.Text)
			b.WriteByte(' ')
			return
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	return strings.Join(strings.Fields(b.String()), " ")
}

func countForms(doc *webdom.Node) int {
	if doc == nil {
		return 0
	}
	n := 0
	doc.Walk(func(nd *webdom.Node) {
		if nd.Type == webdom.TypeElement && nd.Tag == "form" {
			n++
		}
	})
	return n
}

func printDOMTree(w io.Writer, n *webdom.Node, depth, maxDepth int) {
	if n == nil || depth > maxDepth {
		return
	}
	ind := strings.Repeat("  ", depth)
	switch n.Type {
	case webdom.TypeText:
		t := strings.Join(strings.Fields(n.Text), " ")
		if t != "" {
			if len(t) > 80 {
				t = t[:80] + "…"
			}
			fmt.Fprintf(w, "%s%q\n", ind, t)
		}
	case webdom.TypeElement:
		var b strings.Builder
		b.WriteString("<" + n.Tag)
		if id := n.Get("id"); id != "" {
			b.WriteString(` id="` + id + `"`)
		}
		if cls := n.Get("class"); cls != "" {
			b.WriteString(` class="` + cls + `"`)
		}
		if href := n.Get("href"); href != "" {
			b.WriteString(` href="` + href + `"`)
		}
		if src := n.Get("src"); src != "" {
			b.WriteString(` src="` + src + `"`)
		}
		b.WriteByte('>')
		fmt.Fprintf(w, "%s%s\n", ind, b.String())
		for _, c := range n.Children {
			printDOMTree(w, c, depth+1, maxDepth)
		}
	default:
		for _, c := range n.Children {
			printDOMTree(w, c, depth, maxDepth)
		}
	}
}

func printSortedKV(w io.Writer, m map[string]string, emptyMsg string) {
	if len(m) == 0 {
		fmt.Fprintln(w, emptyMsg)
		return
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(w, "%s = %s\n", k, m[k])
	}
}

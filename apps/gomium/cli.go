// Package gomium is the browser's command line: Chromium's headless switches
// (this file), and webterm, a terminal on a page. The window is gomiumgio and
// the engine pkg/web.
package gomium

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

// CLIUsage describes the command's switches.
const CLIUsage = `usage: gomium [SWITCHES] [MODE] [URL|PATH]
  opens a window in godeep's desktop; with a switch below, a page without one
  --headless              load the page without a window
  --dump-dom              print the page's document after its scripts ran
  --screenshot[=PATH]     save a picture of the page (default screenshot.png)
  --window-size=W,H       the page's size (default 800,600)
  --force-device-scale-factor=N
  --timeout=MS            how long scripts may go on after loading (default 1000)
  --mode=NAME             this launch in another mode than chromium162
  --modes                 the modes there are, and the one that Gomium starts in
  --choose-mode=NAME      keep that mode as the default for future launches
  --compare-modes[=A,B]   what two modes have otherwise (default: chromium162
                          and gomium162)
  --mode-gaps             where the browser isn't as Chromium yet
  --incognito             open a window that keeps nothing
  --mute-audio            play no sound, for a window that a script opens
  --debug-log=PATH        write what the browser does, and why, to PATH: requests,
                          cookies, cache, scripts, loading, layout; no values of
                          cookies, no bodies (tools/modecheck -logs compares it
                          with Chrome's logs)
  --debug-log-secrets     have it write values of cookies and storage, headers and
                          whole addresses too: keep such a log private
  --signin-log            print what happened at the last sign-ins, without
                          anything private: addresses, statuses, errors
  --user-data-dir=PATH    keep everything there instead of with the person's own data
  --remote-debugging-port=N
                          let programs on this computer drive the browser, as
                          Puppeteer does; 0: any free port, which is then in the
                          file DevToolsActivePort. Needs a --user-data-dir
  --remote-debugging-pipe the same for the program that starts the browser, over
                          the files 3 and 4
  --remote-allow-origins=A,B
                          pages that may connect to that port; *: all
  --import                import bookmarks, settings, and history from the default
                          installed browser (Chrome, Edge, Brave, or Chromium)
  --import-from=SOURCE    import from a specific browser name, profile ID, or
                          profile directory path (e.g. chrome, edge, brave)
  --import-bookmarks=PATH import bookmarks from a Netscape HTML bookmarks file
  --list-import-sources   list installed browser profiles that can be imported
  --help                  this text
Other switches are ignored, as Chromium does. webterm has a page's console.`

// CLIOptions are the parsed switches.
type CLIOptions struct {
	Target        string
	Headless      bool
	DumpDOM       bool
	Screenshot    string // where to; "": none
	Width, Height int
	Sized         bool // --window-size gave them
	Scale         float64
	Timeout       time.Duration
	Help          bool
	SignInLog     bool
	MuteAudio     bool
	Incognito     bool
	DebugLog      string // where to; "": none
	DebugSecrets  bool
	Mode          string // this time; "": the one chosen
	Modes, Gaps   bool
	Compare       bool
	ChooseMode    string
	CompareModes  [2]string // with Compare; "": as CLIUsage says
	UserData      string    // "": the person's own
	DebugPort     int       // -1: none
	DebugPipe     bool
	AllPopups     bool   // also those that nobody clicked for
	Automation    bool   // see Driven
	DebugPipes        string // the numbers of the pipe's handles on Windows, "": files 3 and 4
	DebugOrigins      string // with commas
	Import            bool
	ImportFrom        string
	ImportBookmarks   string
	ListImportSources bool
}

// Driven reports whether pages are told that a program drives the browser: navigator.webdriver
// (content/child/runtime_features.cc). A port with a number is for tools to look, and not for that.
func (o *CLIOptions) Driven() bool {
	return o.Automation || o.Headless || o.DebugPipe || o.DebugPort == 0
}

// Attaches reports whether clients from outside are to drive the browser.
func (o *CLIOptions) Attaches() bool { return o.DebugPort >= 0 || o.DebugPipe }

// builtinModeName reports whether s names a built-in browser mode
// (case-insensitively, including legacy aliases like "chromium") and returns
// its canonical name.
func builtinModeName(s string) (string, bool) {
	cand := mode.Renamed(strings.ToLower(s))
	for _, m := range mode.Builtin().Modes {
		if m.Name == cand {
			return cand, true
		}
	}
	return "", false
}

// ParseCLIArgs reads Chromium's switches.
func ParseCLIArgs(args []string) (*CLIOptions, error) {
	o := &CLIOptions{Width: 800, Height: 600, Scale: 1, Timeout: time.Second, DebugPort: -1}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			rest := args[i+1:]
			if len(rest) > 0 && o.Target == "" {
				o.Target = rest[0]
			}
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			if o.Mode == "" {
				if m, ok := builtinModeName(a); ok {
					o.Mode = m
					continue
				}
			}
			if o.Target != "" {
				return nil, fmt.Errorf("one page at a time: %s or %s", o.Target, a)
			}
			o.Target = a
			continue
		}
		name, val, hasEq := strings.Cut(strings.TrimLeft(a, "-"), "=")
		nextVal := func() string {
			if !hasEq && val == "" && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				return args[i]
			}
			return val
		}
		bad := func(v string) error { return fmt.Errorf("%s: not a value for --%s", v, name) }
		switch name {
		case "headless":
			o.Headless = true
		case "dump-dom":
			o.Headless, o.DumpDOM = true, true
		case "screenshot":
			if o.Headless, o.Screenshot = true, val; val == "" {
				o.Screenshot = "screenshot.png"
			}
		case "window-size":
			v := nextVal()
			w, h, _ := strings.Cut(v, ",")
			var err1, err2 error
			o.Sized = true
			o.Width, err1 = strconv.Atoi(w)
			o.Height, err2 = strconv.Atoi(h)
			if err1 != nil || err2 != nil || o.Width < 1 || o.Height < 1 || o.Width > 16384 || o.Height > 16384 {
				return nil, bad(v)
			}
		case "force-device-scale-factor":
			v := nextVal()
			f, err := strconv.ParseFloat(v, 64)
			if err != nil || !(f >= 0.25 && f <= 8) {
				return nil, bad(v)
			}
			o.Scale = f
		case "timeout":
			v := nextVal()
			ms, err := strconv.Atoi(v)
			if err != nil || ms < 0 {
				return nil, bad(v)
			}
			o.Timeout = time.Duration(ms) * time.Millisecond
		case "mode":
			v := nextVal()
			if v == "" {
				return nil, bad(v)
			}
			o.Mode = mode.Renamed(strings.ToLower(v))
		case "modes":
			o.Modes = true
		case "mode-gaps":
			o.Gaps = true
		case "choose-mode":
			v := nextVal()
			if v == "" {
				return nil, bad(v)
			}
			o.ChooseMode = mode.Renamed(strings.ToLower(v))
		case "compare-modes":
			o.Compare = true
			if val != "" {
				a, b, ok := strings.Cut(val, ",")
				if !ok || a == "" || b == "" {
					return nil, bad(val)
				}
				o.CompareModes = [2]string{a, b}
			}
		case "debug-log":
			v := nextVal()
			if v == "" {
				return nil, bad(v)
			}
			o.DebugLog = v
		case "debug-log-secrets":
			o.DebugSecrets = true
		case "user-data-dir":
			if o.UserData = nextVal(); o.UserData == "" {
				return nil, bad("")
			}
		case "remote-debugging-port":
			if port, err := strconv.Atoi(nextVal()); err == nil && port >= 0 && port <= 65535 { // else none, as Chromium
				o.DebugPort = port
			}
		case "remote-debugging-pipe":
			o.DebugPipe = true
			if strings.EqualFold(val, "cbor") {
				return nil, errors.New("--remote-debugging-pipe=cbor: only JSON")
			}
		case "disable-popup-blocking":
			o.AllPopups = true
		case "enable-automation":
			o.Automation = true
		case "remote-debugging-io-pipes":
			o.DebugPipes = val
		case "remote-allow-origins":
			o.DebugOrigins = val
		case "incognito":
			o.Incognito = true
		case "mute-audio":
			o.MuteAudio = true
		case "signin-log":
			o.SignInLog = true
		case "import":
			o.Import = true
		case "import-from":
			v := nextVal()
			if v == "" {
				return nil, bad(v)
			}
			o.ImportFrom = v
		case "import-bookmarks":
			v := nextVal()
			if v == "" {
				return nil, bad(v)
			}
			o.ImportBookmarks = v
		case "list-import-sources":
			o.ListImportSources = true
		case "help", "h":
			o.Help = true
		}
	}
	return o, nil
}

// RunHeadless loads the page without a window and does what the switches ask.
func RunHeadless(ctx context.Context, o *CLIOptions, env WebTermEnv) (err error) {
	if o.Target == "" {
		return errors.New(CLIUsage)
	}
	s, err := NewWebSession(ctx, &WebTermOptions{
		Width: float64(o.Width), Height: float64(o.Height), Scale: o.Scale, Settle: o.Timeout, Mode: o.Mode,
	}, env)
	if err != nil {
		return err
	}
	if o.DebugLog != "" {
		d := DebugTo(s.fetcher, o.DebugLog, o.DebugSecrets, s.writeFile)
		defer func() { err = errors.Join(err, d.Close(ctx)) }()
	}
	defer s.Close()
	if err := s.Open(ctx, o.Target, true); err != nil {
		return err
	}
	if o.DumpDOM {
		if _, err := fmt.Fprintln(s.env.Out, s.page.Doc.InnerHTML()); err != nil {
			return err
		}
	}
	if o.Screenshot != "" {
		n, err := s.Screenshot(o.Screenshot)
		if err != nil {
			return err
		}
		fmt.Fprintf(s.env.Err, "%d bytes written to file %s\n", n, o.Screenshot)
	}
	return nil
}

// NormalizeTarget turns a bare domain ("example.com/about") into an https URL,
// unless it is a local file that exists.
func NormalizeTarget(target string, exists func(string) bool) string {
	if fetch.SchemeOf(target) != "" || strings.HasPrefix(target, "/") || strings.Contains(target, ":") || !strings.Contains(target, ".") {
		return target
	}
	if exists != nil && exists(target) {
		return target
	}
	return "https://" + target
}

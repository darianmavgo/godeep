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

	"godeep/pkg/web/fetch"
	"godeep/pkg/web/mode"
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
  --help                  this text
Other switches are ignored, as Chromium does. webterm has a page's console.`

// CLIOptions are the parsed switches.
type CLIOptions struct {
	Target        string
	Headless      bool
	DumpDOM       bool
	Screenshot    string // where to; "": none
	Width, Height int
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
}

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
	o := &CLIOptions{Width: 800, Height: 600, Scale: 1, Timeout: time.Second}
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
		case "incognito":
			o.Incognito = true
		case "mute-audio":
			o.MuteAudio = true
		case "signin-log":
			o.SignInLog = true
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

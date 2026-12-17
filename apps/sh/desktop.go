package sh

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/widget/material"

	"godeep/apps/keybind"
	"godeep/kernel/dev"
	"godeep/kernel/font"
	"godeep/kernel/gpu"
	"godeep/kernel/input"
	"godeep/kernel/proc"
	"godeep/kernel/style"
	"godeep/kernel/tty"
	"godeep/kernel/vt"
	"godeep/kernel/wm"
	"godeep/pkg/ai"
	"godeep/pkg/settings"
	"godeep/pkg/yuv"
)

// desktop: terminal windows on the screen. The desktop (this builtin's
// goroutines) owns the compositor and the keyboard; each terminal is a
// process of its own ("termN") with a window, a vt screen, a tty and a
// child sh, like an SSH session. Closing a window ([x], Super+W) kills that
// terminal's shell, which ends its process and so its window; exiting the
// shell does the same.
//
// Keys: typed bytes come from this shell's terminal (TTY.Raw: the console
// keyboard, the Mac's internal one, or the SSH/serial line this was started
// from) and go to the focused window, ^C included. Super combinations are
// the desktop's (they type nothing): Return opens a terminal, W closes the
// focused one, Q leaves. A click on the empty desktop opens a terminal.

func init() {
	builtins["desktop"] = builtin{"desktop [-n N] [-t SECONDS] [-a 1] [-s STYLE] [-g 1]: the desktop, empty at start (nothing loaded ahead of time); a click on the desktop or Super+Return opens a terminal with its own sh, [x] or exit closes one, Super+Q leaves; -n N opens N terminals at start, -a 1 notes, top, lsdev and dmesg on workspaces 1-4, -g 1 the Gio demo (Esc closes it, Cmd+D opens it again); -s picks the style sheet (one stored in godeep.db, such as one captured from Omarchy by omarchystyle, or built in: " + strings.Join(wm.StyleNames(), ", ") + "; default: godeep.db's desktop.style current, else " + defaultStyle + ")", desktopCmd}
}

// defaultStyle is the desktop's style sheet (kernel/wm/styles): the
// gopher's blue-green on charcoal.
const defaultStyle = "godeep"

// Tokyo Night: the terminals' colors where a style sheet doesn't set them.
var (
	termBG     = [3]uint8{0x1a, 0x1b, 0x26}
	termFG     = [3]uint8{0xc0, 0xca, 0xf5}
	termCursor = [3]uint8{0xc0, 0xca, 0xf5}
	termANSI   = [16][3]uint8{
		{0x15, 0x16, 0x1e}, {0xf7, 0x76, 0x8e}, {0x9e, 0xce, 0x6a}, {0xe0, 0xaf, 0x68},
		{0x7a, 0xa2, 0xf7}, {0xbb, 0x9a, 0xf7}, {0x7d, 0xcf, 0xff}, {0xa9, 0xb1, 0xd6},
		{0x41, 0x48, 0x68}, {0xf7, 0x76, 0x8e}, {0x9e, 0xce, 0x6a}, {0xe0, 0xaf, 0x68},
		{0x7a, 0xa2, 0xf7}, {0xbb, 0x9a, 0xf7}, {0x7d, 0xcf, 0xff}, {0xc0, 0xca, 0xf5},
	}
)

// findDisplay is the first ready gpu.Display, preferring one that isn't
// the framebuffer console (e.g. virtio-gpu on Parallels) over the console's.
func findDisplay(env Env) (gpu.Display, string, error) {
	if env.Dev == nil {
		return nil, "", errors.New("no devices")
	}
	var fallback gpu.Display
	var fallbackName string
	// A display that controls scanout (DCP: swaps, vsync) before one that
	// only writes the firmware's framebuffer (xnufb).
	for _, s := range env.Dev.List() {
		if _, ok := s.Service.(gpu.Vsync); ok && s.State == dev.Ready {
			if g, ok := s.Service.(gpu.Display); ok {
				return g, s.Name, nil
			}
		}
	}
	for _, s := range env.Dev.List() {
		g, ok := s.Service.(gpu.Display)
		if !ok || s.State != dev.Ready {
			continue
		}
		if _, console := s.Service.(interface{ ConsoleDisplay() }); console {
			if fallback == nil {
				fallback, fallbackName = g, s.Name
			}
			continue
		}
		return g, s.Name, nil
	}
	if fallback != nil {
		return fallback, fallbackName, nil
	}
	return nil, "", errors.New("no display (virtio-gpu or framebuffer console)")
}

// settleDisplays waits (up to max) while the only ready display is the
// framebuffer console and devices are still starting: at boot, init starts
// the desktop before the PCI scan has published Parallels' virtio-gpu,
// which follows the VM window's size where GOP's framebuffer is 1024x768.
func settleDisplays(ctx context.Context, env Env, max time.Duration) {
	if env.Dev == nil {
		return
	}
	for end := time.Now().Add(max); time.Now().Before(end); {
		settling, real, pending := false, false, false
		for _, s := range env.Dev.List() {
			if p, ok := s.Service.(gpu.Pending); ok && p.DisplayPending() {
				pending = true
			}
			if _, ok := s.Service.(gpu.Display); ok && s.State == dev.Ready {
				if _, vsync := s.Service.(gpu.Vsync); vsync {
					return // one that controls scanout: the best there is
				}
				if _, console := s.Service.(interface{ ConsoleDisplay() }); !console {
					real = true
				}
			}
			if s.State == dev.Starting || s.State == dev.Waiting {
				settling = true
			}
		}
		// A real display is enough unless a better one is on its way
		// (dcp0's IOMFB at boot, about 0.6 s).
		if real && !pending || !settling && !pending {
			return
		}
		t := time.NewTimer(50 * time.Millisecond)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return
		}
	}
}

type desktop struct {
	env     Env
	parent  *proc.Proc
	m       *wm.Manager
	style   atomic.Pointer[deskStyle] // swapped whole when the display's scale changes
	sheet   *style.Sheet              // the style sheet the styles come from
	assets  deskAssets                // its wallpaper and terminal font, from godeep.db
	kb      atomic.Pointer[keybind.Profile]
	kbTok   settings.ChangeToken
	house   *housekeeper                 // notifications, night color, second monitor (deskhouse.go)
	wifi    *wifiKeeper                  // the radios (radios.go)
	styling sync.Mutex                   // one restyle at a time
	disp    atomic.Pointer[displaysPref] // as last read
	panel   gpu.Display                  // the built-in screen
	input   lastInput                    // when the person last did something (energy.go)
	layouts atomic.Int32                 // how many keyboard layouts there are to switch between

	menuTitle string // the open menu's; the main loop's

	ctx context.Context // the desktop's: windows opened for commands live as long as it

	mu    sync.Mutex
	terms map[*wm.Window]*terminal
	n     int // terminals opened so far (names)
}

// deskStyle is the desktop's look at one scale, from its style sheet: the
// compositor's theme, the terminals' font, padding and colors.
type deskStyle struct {
	scale int
	text  int // percent the text is larger
	theme wm.Theme
	mono  *font.Face
	pad   int

	fg, bg, cursor [3]uint8
	selFG, selBG   [3]uint8 // selected text
	head, stripe   [3]uint8 // a table's header row and every other row
	headFG, rule   [3]uint8 // its header's text and the line under it
	ansi           [16][3]uint8
}

// scaleFor is the UI scale for a screen. godeep's screens are Retina
// (Parallels in Retina mode on this Mac, the Mac's own panel): 2 device
// pixels per point, so anything wider than a plain 1024-1600 px window is
// drawn at 2x, as macOS would, whether full screen (3456 px: the 16"
// MacBook Pro's 1728 points) or a window (2284 px: 1142 points); a step up
// per further 1728 px.
func scaleFor(size image.Point) int { return max(1, (size.X+1727)/1728) }

// sizing is the scale and text size the person chose, over what suits the
// display.
func (dk *desktop) sizing(d gpu.Display, size image.Point) (scale, text int) {
	p := *dk.disp.Load()
	if scale = p.Scale; scale < 1 {
		scale = displayScale(d, size)
	}
	if text = p.Text; text < 1 {
		text = 100
	}
	return scale, text
}

// textScale is for Gio apps, every frame.
func (dk *desktop) textScale() float32 { return float32(dk.style.Load().text) / 100 }

func displayScale(d gpu.Display, size image.Point) int {
	if sc, ok := d.(gpu.Scaler); ok {
		return max(1, sc.Scale())
	}
	return scaleFor(size)
}

func newStyle(sheet *style.Sheet, as deskAssets, scale, text int) (*deskStyle, error) {
	theme, _, err := wm.FromSheet(sheet, scale)
	if err != nil {
		return nil, err
	}
	theme.WallpaperImage = as.pic
	// One face everywhere: the bar, the menus and the terminals are in the
	// style's font, or in godeep's own.
	theme.BarFont, theme.BarFontBold = as.mono, as.bold
	if len(as.mono) == 0 {
		theme.BarFont, theme.BarFontBold = font.DefaultTTF()
	} else {
		if f, err := terminalFont(as, theme.Font.Size); err == nil {
			theme.Font = f
		}
		if f, err := terminalFont(as, theme.Big.Size); err == nil {
			theme.Big = f
		}
	}
	size, pad := 15.0, 10.0
	if l, ok := sheet.Length("terminal", "font-size"); ok && l >= 4 {
		size = l
	}
	if l, ok := sheet.Length("terminal", "padding"); ok {
		pad = l
	}
	mono, err := terminalFont(as, size*float64(scale*text)/100)
	if err != nil {
		return nil, err
	}
	st := &deskStyle{scale: scale, text: text, theme: theme, mono: mono, pad: int(pad*float64(scale) + 0.5),
		fg: termFG, bg: termBG, cursor: termCursor, ansi: termANSI}
	rgb := func(prop string, dst *[3]uint8) {
		if c, ok := sheet.Color("terminal", prop); ok {
			*dst = [3]uint8{c.R, c.G, c.B}
		}
	}
	rgb("color", &st.fg)
	rgb("background", &st.bg)
	rgb("cursor-color", &st.cursor)
	for i := range st.ansi {
		rgb("color-"+strconv.Itoa(i), &st.ansi[i])
	}
	// Tables and the selection, in the house look's colors.
	nc := func(c [3]uint8) color.NRGBA { return color.NRGBA{R: c[0], G: c[1], B: c[2], A: 0xff} }
	b3 := func(c color.NRGBA) [3]uint8 { return [3]uint8{c.R, c.G, c.B} }
	look := style.LookOf(nc(st.bg), nc(st.fg), color.NRGBA(theme.BarAccent))
	st.head, st.headFG, st.rule = b3(look.Edge), b3(look.Accent), b3(look.Control)
	st.stripe = b3(style.Lift(look.Page, 6))
	st.selFG, st.selBG = b3(look.OnAccent), b3(look.Accent)
	rgb("selection-color", &st.selFG)
	rgb("selection-background", &st.selBG)
	return st, nil
}

// restyle follows the display and the person's choice (displays text, scale):
// when its new size calls for another scale
// (Parallels reports GOP's 1024x768 first, then the window's Retina size),
// the compositor gets the theme at that scale and every terminal re-lays
// itself out with the new font.
func (dk *desktop) restyle(ctx context.Context, d gpu.Display, size image.Point) {
	dk.styling.Lock()
	defer dk.styling.Unlock()
	sc, text := dk.sizing(d, size)
	old := dk.style.Load()
	if sc == old.scale && text == old.text {
		return
	}
	st, err := newStyle(dk.sheet, dk.assets, sc, text)
	if err != nil {
		return
	}
	dk.style.Store(st)
	_ = dk.m.SetTheme(ctx, st.theme)
	for _, t := range dk.list() {
		t.screen.Invalidate() // wakes its renderer, which sees the new style
	}
}

func (dk *desktop) list() []*terminal {
	dk.mu.Lock()
	defer dk.mu.Unlock()
	out := make([]*terminal, 0, len(dk.terms))
	for _, t := range dk.terms {
		out = append(out, t)
	}
	return out
}

func (dk *desktop) isTermWindow(w *wm.Window) bool {
	if w == nil {
		return false
	}
	dk.mu.Lock()
	_, ok := dk.terms[w]
	dk.mu.Unlock()
	return ok
}

type terminal struct {
	p      *proc.Proc
	sh     *proc.Proc
	in     chan byte
	win    *wm.Window
	screen *vt.Term

	selMu   sync.Mutex
	selText string
}

func (t *terminal) setSel(s string) {
	t.selMu.Lock()
	t.selText = s
	t.selMu.Unlock()
}

func (t *terminal) getSel() string {
	t.selMu.Lock()
	s := t.selText
	t.selMu.Unlock()
	return s
}

const desktopUsage = "usage: desktop [-n N] [-t SECONDS] [-a 1] [-s STYLE] [-g 1]"

// desktopCmd is the desktop. It starts empty (the bar on the wallpaper):
// nothing is loaded ahead of time, and every terminal and app opens when
// asked (Super+Return, the menu). -n N opens N terminals, -a 1 the
// workspace apps (deskApps), -g 1 the Gio demo (Esc closes it).
func desktopCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	n, secs, apps, styleName, gioDemo := 0, 0.0, false, "", false
	for i := 0; i < len(args); i++ {
		if i+1 >= len(args) {
			return errors.New(desktopUsage)
		}
		var err error
		switch args[i] {
		case "-n":
			n, err = strconv.Atoi(args[i+1])
			if err != nil || n < 0 || n > 8 {
				return fmt.Errorf("bad -n %q (0-8)", args[i+1])
			}
		case "-t":
			secs, err = strconv.ParseFloat(args[i+1], 64)
			if err != nil || secs <= 0 {
				return fmt.Errorf("bad -t %q", args[i+1])
			}
		case "-a":
			apps = args[i+1] != "0"
		case "-s":
			styleName = args[i+1]
		case "-g":
			gioDemo = args[i+1] != "0"
		default:
			return errors.New(desktopUsage)
		}
		i++
	}
	settleDisplays(ctx, env, 3*time.Second)
	_, _ = waitGodeepData(ctx, env, 3*time.Second)
	sheet, assets, err := desktopStyle(ctx, env, styleName)
	if err != nil {
		return err
	}
	d, name, err := findDisplay(env)
	if err != nil {
		return err
	}
	var keys <-chan byte
	if env.TTY != nil {
		raw, release, err := env.TTY.Raw()
		if err != nil {
			return err
		}
		defer release()
		keys = raw
	}
	if secs > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(secs*float64(time.Second)))
		defer cancel()
	}
	if env.Out != nil || env.TTY == nil {
		fmt.Fprintf(env.out(), "desktop: on %s %dx%d\n", name, d.Size().X, d.Size().Y)
	}
	var started func(*desktop)
	if apps || gioDemo {
		started = func(dk *desktop) {
			terms := n
			if apps {
				for _, a := range deskApps {
					dk.openApp(ctx, a.ws, a.cmd)
				}
				terms += len(deskApps)
			}
			if gioDemo {
				// After the boot's terminals have their windows, so the demo
				// opens last: on top, with the keyboard (Esc closes it).
				dk.openGioAfter(ctx, terms, 5*time.Second)
			}
		}
	}
	return runDesktop(ctx, env, p, d, sheet, assets, keys, n, started)
}

// desktopAction is a command dispatched from the compositor key/bar handler
// to runDesktop's main loop.
type desktopAction struct {
	kind string
	arg  int
	flag bool
	name string
}

var omarchyCheatSheet = []string{
	"macOS Shortcuts (preserved):",
	"  Cmd+N / Cmd+Return      New terminal",
	"  Cmd+D                   Gio demo app (apps are Gio)",
	"  Cmd+,                   Settings",
	"  Ctrl+Space              Next keyboard layout, when there are several",
	"  Cmd+W / Opt+Cmd+W       Close window / Close all",
	"  Cmd+Q                   Quit / Power dialog (shut down, restart, console)",
	"  Shift+Cmd+Q             Quit desktop immediately (to console)",
	"  Opt+Cmd+Esc             Force quit desktop UI (to console)",
	"  Ctrl+Opt+Cmd+Q          Shut down godeep immediately",
	"  Cmd+` / Cmd+Tab         Cycle windows (Shift: reverse)",
	"  Cmd+M / Shift+Cmd+M     Minimize / Restore all",
	"  Cmd+H / Opt+Cmd+H       Hide / Hide others",
	"  Cmd+C / Cmd+V           Copy / Paste host clipboard",
	"  Ctrl+Cmd+Arrows/C/F     macOS tile left/right/top/center",
	"",
	"  Shift+Cmd+3             Screenshot of the whole screen",
	"  Shift+Cmd+4             Screenshot of a part (Space: a window)",
	"  Shift+Cmd+5             Screenshot menu",
	"  Opt+Cmd+= / Opt+Cmd+-   Zoom the screen in / out",
	"  Cmd+F5                  Narrator (Ctrl silences it)",
	"  Cmd+E                   Files: Return renames, Cmd+O opens, Space looks,",
	"                          Cmd+Delete trashes, Shift+Cmd+N new folder",
	"",
	"Function row (Fn held: the F-key, and arrows are home/end/page):",
	"  F1 / F2                 Brightness down / up",
	"  F3 / Ctrl+Up            Mission Control: every window, live",
	"  F4 / Cmd+Space          Search apps and files, or do a sum",
	"  F5                      Microphone settings",
	"  F6                      Quiet",
	"  F7 / F8 / F9            Previous / play-pause / next",
	"  F10 / F11 / F12         Mute / volume down / up",
	"",
	"GoDeep Shortcuts (added):",
	"  Super+1..0              Switch workspace 1..10",
	"  Super+Ctrl+1..0         Move window to workspace (+follow; also",
	"                          Super+Shift+1 2 6 7 8 9 0)",
	"  Super+Shift+Alt+1..0    Move window to workspace (no follow)",
	"  Super+Arrows            Move focus left/right/up/down",
	"  Super+Shift+Arrows      Swap window left/right/up/down",
	"  Super+T / Super+O       Toggle floating / Sticky pop-out",
	"  Super+J                 Flip the next dwindle split",
	"  Super+Shift+J           Master-and-stack on this workspace",
	"  Super+G                 Toggle gaps",
	"  Super+F / Super+Alt+F   Fullscreen / Workspace max",
	"  Super+= / Super+-       Grow / Shrink the focused split",
	"  Super+` / Super alone   System Panel with menu",
	"  Super+A                 Claude (AI chat in a terminal)",
	"  Super+Shift+A           Grok",
	"  Super+Alt+A             Antigravity (Gemini)",
	"  Super+K                 This cheat sheet",
	"  Esc                     Close overlay",
}

func systemPanelLines(env Env, tray *trayState) []string {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	procs := 0
	if env.Table != nil {
		procs = len(env.Table.List())
	}
	up := time.Duration(0)
	if !env.Boot.IsZero() {
		up = time.Since(env.Boot).Round(time.Second)
	}
	lines := []string{
		fmt.Sprintf("System\tGo %s · up %s · %d procs · %d goroutines", runtime.Version(), up, procs, runtime.NumGoroutine()),
		fmt.Sprintf("Memory\theap %d MB · sys %d MB · OS %s/%s", ms.HeapAlloc>>20, ms.Sys>>20, runtime.GOOS, runtime.GOARCH),
	}
	if tray != nil {
		st := tray.get()
		if len(st.Pills) > 0 {
			var parts []string
			for _, p := range st.Pills {
				if p.Label != "" {
					parts = append(parts, p.Label)
				}
			}
			if len(parts) > 0 {
				lines = append(lines, "Status\t"+strings.Join(parts, " · "))
			}
		}
	}
	if env.Tailscale != nil {
		if v4, _, ok := env.Tailscale.IPs(); ok && v4.IsValid() {
			lines = append(lines, "Tailscale\tconnected ("+v4.String()+")")
		} else {
			lines = append(lines, "Tailscale\toffline (run: tailscale up)")
		}
	}
	lines = append(lines,
		"",
		"Apps (click one):",
	)
	for _, a := range menuApps {
		lines = append(lines, a.line())
	}
	lines = append(lines,
		"",
		"AI:",
		"  Super+A\tAI: Claude",
		"  Super+Shift+A\tAI: Grok",
		"  Super+Alt+A\tAI: Antigravity",
		"",
		"  Super+K\tShow full keybindings cheat sheet",
		"",
		"  Shift+Cmd+Q / Opt+Cmd+Esc\tQuit Desktop (console)",
		"  Cmd+Q -> R\tRestart...",
		"  Ctrl+Opt+Cmd+Q\tShut Down...",
		"",
		"Press Esc or click outside to close.",
	)
	return lines
}

// runDesktop runs the desktop on d with keys as the keyboard and n
// terminals to start with, until Super+Q or ctx ends. started (tests) gets
// the desktop once its compositor runs.
func runDesktop(ctx context.Context, env Env, p *proc.Proc, d gpu.Display, sheet *style.Sheet, assets deskAssets, keys <-chan byte, n int, started func(*desktop)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if env.Splash != nil {
		// The desktop has the screen now. On the Mac's DCP it isn't the
		// console's framebuffer, so nothing else would stop the boot screen.
		env.Splash.DropSplash()
	}
	disp := defDisplays
	if store, err := godeepDB(ctx, env); err == nil {
		disp = deskPref(ctx, store, "displays", defDisplays)
	}
	dk := &desktop{env: env, parent: p, sheet: sheet, assets: assets, terms: map[*wm.Window]*terminal{}, ctx: ctx, panel: d}
	dk.disp.Store(&disp)
	scale, text := dk.sizing(d, d.Size())
	st, err := newStyle(sheet, assets, scale, text)
	if err != nil {
		return err
	}
	theme := st.theme
	session.bind(p, env)
	dk.style.Store(st)
	dk.refreshKeybindings(ctx)
	actions := make(chan desktopAction, 32)
	tray := &trayState{icons: wm.HasNerdIcons(theme.BarFont)}
	dk.house = newHousekeeper(dk, tray)
	dk.wifi = newWifiKeeper(dk)
	// quitting: the quit screen (Cmd+Q) is up and takes every key.
	var quitting atomic.Bool
	// infoUp: the menu or the cheat sheet is up; the first key that isn't
	// a shortcut closes it and goes on to the terminal (you started typing).
	var infoUp atomic.Bool
	// superTap: Command went down alone and nothing else has been pressed
	// since; releasing it then opens the menu (a tap of Super, as in
	// Omarchy). Only the wm's input goroutine touches it.
	superTap := false
	act := func(kind string, arg int, flag bool) {
		select {
		case actions <- desktopAction{kind: kind, arg: arg, flag: flag}:
		default:
		}
	}
	dk.m = wm.NewWith(d, wm.Options{Theme: theme,
		Now: func() time.Time { return deskNow(env) },
		ToastClick: func(id int64, open bool) {
			select {
			case dk.house.clicks <- toastClick{id, open}:
			default:
			}
		},
		Keys: func(e input.Event) bool {
			if quitting.Load() {
				if e.Kind == input.KeyDown {
					if kind := quitKey(e); kind != "" {
						act(kind, 0, false)
					}
				}
				return true
			}
			if input.IsModifier(e.Code) {
				gui := e.Code == input.ModifierUsage+3 || e.Code == input.ModifierUsage+7
				switch {
				case e.Kind == input.KeyDown && gui && e.Mods&^(input.ModLGUI|input.ModRGUI) == 0:
					superTap = true
				case e.Kind == input.KeyDown:
					superTap = false
				case e.Kind == input.KeyUp && gui && superTap && e.Mods&(input.ModLGUI|input.ModRGUI) == 0:
					superTap = false
					act("menu", 0, false)
				}
				if e.Kind == input.KeyDown && e.Code&3 == 0 { // Ctrl silences the narrator
					dk.house.voice.silence()
				}
				return false // apps see what is held (Cmd+click)
			}
			if e.Kind == input.KeyDown {
				superTap = false
			}
			// MacBook function row. The SPI keyboard is taken in wmInput,
			// which calls the same actions. This copy is for a key that
			// was handed straight to the compositor. Fn held leaves F1–F12.
			if e.Kind == input.KeyDown {
				if action, ok := input.MacFunction(e.Code, e.Fn, e.Mods); ok {
					if kind, arg, ok := macFnKind(action); ok {
						act(kind, arg, false)
						return true
					}
				}
			}
			if take, pass := dk.featureKey(e, act); take {
				return !pass
			}
			// Escape without modifiers dismisses an open overlay if one is shown.
			if e.Code == 0x29 && e.Mods == 0 {
				if e.Kind == input.KeyDown {
					act("esc", 0, false)
				}
				return false
			}
			if e.Mods&(input.ModLGUI|input.ModRGUI) == 0 {
				if e.Kind == input.KeyDown && infoUp.Load() {
					act("esc", 0, false) // typing closes the menu / cheat sheet
				}
				// Ctrl+Shift+C / Ctrl+Shift+V copy/paste in terminal windows.
				ctrl := e.Mods&(input.ModLCtrl|input.ModRCtrl) != 0
				shift := e.Mods&(input.ModLShift|input.ModRShift) != 0
				if ctrl && shift && dk.isTermWindow(dk.m.FocusedNow()) {
					switch e.Code {
					case 0x06: // C
						if e.Kind == input.KeyDown {
							act("copy", 0, false)
						}
						return true
					case 0x19: // V
						if e.Kind == input.KeyDown {
							act("paste", 0, false)
						}
						return true
					}
				}
				return false
			}
			// Apply active keybinding profile from godeep.db (keybind app) before
			// falling back to GoDeep's built-in defaults.
			if prof := dk.kb.Load(); prof != nil {
				wctx := dk.windowContext(dk.m.FocusedNow())
				if m, ok := prof.Lookup(e, wctx); ok {
					if m.HasSend {
						// Let non-terminal GUI apps (GoFar, Doc, etc.) receive the shortcut directly.
						return wctx.IsTerminal
					}
					if e.Kind == input.KeyDown {
						dispatchKeybindAction(act, m.Action)
					}
					return true
				}
			}
			// Let Gio/GUI apps handle Cmd+A/C/V/X/Z themselves when a terminal isn't focused.
			// (Super+Shift+A stays the desktop's: Grok.)
			if e.Mods&(input.ModLCtrl|input.ModRCtrl|input.ModLAlt|input.ModRAlt) == 0 && !dk.isTermWindow(dk.m.FocusedNow()) {
				switch e.Code {
				case 0x04: // A
					if e.Mods&(input.ModLShift|input.ModRShift) == 0 {
						return false
					}
				case 0x06, 0x19, 0x1b, 0x1d: // C, V, X, Z
					return false
				}
			}
			if e.Kind == input.KeyDown {
				shift := e.Mods&(input.ModLShift|input.ModRShift) != 0
				alt := e.Mods&(input.ModLAlt|input.ModRAlt) != 0
				ctrl := e.Mods&(input.ModLCtrl|input.ModRCtrl) != 0
				switch e.Code {
				// --- macOS shortcuts (all preserved) ---
				case 0x28, 0x11: // Cmd+Return, Cmd+N: new window
					act("new", 0, false)
				case 0x1a: // Cmd+W: close focused; Option+Cmd+W: close all
					if alt {
						act("close_all", 0, false)
					} else {
						act("close", 0, false)
					}
				case 0x14: // Cmd+Q: quit dialog; Shift+Cmd+Q: quit UI; Ctrl+Opt+Cmd+Q: shut down
					if ctrl && alt {
						act("halt", 0, false)
					} else if shift {
						act("quit", 0, false)
					} else {
						act("quit_ask", 0, false)
					}
				case 0x35: // Super+`: open System Panel with Menu
					act("menu", 0, false)
				case 0x2b: // Super+Tab: cycle windows (Shift reverses)
					if shift {
						act("cycle", -1, false)
					} else {
						act("cycle", 1, false)
					}
				case 0x10: // Cmd+M: minimize; Shift+Cmd+M: restore all
					if shift {
						act("restore_all", 0, false)
					} else {
						act("minimize", 0, false)
					}
				case 0x0b: // Cmd+H: hide focused; Option+Cmd+H: hide others
					if alt {
						act("hide_others", 0, false)
					} else {
						act("minimize", 0, false)
					}
				case 0x09: // Ctrl+Cmd+F / Cmd+F: fullscreen; Super+Alt+F: workspace max
					if alt {
						act("fullscreen", 1, false)
					} else if ctrl {
						act("tile_top", 0, false)
					} else {
						act("fullscreen", 2, false)
					}
				case 0x50: // Left: Ctrl+Cmd+Left (macOS tile), Super+Shift+Left (swap), Super+Left (focus)
					if ctrl {
						act("tile_left", 0, false)
					} else if shift {
						act("swap_dir", -1, false)
					} else {
						act("focus_dir", -1, false)
					}
				case 0x4f: // Right: Ctrl+Cmd+Right (macOS tile), Super+Shift+Right (swap), Super+Right (focus)
					if ctrl {
						act("tile_right", 0, false)
					} else if shift {
						act("swap_dir", 1, false)
					} else {
						act("focus_dir", 1, false)
					}
				case 0x52: // Up: Ctrl+Cmd+Up (macOS tile top), Super+Shift+Up (swap), Super+Up (focus)
					if ctrl {
						act("tile_top", 0, false)
					} else if shift {
						act("swap_dir_y", -1, false)
					} else {
						act("focus_dir_y", -1, false)
					}
				case 0x51: // Down: Ctrl+Cmd+Down (macOS restore), Super+Shift+Down (swap), Super+Down (focus)
					if ctrl {
						act("tile_restore", 0, false)
					} else if shift {
						act("swap_dir_y", 1, false)
					} else {
						act("focus_dir_y", 1, false)
					}
				case 0x06: // Ctrl+Cmd+C: center window; Cmd+C: copy focused terminal to Mac clipboard
					if ctrl {
						act("tile_center", 0, false)
					} else {
						act("copy", 0, false)
					}
				case 0x19: // Cmd+V: paste Mac clipboard into focused terminal
					act("paste", 0, false)

				// --- Omarchy shortcuts (non-conflicting) ---
				case 0x1e, 0x1f, 0x20, 0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27: // Super+1..9, 0
					ws := int(e.Code-0x1e) + 1
					if shift || ctrl {
						act("move_ws", ws, !alt)
					} else {
						act("ws", ws, false)
					}
				case 0x07: // Cmd+D: the Gio demo app (apps are Gio: pkg/gioapp)
					act("gio", 0, false)
				case 0x17: // Super+T: toggle floating
					act("float", 0, false)
				case 0x0d: // Super+J: flip the next dwindle split; Super+Shift+J: master-and-stack
					if shift {
						act("layout", 0, false)
					} else {
						act("split", 0, false)
					}
				case 0x12: // Super+O: toggle sticky pop-out
					act("sticky", 0, false)
				case 0x2e: // Super+=: grow master split
					act("ratio", 1, false)
				case 0x2d: // Super+-: shrink master split
					act("ratio", -1, false)
				case 0x0a: // Super+G: toggle gaps
					act("gaps", 0, false)
				case 0x0e: // Super+K: toggle keybindings cheat sheet
					act("help", 0, false)
				case 0x04: // Super+A: Claude; Super+Shift+A: Grok; Super+Alt+A: Antigravity (Omarchy's AI keys)
					act("ai", aiHotkeyArg(alt, shift), false)
				case 0x2c: // Cmd+Space: search (Spotlight); Super+Alt+Space: the menu
					if alt {
						act("menu", 0, false)
					} else {
						act("search", 0, false)
					}
				case 0x08: // Super+E: Files (Windows's Explorer key)
					act("files", 0, false)
				case 0x29: // Opt+Cmd+Esc: force quit UI; Super+Escape: toggle Mavgo menu
					if alt {
						act("quit", 0, false)
					} else {
						act("menu", 0, false)
					}
				}
			}
			return true // Cmd/Super combinations are the desktop's
		},
		Desktop:  func(image.Point) { act("new", 0, false) },
		BarMenu:  func() { act("menu", 0, false) },
		BarPower: func() { act("quit_ask", 0, false) },
		BarPill: func(id string) {
			select {
			case actions <- desktopAction{kind: "pill", name: id}:
			default:
			}
		},
		Status:       func() wm.BarStatus { return tray.get() },
		OverlayClick: func(line int) { act("overlay_click", line, false) },
	})
	ran := make(chan error, 1)
	if !p.Go(func(context.Context) { ran <- dk.m.Run(ctx) }) {
		return proc.ErrKilled
	}
	watchBarDoc(ctx, env, p, dk.m)
	session.setWindows(func(ctx context.Context, title string, w, h int) (gpu.Surface, error) {
		screen := dk.m.Size()
		r := yuv.Fit(image.Pt(w, h), image.Rect(0, 0, min(w, screen.X*3/4), min(h, screen.Y*3/4)))
		win, err := dk.m.NewWindow(ctx, title, max(r.Dx(), 200), max(r.Dy(), 120))
		if err != nil {
			return nil, err
		}
		return win, nil
	})
	defer session.setWindows(nil)
	// Refresh the bar once a second: the clock, and the tray sample.
	p.Go(func(pctx context.Context) {
		tk := time.NewTicker(time.Second)
		defer tk.Stop()
		sample := func() {
			dk.refreshKeybindings(pctx)
			tray.ensureBTStore(pctx, env)
			tray.sample(env)
			_ = dk.m.RedrawBar(pctx)
			act("tray", 0, false)
		}
		sample()
		for {
			select {
			case <-tk.C:
				sample()
			case <-pctx.Done():
				return
			}
		}
	})
	if r, ok := d.(gpu.Resizer); ok { // the display follows Parallels' window
		resized := r.Watch(ctx)
		p.Go(func(context.Context) {
			for {
				select {
				case sz := <-resized:
					dk.restyle(ctx, d, sz)
				case <-ctx.Done():
					return
				}
			}
		})
		dk.restyle(ctx, d, d.Size()) // a change before the watch began
	}
	if env.Dev != nil {
		p.Go(func(context.Context) {
			wmInput(ctx, env.Dev, dk.m, p, dk.touched, func(action string) {
				if kind, arg, ok := macFnKind(action); ok {
					act(kind, arg, false)
				}
			})
		})
	}
	if keys != nil {
		p.Go(func(context.Context) { dk.route(ctx, keys) })
	}
	p.Go(func(context.Context) { dk.serveLook(ctx) })
	dk.startHouse(ctx)
	for range n {
		dk.open(ctx)
	}
	if started != nil {
		started(dk)
	}
	overlayKind := ""
	for {
		select {
		case a := <-actions:
			switch a.kind {
			case "new":
				dk.open(ctx)
			case "gio":
				dk.openGio(ctx)
			case "ai":
				quitting.Store(false)
				if overlayKind != "" {
					overlayKind = ""
					_ = dk.clearOverlay(ctx)
				}
				if all := ai.AllProviders(); a.arg >= 0 && a.arg < len(all) {
					dk.openApp(ctx, 0, string(all[a.arg]))
				}
			case "close":
				if t := dk.focused(ctx); t != nil {
					t.sh.Kill()
				} else if w := dk.m.Focused(ctx); w != nil {
					w.AskClose()
				}
			case "close_all":
				dk.mu.Lock()
				all := make([]*terminal, 0, len(dk.terms))
				for _, t := range dk.terms {
					all = append(all, t)
				}
				dk.mu.Unlock()
				for _, t := range all {
					t.sh.Kill()
				}
			case "quit_ask":
				overlayKind = "quit"
				quitting.Store(true)
				_ = dk.menu(ctx, "Quit", quitLines(dk.env), everyLine)
			case "quit":
				return nil
			case "halt", "reboot":
				if !dk.canPower() { // Return on the console-only quit screen
					return nil
				}
				if err := dk.power(ctx, a.kind); err != nil {
					_ = dk.overlay(ctx, "Quit", append(quitLines(dk.env), "", "  "+err.Error()))
				}
			case "cycle":
				_ = dk.m.CycleFocus(ctx, a.arg)
			case "minimize":
				_ = dk.m.Minimize(ctx, dk.m.Focused(ctx))
			case "hide_others":
				_ = dk.m.HideOthers(ctx, dk.m.Focused(ctx))
			case "restore_all":
				_ = dk.m.RestoreAll(ctx)
			case "tile_left":
				_ = dk.m.Tile(ctx, dk.m.Focused(ctx), wm.TileLeft)
			case "tile_right":
				_ = dk.m.Tile(ctx, dk.m.Focused(ctx), wm.TileRight)
			case "tile_center":
				_ = dk.m.Tile(ctx, dk.m.Focused(ctx), wm.TileCenter)
			case "tile_top":
				_ = dk.m.Tile(ctx, dk.m.Focused(ctx), wm.TileTop)
			case "tile_restore":
				_ = dk.m.Tile(ctx, dk.m.Focused(ctx), wm.TileRestore)
			case "ws":
				_ = dk.m.SwitchWorkspace(ctx, a.arg)
			case "move_ws":
				_ = dk.m.MoveToWorkspace(ctx, dk.m.Focused(ctx), a.arg, a.flag)
			case "focus_dir":
				_ = dk.m.FocusDir(ctx, a.arg, 0)
			case "focus_dir_y":
				_ = dk.m.FocusDir(ctx, 0, a.arg)
			case "swap_dir":
				_ = dk.m.SwapDir(ctx, a.arg, 0)
			case "swap_dir_y":
				_ = dk.m.SwapDir(ctx, 0, a.arg)
			case "float":
				_ = dk.m.ToggleFloating(ctx, dk.m.Focused(ctx))
			case "sticky":
				_ = dk.m.ToggleSticky(ctx, dk.m.Focused(ctx))
			case "split":
				_ = dk.m.ToggleSplit(ctx)
			case "layout":
				_ = dk.m.ToggleLayout(ctx)
			case "fullscreen":
				_ = dk.m.ToggleFullscreen(ctx, dk.m.Focused(ctx), a.arg)
			case "ratio":
				_ = dk.m.AdjustSplit(ctx, float64(a.arg)*0.05)
			case "gaps":
				_ = dk.m.ToggleGaps(ctx)
			case "help", "keys":
				quitting.Store(false)
				if overlayKind == "help" {
					overlayKind = ""
					_ = dk.clearOverlay(ctx)
				} else {
					overlayKind = "help"
					_ = dk.overlay(ctx, dk.cheatSheetTitle(), dk.cheatSheetLines())
				}
			case "menu":
				quitting.Store(false)
				if overlayKind == "menu" {
					overlayKind = ""
					_ = dk.clearOverlay(ctx)
				} else {
					overlayKind = "menu"
					_ = dk.menu(ctx, "System Panel (Super+`)", systemPanelLines(dk.env, tray), panelLine)
				}
			case "mission": // Mission Control
				quitting.Store(false)
				overlayKind = ""
				_ = dk.clearOverlay(ctx)
				_ = dk.m.ToggleOverview(ctx)
			case "search":
				quitting.Store(false)
				overlayKind = ""
				_ = dk.clearOverlay(ctx)
				dk.openSearch(ctx)
			case "files":
				dk.openFiles(ctx, "/Volumes/GODEEPDATA")
			case "shot":
				dk.shoot(ctx, shotMenu[a.arg].kind)
			case "shot_menu":
				quitting.Store(false)
				overlayKind = "shot"
				_ = dk.menu(ctx, "Screenshot", shotMenuLines(), everyLine)
			case "zoom":
				dk.zoomKey(ctx, map[int]string{1: "in", -1: "out", 0: "off"}[a.arg])
			case "narrator":
				dk.narratorKey(ctx)
			case "next_layout":
				dk.parent.Go(func(ctx context.Context) {
					k, err := changePref(ctx, dk.env, "keyboard", defKeyboard, (*keyboardPref).next)
					if err == nil {
						dk.house.now()
						dk.house.banner("Keyboard", input.Layouts[k.Layouts[0]].Label)
					}
				})
			case "settings":
				quitting.Store(false)
				overlayKind = ""
				_ = dk.clearOverlay(ctx)
				dk.openSettings("", "")
			case "dictation":
				quitting.Store(false)
				overlayKind = ""
				_ = dk.clearOverlay(ctx)
				dk.openSettings("sound", "")
			case "quiet", "media-toggle", "media", "mute", "volume":
				// The key does the job. The bar shows quiet, the track, and
				// the volume. A click on that pill is what opens the menu.
				if macFnMenu(a.kind) != "" {
					break
				}
				applySessionKey(a.kind, a.arg)
				overlayKind = dk.barAfterSession(ctx, env, tray, overlayKind)
			case "esc":
				quitting.Store(false)
				if overlayKind != "" {
					overlayKind = ""
					_ = dk.clearOverlay(ctx)
				}
			case "pill":
				quitting.Store(false)
				if overlayKind == "pill:"+a.name { // a second click closes it
					overlayKind = ""
					_ = dk.clearOverlay(ctx)
					break
				}
				lines, ok := dk.pillLines(tray, a.name)
				if !ok {
					lines = []string{"no details"}
				}
				overlayKind = "pill:" + a.name
				_ = dk.pillMenu(ctx, tray, a.name, lines)
				if a.name == wm.PillWiFi {
					dk.wifi.look()
				}
				if a.name == pillNotes || a.name == wm.PillClock {
					dk.notesSeen(ctx)
				}
			case "tray":
				id, ok := strings.CutPrefix(overlayKind, "pill:")
				if !ok {
					break
				}
				lines, ok := dk.pillLines(tray, id)
				if !ok {
					overlayKind = ""
					_ = dk.clearOverlay(ctx)
					break
				}
				_ = dk.pillMenu(ctx, tray, id, lines)
			case "overlay_click":
				if a.arg < 0 {
					quitting.Store(false)
					if overlayKind != "" {
						overlayKind = ""
						_ = dk.clearOverlay(ctx)
					}
					break
				}
				switch overlayKind {
				case "quit":
					if dk.canPower() {
						switch a.arg {
						case 0:
							if err := dk.power(ctx, "halt"); err != nil {
								_ = dk.overlay(ctx, "Quit", append(quitLines(dk.env), "", "  "+err.Error()))
							}
						case 1:
							if err := dk.power(ctx, "reboot"); err != nil {
								_ = dk.overlay(ctx, "Quit", append(quitLines(dk.env), "", "  "+err.Error()))
							}
						case 2:
							return nil
						case 3:
							quitting.Store(false)
							overlayKind = ""
							_ = dk.clearOverlay(ctx)
						}
					} else {
						switch a.arg {
						case 0:
							return nil
						case 1:
							quitting.Store(false)
							overlayKind = ""
							_ = dk.clearOverlay(ctx)
						}
					}
				case "menu":
					panel := systemPanelLines(dk.env, tray)
					if a.arg >= 0 && a.arg < len(panel) {
						line := panel[a.arg]
						switch {
						case menuApp(line) != nil:
							overlayKind = ""
							_ = dk.clearOverlay(ctx)
							menuApp(line).open(ctx, dk)
						case strings.Contains(line, "\tAI: "):
							overlayKind = ""
							_ = dk.clearOverlay(ctx)
							_, name, _ := strings.Cut(line, "\tAI: ")
							if p, err := ai.ParseProvider(name); err == nil {
								dk.openApp(ctx, 0, string(p))
							}
						case strings.Contains(line, "keybindings cheat sheet"):
							overlayKind = "help"
							_ = dk.overlay(ctx, dk.cheatSheetTitle(), dk.cheatSheetLines())
						case strings.Contains(line, "Quit Desktop"):
							return nil
						case strings.Contains(line, "Restart...") || strings.Contains(line, "Shut Down..."):
							overlayKind = "quit"
							quitting.Store(true)
							_ = dk.menu(ctx, "Quit", quitLines(dk.env), everyLine)
						}
					}
				default:
					if id, ok := strings.CutPrefix(overlayKind, "pill:"); ok {
						lines, _ := dk.pillLines(tray, id)
						if menu, acts := dk.radioMenu(tray, id); menu != nil {
							if dk.radioClick(menu, acts, a.arg, id == wm.PillBluetooth) {
								overlayKind = ""
								_ = dk.clearOverlay(ctx)
							}
						} else if a.arg >= 0 && a.arg < len(lines) && (dk.noteClick(ctx, lines, a.arg) || dk.trayClick(ctx, id, lines[a.arg])) {
							overlayKind = ""
							_ = dk.clearOverlay(ctx)
						}
					} else if overlayKind == "shot" && a.arg < len(shotMenu) {
						overlayKind = ""
						_ = dk.clearOverlay(ctx)
						if kind := shotMenu[a.arg].kind; kind == "show" {
							dk.openShots(ctx, "")
						} else {
							dk.shoot(ctx, kind)
						}
					}
				}
			case "paste":
				if t := dk.focused(ctx); t != nil {
					p.Go(func(pctx context.Context) {
						data, err := pasteClipboard(pctx, dk.env, "")
						if err != nil {
							return
						}
						for _, b := range data {
							if b == '\n' {
								b = '\r'
							}
							select {
							case t.in <- b:
							case <-t.p.Done():
								return
							case <-pctx.Done():
								return
							}
						}
					})
				}
			case "copy":
				if t := dk.focused(ctx); t != nil {
					p.Go(func(pctx context.Context) {
						text := t.getSel()
						if text == "" {
							text = t.screen.Text()
						}
						if len(text) > 0 {
							_ = copyClipboard(pctx, dk.env, "", []byte(text))
						}
					})
				}
			}
		case <-ctx.Done():
			return nil
		case err := <-ran:
			return err
		}
		infoUp.Store(overlayKind == "help" || overlayKind == "menu" || overlayKind == "shot" || strings.HasPrefix(overlayKind, "pill:"))
	}
}

// quitLines is the quit screen.
func quitLines(env Env) []string {
	if env.NoPower || env.Halt == nil || env.Dev == nil {
		return []string{
			"Return / C\tLeave the desktop for the console",
			"Esc\tStay",
		}
	}
	return []string{
		"Return / S\tShut down",
		"R\tRestart",
		"C / Cmd+Q\tLeave the desktop for the console",
		"Esc\tStay",
	}
}

// quitKey maps a key press on the quit screen to an action ("": none).
func quitKey(e input.Event) string {
	gui := e.Mods&(input.ModLGUI|input.ModRGUI) != 0
	if gui {
		if e.Code == 0x14 { // Cmd+Q again
			return "quit"
		}
		return ""
	}
	switch e.Code {
	case 0x28, 0x58, 0x16: // Return, keypad Enter, S
		return "halt"
	case 0x15: // R
		return "reboot"
	case 0x06: // C
		return "quit"
	case 0x29: // Esc
		return "esc"
	}
	return ""
}

// canPower: the quit screen offers shut down and restart.
func (dk *desktop) canPower() bool {
	return !dk.env.NoPower && dk.env.Halt != nil && dk.env.Dev != nil
}

// power shuts down or restarts from the quit screen.
func (dk *desktop) power(ctx context.Context, kind string) error {
	if kind == "halt" {
		dk.env.Halt()
		return nil
	}
	return reboot(ctx, dk.env, dk.parent, nil)
}

// route sends typed bytes to the focused terminal.
func (dk *desktop) route(ctx context.Context, keys <-chan byte) {
	for {
		var b byte
		select {
		case b = <-keys:
			dk.touched()
		case <-ctx.Done():
			return
		}
		t := dk.focused(ctx)
		if t == nil {
			continue
		}
		select {
		case t.in <- b:
		case <-t.p.Done():
		case <-ctx.Done():
			return
		}
	}
}

func (dk *desktop) focused(ctx context.Context) *terminal {
	w := dk.m.Focused(ctx)
	dk.mu.Lock()
	defer dk.mu.Unlock()
	return dk.terms[w]
}

// barAfterSession redraws the bar after quiet, transport, mute, or volume.
// A pill menu that a click already opened is refreshed. The key does not
// open one, and it leaves the window list and the system panel alone.
func (dk *desktop) barAfterSession(ctx context.Context, env Env, tray *trayState, overlayKind string) string {
	tray.sample(env)
	_ = dk.m.RedrawBar(ctx)
	id, ok := strings.CutPrefix(overlayKind, "pill:")
	if !ok {
		return overlayKind
	}
	switch id {
	case wm.PillVolume, wm.PillMedia, wm.PillQuiet, wm.PillClock:
	default:
		return overlayKind
	}
	lines, ok := dk.pillLines(tray, id)
	if !ok {
		_ = dk.clearOverlay(ctx)
		return ""
	}
	_ = dk.pillMenu(ctx, tray, id, lines)
	return overlayKind
}

// trayClick runs a line of a tray menu. close means the menu should go
// away. A label line does nothing.
func (dk *desktop) trayClick(ctx context.Context, id, line string) (close bool) {
	if name, ok := strings.CutPrefix(trayAction(id, line), "output:"); ok {
		session.setOutput(name)
		return false
	}
	switch trayAction(id, line) {
	case "":
		return false
	case "player-open":
		dk.openApp(ctx, 0, "player")
		return true
	case "vol-up":
		session.apply("volup")
	case "vol-down":
		session.apply("voldown")
	case "sleep":
		dk.sleepNow()
		return true
	case "settings:battery":
		dk.openSettings("battery", "")
		return true
	case "mute":
		session.apply("mute")
	case "media-toggle":
		if !session.snap().HasTrack {
			session.apply("play")
		} else {
			session.apply("toggle")
		}
	case "media-prev":
		session.apply("prev")
	case "media-next":
		session.apply("next")
	case "media-stop":
		session.apply("stop")
	case "quiet":
		session.apply("quiet")
	case "kbd-up":
		_ = stepKbdLight(dk.env, 10)
	case "kbd-down":
		_ = stepKbdLight(dk.env, -10)
	}
	return false
}

// deskApp is an app in the System Panel's Apps (Super+` or the bar's
// menu): what it is called, its shortcut or command, and how it opens.
type deskApp struct {
	key, label string
	open       func(ctx context.Context, dk *desktop)
}

// panelLine reports whether a click on a line of the System Panel does
// something (runDesktop's "overlay_click").
func panelLine(line string) bool {
	if menuApp(line) != nil {
		return true
	}
	for _, s := range []string{"\tAI: ", "keybindings cheat sheet", "Quit Desktop", "Restart...", "Shut Down..."} {
		if strings.Contains(line, s) {
			return true
		}
	}
	return false
}

func (a deskApp) line() string { return "  " + a.key + "\t" + a.label }

// inTerminal opens a terminal that runs cmd.
func inTerminal(cmd string) func(context.Context, *desktop) {
	return func(ctx context.Context, dk *desktop) { dk.openApp(ctx, 0, cmd) }
}

// menuApps are every app godeep has, in the order the menu shows them.
// Gio apps get a window of their own; the others run in a terminal.
var menuApps = []deskApp{
	{"Super+Return", "Terminal: a shell (sh)", func(ctx context.Context, dk *desktop) { dk.open(ctx) }},
	{"Files", "Files: folders, volumes and the trash (Super+E, files)", func(ctx context.Context, dk *desktop) { dk.openFiles(ctx, "/Volumes/GODEEPDATA") }},
	{"Screenshots", "Screenshots: the pictures taken (Shift+Cmd+3, screenshot)", func(ctx context.Context, dk *desktop) { dk.openShots(ctx, "") }},
	{"Doc", "Documents: the latest one, in its own window (doc)", func(ctx context.Context, dk *desktop) { dk.openDoc(ctx) }},
	{"Edit", "Small editor on a scratch file in RAM (edit)", inTerminal("edit /ram/scratch.txt")},
	{"GoFar", "Browser: darianhickman.com, in its own window (gofar)", func(ctx context.Context, dk *desktop) { dk.openGoFar(ctx, gofarHome) }},
	{"Bluetooth", "Bluetooth: devices and fast pairing (bt)", func(ctx context.Context, dk *desktop) { dk.openBT(ctx) }},
	{"Sleep", "Screen and keyboard light off until a key or the trackpad (battery sleep)", func(ctx context.Context, dk *desktop) { dk.sleepNow() }},
	{"Focus", "Site blocker: its lists and timer (focus)", inTerminal("focus status")},
	{"Keybind", "Keybinding profiles: macOS, Omarchy, GoDeep (keybind)", inTerminal("keybind")},
	{"Settings", "Settings: Wi-Fi, Bluetooth, network, ... (Cmd+comma, prefs)", func(ctx context.Context, dk *desktop) { dk.openSettings("", "") }},
	{"Database", "godeep.db: every namespace (settings)", inTerminal("settings")},
	{"Startup", "What starts after the boot (startup)", inTerminal("startup")},
	{"Player", "Music: play, pause, next, volume (player)", inTerminal("player")},
	{"top", "Processes and memory (top)", inTerminal("top")},
	{"lsdev", "Hardware and drivers (lsdev)", inTerminal("lsdev")},
	{"dmesg", "The kernel log (dmesg)", inTerminal("dmesg")},
	{"Super+D", "Gio demo (apps are Gio)", func(ctx context.Context, dk *desktop) { dk.openGio(ctx) }},
	{"Countdown", "Two goroutines counting down (countdown)", inTerminal("countdown 10")},
}

// menuApp is the app on a line of the panel, or nil.
func menuApp(line string) *deskApp {
	for i := range menuApps {
		if menuApps[i].line() == line {
			return &menuApps[i]
		}
	}
	return nil
}

// openGoFar opens a GoFar window on target.
func (dk *desktop) openGoFar(ctx context.Context, target string) {
	err := openGoFarWindow(ctx, dk.env, target, func(_ context.Context, name string, mk func(*material.Theme, func()) GioApp) error {
		return dk.openGioApp(name, mk)
	})
	if err != nil {
		_ = dk.m.SetOverlay(ctx, "GoFar", []string{"", "  " + err.Error()})
	}
}

// openBT opens the Gio Bluetooth devices & pairing window.
func (dk *desktop) openBT(ctx context.Context) {
	err := openBTWindow(ctx, dk.env, dk.parent, func(_ context.Context, name string, mk func(*material.Theme, func()) GioApp) error {
		return dk.openGioApp(name, mk)
	})
	if err != nil {
		_ = dk.m.SetOverlay(ctx, "Bluetooth", []string{"", "  " + err.Error()})
	}
}

// openDoc opens the document changed last (a new one if there is none) in
// a window.
func (dk *desktop) openDoc(ctx context.Context) {
	st, err := godeepDB(ctx, dk.env)
	var d *settings.Doc
	if err == nil {
		d, err = latestDoc(ctx, st)
	}
	if err == nil {
		err = openDocWindow(ctx, st, d, func(_ context.Context, name string, mk func(*material.Theme, func()) GioApp) error {
			return dk.openGioApp(name, mk)
		})
	}
	if err != nil {
		_ = dk.m.SetOverlay(ctx, "Doc", []string{"", "  " + err.Error()})
	}
}

// open starts a terminal process.
func (dk *desktop) open(ctx context.Context) { dk.openApp(ctx, 0, "") }

// deskApps are what `desktop -a 1` starts on the workspaces: each a
// terminal that has run the command (and is a shell again once it ends: q
// or ^C leaves top). The desktop doesn't start them by itself.
var deskApps = []struct {
	ws  int
	cmd string
}{
	{2, "top"},   // what is running
	{3, "lsdev"}, // the devices and their drivers
	{4, "dmesg"}, // the kernel log
}

// openApp opens a terminal on workspace ws (0: the current one) whose
// shell first runs cmd ("": none).
func (dk *desktop) openApp(ctx context.Context, ws int, cmd string) {
	dk.mu.Lock()
	dk.n++
	name := fmt.Sprintf("term%d", dk.n)
	dk.mu.Unlock()
	dk.env.Table.Spawn(ctx, dk.parent.PID, proc.Spec{Name: name, Main: func(ctx context.Context, p *proc.Proc) error {
		return dk.terminal(ctx, p, name, ws, cmd)
	}})
}

// terminal is a terminal process: its window, screen, tty and shell.
func (dk *desktop) terminal(ctx context.Context, p *proc.Proc, name string, ws int, cmd string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // closes the window
	sz := dk.m.Size()
	st := dk.style.Load()
	pad, th := st.pad, st.theme
	cw, ch := st.mono.Advance, st.mono.Height
	availW := sz.X - 2*th.GapsOut - 2*th.BorderW
	availH := sz.Y - th.TopBarH - 2*th.GapsOut - 2*th.BorderW - th.TitleH
	cols := max(20, (availW-2*pad)/cw)
	rows := max(5, (availH-2*pad)/ch)
	w, h := max(1, availW), max(1, availH)
	title := name + " · sh"
	if cmd != "" {
		title = name + " · " + cmd
	}
	win, err := dk.m.NewWindowOn(ctx, title, w, h, ws)
	if err != nil {
		return err
	}
	screen := vt.New(cols, rows)
	t := &terminal{p: p, in: make(chan byte, 1024), win: win, screen: screen}
	tt := tty.NewFor(p, t.in, screen, true)
	tt.SetSize(cols, rows)
	env := dk.env
	env.TTY, env.Out, env.In = tt, nil, nil
	env.OpenGio = func(_ context.Context, name string, mk func(th *material.Theme, close func()) GioApp) error {
		return dk.openGioApp(name, mk)
	}
	t.sh = dk.env.Table.Spawn(ctx, p.PID, proc.Spec{Name: "sh", Stdout: tt, Main: Main(env)})
	if cmd != "" { // typed at its first prompt, as if by hand
		p.Go(func(ctx context.Context) {
			for !strings.Contains(screen.Text(), strings.TrimSpace(prompt)) { // Text trims trailing blanks
				select {
				case <-time.After(10 * time.Millisecond):
				case <-ctx.Done():
					return
				}
			}
			for _, b := range []byte(cmd + "\r") {
				select {
				case t.in <- b:
				case <-ctx.Done():
					return
				}
			}
		})
	}
	dk.mu.Lock()
	dk.terms[win] = t
	dk.mu.Unlock()
	defer func() {
		dk.mu.Lock()
		delete(dk.terms, win)
		dk.mu.Unlock()
	}()
	p.Go(func(context.Context) { dk.render(ctx, t, win, screen, name, tt.SetSize) })
	select {
	case <-t.sh.Done():
	case <-win.CloseRequests():
		t.sh.Kill()
	case <-ctx.Done():
		t.sh.Kill()
	}
	<-t.sh.Done()
	return nil
}

// HostClipboardWrite, if set by a hosted board (e.g. Windows 11 Gio),
// writes selected terminal text directly to the host OS clipboard.
var HostClipboardWrite func(text string)

// render draws the screen's changed rows into the window, at most every
// frame interval (output storms coalesce), and handles scrolling back. When
// the compositor gives the window a new size (tiling, or the display itself
// resized: Parallels' window), it reallocates the window and resizes the
// terminal (and, through setSize, the tty) to fit.
func (dk *desktop) render(ctx context.Context, dt *terminal, win *wm.Window, screen *vt.Term, name string, setSize func(cols, rows int)) {
	const frame = 12 * time.Millisecond
	st := dk.style.Load()
	pad, ch := st.pad, st.mono.Height
	pix, stride := win.Pix(), win.Stride()
	bg := color.RGBA{st.bg[0], st.bg[1], st.bg[2], 0xff}
	gpu.Fill(win, win.Bounds(), bg)
	// A failed Present (ctx ended) may still be copying the pixels on the
	// compositor's goroutine: stop drawing.
	if win.Present(ctx, win.Bounds()) != nil {
		return
	}
	// relayout fits the terminal to the window's size and the style's font.
	relayout := func(sz image.Point) bool {
		st = dk.style.Load()
		pad, ch = st.pad, st.mono.Height
		if win.Resize(ctx, sz.X, sz.Y) != nil {
			return false
		}
		pix, stride = win.Pix(), win.Stride()
		cols := max(1, (sz.X-2*pad)/st.mono.Advance)
		rows := max(1, (sz.Y-2*pad)/ch)
		screen.Resize(cols, rows)
		setSize(cols, rows)
		gpu.Fill(win, win.Bounds(), bg)
		return win.Present(ctx, win.Bounds()) == nil
	}
	back := 0
	lastWrites := screen.Writes()
	lastCY := -1
	title := ""
	lastTableKey := ""
	var (
		ptrCell   image.Point
		selA      image.Point
		selB      image.Point
		selecting bool
		hasSel    bool
	)
	normSel := func() (image.Point, image.Point) {
		a, b := selA, selB
		if a.Y > b.Y || (a.Y == b.Y && a.X > b.X) {
			a, b = b, a
		}
		return a, b
	}
	extractSel := func() string {
		a, b := normSel()
		var sb strings.Builder
		screen.View(back, func(s vt.Screen) {
			for y := max(0, a.Y); y <= min(len(s.Rows)-1, b.Y); y++ {
				row := s.Rows[y]
				x0 := 0
				if y == a.Y {
					x0 = max(0, a.X)
				}
				x1 := len(row) - 1
				if y == b.Y {
					x1 = min(len(row)-1, b.X)
				}
				var line strings.Builder
				for x := x0; x <= x1 && x < len(row); x++ {
					r := row[x].R
					if r == 0 {
						r = ' '
					}
					line.WriteRune(r)
				}
				if y > a.Y {
					sb.WriteByte('\n')
				}
				sb.WriteString(strings.TrimRight(line.String(), " "))
			}
		})
		return sb.String()
	}
	for {
		if dk.style.Load() != st { // the display's scale changed
			if !relayout(win.ContentSize(ctx)) {
				return
			}
			screen.Invalidate()
			back, lastCY = 0, -1
		}
		var damage image.Rectangle
		sa, sbPt := normSel()
		screen.View(back, func(s vt.Screen) {
			ft := detectFrozenTable(s)
			tableKey := ""
			if ft != nil {
				tableKey = fmt.Sprintf("%s|%d|%d|%d|%v", ft.headerText, ft.headerVisRow, ft.dataStartVis, ft.dataEndVis, ft.pinned)
			}
			forceAll := tableKey != lastTableKey
			lastTableKey = tableKey
			for y := range s.Rows {
				if !forceAll && !s.Dirty[y] && y != lastCY && y != s.CursorY && !hasSel {
					continue
				}
				cursorX := -1
				if s.CursorOn && y == s.CursorY {
					cursorX = s.CursorX
				}
				selX0, selX1 := -1, -1
				if hasSel && y >= sa.Y && y <= sbPt.Y {
					selX0 = 0
					if y == sa.Y {
						selX0 = sa.X
					}
					selX1 = len(s.Rows[y]) - 1
					if y == sbPt.Y {
						selX1 = sbPt.X
					}
				}
				rowCells := s.Rows[y]
				rowBG := st.bg
				isHeader := false
				if ft != nil {
					if ft.pinned && y == 0 {
						rowCells = ft.header
						rowBG = st.head
						isHeader = true
						cursorX = -1
					} else if y == ft.headerVisRow {
						rowBG = st.head
						isHeader = true
					} else if y >= ft.dataStartVis && y <= ft.dataEndVis && (y-ft.headerVisRow-1)%2 == 1 {
						// Stripes follow the data rows, not the screen: they
						// stay put on the text as it scrolls.
						rowBG = st.stripe
					}
				}
				dk.drawRowStyled(st, pix, stride, y, rowCells, cursorX, selX0, selX1, rowBG, isHeader)
				damage = damage.Union(image.Rect(0, pad+y*ch, win.Bounds().Dx(), pad+(y+1)*ch))
			}
			lastCY = s.CursorY
			if !s.CursorOn {
				lastCY = -1
			}
		})
		if !damage.Empty() {
			if win.Present(ctx, damage) != nil {
				return
			}
		}
		if tl := screen.Title(); tl != title {
			title = tl
			label := name + " · sh"
			if tl != "" {
				label = name + " · " + tl
			}
			win.SetTitle(ctx, label)
		}
		select {
		case <-screen.Changed():
			// New output returns to the live screen. Changed also fires
			// for the wheel's own Invalidate: that must not undo the scroll.
			if w := screen.Writes(); w != lastWrites {
				lastWrites = w
				if back != 0 {
					back = 0
					screen.Invalidate()
				}
			}
		case sz := <-win.Resizes():
			if !relayout(sz) {
				return
			}
			back, lastCY = 0, -1
			continue
		case d := <-win.Drops(): // files as words of a command, text as it is
			text := d.Text
			if text == "" {
				text = quoteAllPaths(d.Paths)
			}
			for _, b := range []byte(strings.ReplaceAll(text, "\n", "\r")) {
				select {
				case dt.in <- b:
				case <-ctx.Done():
					return
				}
			}
			continue
		case e := <-win.Events():
			switch e.Kind {
			case input.Wheel:
				if e.DY != 0 {
					nb := min(max(0, back+int(e.DY)*3), screen.Scrollback())
					if nb != back {
						back = nb
						screen.Invalidate()
					}
				}
			case input.Absolute:
				cw := max(1, st.mono.Advance)
				ptrCell = image.Pt(max(0, (int(e.X)-pad)/cw), max(0, (int(e.Y)-pad)/max(1, ch)))
				if selecting {
					if ptrCell != selB {
						selB = ptrCell
						hasSel = selA != selB
						screen.Invalidate()
					}
				}
			case input.Button:
				if e.Code == 0 {
					if e.Down {
						selecting = true
						selA, selB = ptrCell, ptrCell
						dt.setSel("")
						if hasSel {
							hasSel = false
							screen.Invalidate()
						}
					} else if selecting {
						selecting = false
						if hasSel {
							if text := extractSel(); text != "" {
								dt.setSel(text)
								_ = copyClipboard(ctx, dk.env, "", []byte(text))
							}
						}
					}
				}
			}
			continue // no frame wait for input
		case <-ctx.Done():
			return
		}
		select {
		case <-time.After(frame):
		case <-ctx.Done():
			return
		}
	}
}

// drawRow paints one row of cells: backgrounds, glyphs, underline, selection,
// and the cursor (a block, the cell inverted) at cursorX (-1: none).
func (dk *desktop) drawRow(st *deskStyle, pix []byte, stride, y int, row []vt.Cell, cursorX, selX0, selX1 int) {
	dk.drawRowStyled(st, pix, stride, y, row, cursorX, selX0, selX1, st.bg, false)
}

func (dk *desktop) drawRowStyled(st *deskStyle, pix []byte, stride, y int, row []vt.Cell, cursorX, selX0, selX1 int, defaultBG [3]uint8, isTableHeader bool) {
	pad := st.pad
	cw, ch := st.mono.Advance, st.mono.Height
	y0 := pad + y*ch
	width := stride / 4
	clip := image.Rect(0, 0, width, len(pix)/stride)
	// the padding beside the row
	fillRect(pix, stride, image.Rect(0, y0, pad, y0+ch), defaultBG)
	fillRect(pix, stride, image.Rect(pad+len(row)*cw, y0, width, y0+ch), defaultBG)
	for x, c := range row {
		fg := vt.Palette(c.FG, &st.ansi, st.fg)
		if c.Attr&vt.Bold != 0 && c.FG < 8 {
			fg = st.ansi[c.FG+8]
		}
		bgc := defaultBG
		if c.BG != vt.Default {
			bgc = vt.Palette(c.BG, &st.ansi, defaultBG)
		}
		if isTableHeader {
			fg = st.headFG
		}
		if c.Attr&vt.Reverse != 0 {
			fg, bgc = bgc, fg
		}
		if selX0 >= 0 && x >= selX0 && x <= selX1 {
			fg, bgc = st.selFG, st.selBG
		} else if x == cursorX {
			fg, bgc = st.bg, st.cursor
		}
		cell := image.Rect(pad+x*cw, y0, pad+(x+1)*cw, y0+ch)
		fillRect(pix, stride, cell, bgc)
		if c.R != ' ' && c.R != 0 {
			weight := font.Regular
			if isTableHeader || c.Attr&vt.Bold != 0 {
				weight = font.Bold
			}
			st.mono.Glyph(pix, stride, cell.Intersect(clip), cell.Min.X, y0, c.R, weight, color.RGBA{fg[0], fg[1], fg[2], 0xff})
		}
		if c.Attr&vt.Underline != 0 {
			u := max(1, st.scale)
			fillRect(pix, stride, image.Rect(cell.Min.X, y0+st.mono.Ascent+2*u, cell.Max.X, y0+st.mono.Ascent+3*u), fg)
		}
	}
	if isTableHeader {
		u := max(1, st.scale)
		fillRect(pix, stride, image.Rect(0, y0+ch-u, width, y0+ch), st.rule)
	}
}

// fillRect paints r (clipped to the buffer) without allocating.
func fillRect(pix []byte, stride int, r image.Rectangle, c [3]uint8) {
	r = r.Intersect(image.Rect(0, 0, stride/4, len(pix)/stride))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := pix[y*stride+4*r.Min.X : y*stride+4*r.Max.X]
		for i := 0; i < len(row); i += 4 {
			row[i], row[i+1], row[i+2], row[i+3] = c[2], c[1], c[0], 0xff
		}
	}
}

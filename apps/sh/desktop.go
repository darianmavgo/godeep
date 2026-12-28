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

	"godeep/apps/deskmode"
	"godeep/apps/gomium"
	"godeep/apps/gomium/gomiumgio"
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
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/puremedia/yuv"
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
// the desktop's (they type nothing). Which does what, what the bar and the
// menus hold and whether windows tile or float is the desktop's mode, a row
// in godeep.db (apps/deskmode, docs/os/Modes.md).

func init() {
	builtins["desktop"] = builtin{"desktop [-n N] [-t SECONDS] [-a 1] [-s STYLE] [-g 1]: the desktop, empty at start (nothing loaded ahead of time); Super+Return opens a terminal with its own sh, exit closes one; mode switches between macOS's and Omarchy's organization; -n N opens N terminals at start, -a 1 notes, top, lsdev and dmesg on workspaces 1-4, -g 1 the Gio demo (Esc closes it); -s picks the style sheet (one stored in godeep.db, such as one captured from Omarchy by omarchystyle, or built in: " + strings.Join(wm.StyleNames(), ", ") + "; default: godeep.db's desktop.style current, else " + defaultStyle + ")", desktopCmd}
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
	look_   deskLook                  // what the styles are made from; under styling
	mode    atomic.Pointer[liveMode]  // deskmodes.go
	kb      atomic.Pointer[keybind.Profile]
	follow  sync.Mutex // one refresh at a time
	tok     settings.ChangeToken
	fixed   bool // a self-test's mode: godeep.db's isn't followed
	barPoke chan struct{}
	acts    chan desktopAction
	menuKey atomic.Int64                 // when a menu last took a key (time.Now().UnixNano())
	menuUp  atomic.Bool                  // a menu of items has the keyboard
	house   *housekeeper                 // notifications, night color, second monitor (deskhouse.go)
	levels  *levelKeeper                 // what the volume and brightness keys set, on the screen (desklevel.go)
	wifi    *wifiKeeper                  // the radios (radios.go)
	styling sync.Mutex                   // one restyle at a time
	disp    atomic.Pointer[displaysPref] // as last read
	panel   gpu.Display                  // the built-in screen
	input   lastInput                    // when the person last did something (energy.go)
	layouts atomic.Int32                 // how many keyboard layouts there are to switch between

	menuTitle string            // the open menu's; the main loop's
	items     *openMenu         // the open menu of items, or nil; the main loop's
	listed    []*wm.Window      // the windows the open menu names (window:N); the main loop's
	swItems   []wm.SwitcherItem // open Cmd+Tab switcher items; the main loop's
	swSel     int               // selected index in swItems; the main loop's
	ccMu      sync.Mutex
	ccClose   func() // closes open Control Center popover if non-nil
	ncMu      sync.Mutex
	ncClose   func() // closes open Notification Center slide-over if non-nil

	ctx context.Context // the desktop's: windows opened for commands live as long as it

	mu          sync.Mutex
	terms       map[*wm.Window]*terminal
	gioWakes    map[chan struct{}]struct{} // open Gio windows notified on restyle
	n           int                        // terminals opened so far (names)
	dictateStop context.CancelFunc         // cancels active F5 dictation recording
}

// deskStyle is the desktop's look at one scale, from its style sheet: the
// compositor's theme, the terminals' font, padding and colors.
type deskStyle struct {
	scale int
	text  int // percent the text is larger
	gen   int // the deskLook it was made from
	theme wm.Theme

	ttf, ttfBold []byte // the style's font files, for Gio apps
	mono         *font.Face
	pad          int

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

// deskLook is what a deskStyle is made from: the style sheet, its wallpaper
// and font, the mode's windows, and the person's appearance overrides. gen
// counts its changes.
type deskLook struct {
	sheet   *style.Sheet
	assets  deskAssets
	mode    *deskmode.Mode
	name    string // the style named in godeep.db when it was loaded
	appear  appearancePref
	wallPic image.Image // decoded override wallpaper from godeep.db, if any
	gen     int
}

func newStyle(l deskLook, scale, text int) (*deskStyle, error) {
	if scale < 1 {
		scale = 1
	}
	if text < 1 {
		text = 100
	}
	sheet, as := l.sheet, l.assets
	theme, _, err := wm.FromSheet(sheet, scale)
	if err != nil {
		return nil, err
	}
	if m := l.mode; m != nil {
		theme.Tiling = m.Windows == "tile"
		theme.TitleH = m.TitleHeight * scale
		theme.CloseButton, theme.ButtonsLeft = m.Buttons != "none", m.Buttons == "left"
	}
	theme.WallpaperImage = as.pic
	pad := 10.0
	if v, ok := sheet.Length("terminal", "padding"); ok {
		pad = v
	}
	applyAppearance(&theme, &pad, l.appear, l.wallPic, scale)
	// One face (JetBrains Mono Nerd Font, or the style's own) everywhere. Gio
	// apps and terminals share one size (wm.BaseFontSize by scale and text%);
	// window titles and the bar are smaller and grow less (wm.ChromeFontSize).
	theme.BarFont, theme.BarFontBold = as.mono, as.bold
	if len(as.mono) == 0 {
		theme.BarFont, theme.BarFontBold = font.DefaultTTF()
	}
	fontPx := wm.ScaledFontSize(wm.BaseFontSize, scale, text)
	mono, err := terminalFont(as, fontPx)
	if err != nil {
		return nil, err
	}
	titlePx := wm.ChromeFontSize(scale, text) * titleFontScale(l.appear.TitleFont)
	titleFace, err := terminalFont(as, titlePx)
	if err != nil {
		titleFace = mono
		titlePx = fontPx
	}
	theme.Font = titleFace
	if big, err := terminalFont(as, titlePx*wm.BigSize); err == nil {
		theme.Big = big
	}
	if theme.TitleH > 0 {
		theme.TitleH = max(theme.TitleH, titleFace.Height+6*scale)
	}
	st := &deskStyle{scale: scale, text: text, gen: l.gen, ttf: as.mono, ttfBold: as.bold, theme: theme, mono: mono, pad: int(pad*float64(scale) + 0.5),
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
	if l.appear.Accent == "" {
		rgb("selection-color", &st.selFG)
		rgb("selection-background", &st.selBG)
	}
	return st, nil
}

// restyle follows the display, the person's choice (displays text, scale),
// the style and the mode: when the display's new size calls for another scale
// (Parallels reports GOP's 1024x768 first, then the window's Retina size),
// or one of the others changed, the compositor gets the theme at that scale and every terminal re-lays
// itself out with the new font.
func (dk *desktop) restyle(ctx context.Context, d gpu.Display, size image.Point) {
	dk.styling.Lock()
	defer dk.styling.Unlock()
	sc, text := dk.sizing(d, size)
	old := dk.style.Load()
	if sc == old.scale && text == old.text && dk.look_.gen == old.gen {
		return
	}
	st, err := newStyle(dk.look_, sc, text)
	if err != nil {
		return
	}
	dk.style.Store(st)
	_ = dk.m.SetTheme(ctx, st.theme)
	for _, t := range dk.list() {
		t.screen.Invalidate() // wakes its renderer, which sees the new style
	}
	dk.pokeGio()
}

// watchStyle returns a wake channel signaled whenever restyle installs a new
// deskStyle, so open Gio windows re-theme live.
func (dk *desktop) watchStyle() (chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	dk.mu.Lock()
	if dk.gioWakes == nil {
		dk.gioWakes = map[chan struct{}]struct{}{}
	}
	dk.gioWakes[ch] = struct{}{}
	dk.mu.Unlock()
	return ch, func() {
		dk.mu.Lock()
		delete(dk.gioWakes, ch)
		dk.mu.Unlock()
	}
}

func (dk *desktop) pokeGio() {
	dk.mu.Lock()
	for ch := range dk.gioWakes {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	dk.mu.Unlock()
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
	ev       input.Event // menu_key
	menu     *openMenu   // popup
	dockItem wm.DockItem // dock_click
	paths    []string    // dock_trash
}

// aboutLines is the software About System shows.
func aboutLines(env Env) []string {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	lines := []string{
		"Go\t" + runtime.Version() + ", " + runtime.GOOS + "/" + runtime.GOARCH,
		fmt.Sprintf("Memory\theap %d MB of %d MB", ms.HeapAlloc>>20, ms.Sys>>20),
	}
	if env.Table != nil {
		lines = append(lines, fmt.Sprintf("Processes\t%d, %d goroutines", len(env.Table.List()), runtime.NumGoroutine()))
	}
	if !env.Boot.IsZero() {
		lines = append(lines, "Running for\t"+time.Since(env.Boot).Round(time.Second).String())
	}
	if env.Tailscale != nil {
		if v4, _, ok := env.Tailscale.IPs(); ok && v4.IsValid() {
			lines = append(lines, "Tailscale\t"+v4.String())
		}
	}
	return lines
}

// runDesktop runs the desktop on d with keys as the keyboard and n
// terminals to start with, until it is left or ctx ends. started (tests) gets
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
	env.Driven, env.Browsers, env.MediaKeys = new(driven), new(gomiumgio.Profiles), new(content.MediaKeys)
	dk := &desktop{env: env, parent: p, terms: map[*wm.Window]*terminal{}, ctx: ctx, panel: d,
		acts: make(chan desktopAction, 32), barPoke: make(chan struct{}, 1)}
	dk.look_ = deskLook{sheet: sheet, assets: assets}
	dk.disp.Store(&disp)
	dk.startMode(ctx)
	scale, text := dk.sizing(d, d.Size())
	st, err := newStyle(dk.look_, scale, text)
	if err != nil {
		return err
	}
	theme := st.theme
	session.bind(p, env)
	dk.style.Store(st)
	actions := dk.acts
	tray := &trayState{icons: wm.HasNerdIcons(theme.BarFont)}
	dk.house = newHousekeeper(dk, tray)
	dk.levels = newLevelKeeper(dk)
	dk.wifi = newWifiKeeper(dk)
	// infoUp: a menu of the bar or the cheat sheet is up; the first key that
	// isn't a shortcut closes it and goes on to the terminal (you started typing).
	var infoUp atomic.Bool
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
			if dk.m.SwitcherActive() {
				if e.Kind == input.KeyUp {
					if e.Mods&(input.ModLGUI|input.ModRGUI) == 0 || e.Code == 0xe3 || e.Code == 0xe7 {
						act("switch_commit", 0, false)
					}
					return true
				}
				if e.Kind == input.KeyDown {
					switch e.Code {
					case 0x2b: // Tab
						if e.Mods&(input.ModLShift|input.ModRShift) != 0 {
							act("switch", -1, false)
						} else {
							act("switch", 1, false)
						}
					case 0x4f: // Right
						act("switch", 1, false)
					case 0x50: // Left
						act("switch", -1, false)
					case 0x14: // Q
						act("switch_quit", 0, false)
					case 0x0b: // H
						act("switch_hide", 0, false)
					case 0x29: // Esc
						act("switch_cancel", 0, false)
					case 0x28, 0x58: // Return / Enter
						act("switch_commit", 0, false)
					}
				}
				return true
			}
			if input.IsModifier(e.Code) {
				if e.Kind == input.KeyDown && e.Code&3 == 0 { // Ctrl silences the narrator
					dk.house.voice.silence()
				}
				return false // apps see what is held (Cmd+click)
			}
			if dk.menuUp.Load() {
				if heldKinds(e.Mods)&input.ModLGUI == 0 { // the menu has the keyboard
					dk.menuKey.Store(time.Now().UnixNano())
					if e.Kind == input.KeyDown || e.Kind == input.KeyRepeat {
						select {
						case actions <- desktopAction{kind: "menu_key", ev: e}:
						default:
						}
					}
					return true
				}
				if e.Kind == input.KeyDown && !strings.HasPrefix(dk.modeKey(e), "menu:") { // a menu's own key closes it, or opens the other
					act("menu_close", 0, false) // a shortcut: it closes the menu and does its work
				}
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
			if dk.filesWants(e) {
				return false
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
				if a := dk.modeKey(e); a != "" {
					if e.Kind == input.KeyDown {
						dk.do(a)
					}
					return true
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
			if action, handled := dk.superKey(e, dk.windowContext(dk.m.FocusedNow())); handled {
				if action != "" && e.Kind == input.KeyDown {
					dk.do(action)
				}
				return true
			} else if action == "pass" {
				return false
			}
			// Apps handle Cmd+A/C/V/X/Z themselves when a terminal isn't focused.
			if heldKinds(e.Mods)&^input.ModLShift == input.ModLGUI && !dk.isTermWindow(dk.m.FocusedNow()) {
				switch e.Code {
				case 0x4f, 0x50, 0x51, 0x52, 0x2a, 0x05, 0x0c, 0x18: // the arrows, backspace, B, I and U, in text
					if dk.modeKey(e) == "" {
						return false
					}
				case 0x04, 0x06, 0x19, 0x1b, 0x1d: // A, C, V, X, Z
					if dk.modeKey(e) == "" || e.Mods&(input.ModLShift|input.ModRShift) == 0 {
						return false
					}
				}
			}
			if a := dk.modeKey(e); a != "" && e.Kind == input.KeyDown {
				dk.do(a)
			}
			return true // Cmd/Super combinations are the desktop's
		},
		AppName:   appName,
		BarMenu:   func(id string) { dk.do("menu:" + id) },
		BarAction: dk.do,
		BarPill: func(id string) {
			select {
			case actions <- desktopAction{kind: "pill", name: id}:
			default:
			}
		},
		Status:        func() wm.BarStatus { return tray.get() },
		OverlayClick:  func(line int) { act("overlay_click", line, false) },
		SwitcherClick: func(idx int) { act("switch_click", idx, false) },
		ZoomMenu: func(_ *wm.Window, p image.Point) {
			dk.popupAt(p, "Tile & Move", zoomMenuItems(), nil)
		},
		DockClick: func(item wm.DockItem, rightClick bool) {
			select {
			case actions <- desktopAction{kind: "dock_click", dockItem: item, flag: rightClick}:
			default:
			}
		},
		DockTrashDrop: func(paths []string) {
			select {
			case actions <- desktopAction{kind: "dock_trash", paths: paths}:
			default:
			}
		},
		FocusChanged: func(_ string) {
			act("focus_changed", 0, false)
		},
		HotCorner:  dk.do,
		RightClick: dk.rightClick,
	})
	ran := make(chan error, 1)
	if !p.Go(func(context.Context) { ran <- dk.m.Run(ctx) }) {
		return proc.ErrKilled
	}
	dk.syncBarMenus(ctx)
	dk.syncDock(ctx)
	dk.syncHotCorners(ctx)
	dk.watchBarDoc(ctx, p)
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
	session.setScreen(func() float32 { return float32(dk.style.Load().scale) }, func(ctx context.Context, w gpu.Surface) {
		if win, ok := w.(*wm.Window); ok {
			_ = dk.m.ToggleFullscreen(ctx, win, 2)
		}
	})
	unpubMirror := dk.startMirrorPort(ctx)
	defer unpubMirror()
	unpubTray := dk.startTrayIconPort(ctx, tray)
	defer unpubTray()
	// Refresh the bar once a second: the clock, and the tray sample.
	p.Go(func(pctx context.Context) {
		tk := time.NewTicker(time.Second)
		defer tk.Stop()
		sample := func() {
			dk.refresh(pctx)
			tray.ensureBTStore(pctx, env)
			tray.sample(env)
			dk.syncDock(pctx)
			dk.syncHotCorners(pctx)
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
			wmInput(ctx, env.Dev, dk.m, p, dk.did, func(action string) {
				if kind, arg, ok := macFnKind(action); ok {
					act(kind, arg, false)
				}
			}, func(nits int) { dk.levels.set(brightnessLevel(nits)) })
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
	dk.showFirstBootCommitNotes(ctx)
	if started != nil {
		started(dk)
	}
	overlayKind := ""
	// shut takes down whatever menu is up.
	shut := func() {
		if overlayKind != "" {
			overlayKind = ""
			dk.items = nil
			dk.menuUp.Store(false)
			_ = dk.clearOverlay(ctx)
		}
	}
	show := func(m *openMenu) {
		shut()
		overlayKind, dk.items = "items", m
		dk.menuUp.Store(true)
		dk.showItems(ctx)
	}
	for {
		select {
		case a := <-actions:
			switch a.kind {
			case "new":
				dk.open(ctx)
			case "app":
				shut()
				if app := findApp(a.name); app != nil {
					app.open(ctx, dk)
				}
			case "run":
				shut()
				dk.openApp(ctx, 0, a.name)
			case "close":
				if t := dk.focused(ctx); t != nil {
					t.sh.Kill()
				} else if w := dk.m.Focused(ctx); w != nil {
					w.AskClose()
				}
			case "close_all":
				dk.closeAll(ctx, "")
			case "quit_app":
				app, n := dk.frontApp(ctx)
				if n > 1 && app == terminalApp { // each has a shell of its own
					show(askMenu(fmt.Sprintf("Quit Terminal and its %d shells?", n), "Quit", "quit_app_now"))
				} else if n > 0 {
					dk.closeAll(ctx, app)
				}
			case "quit_app_now":
				app, _ := dk.frontApp(ctx)
				dk.closeAll(ctx, app)
			case "quit":
				return nil
			case "quit_ask":
				dk.do("menu:system")
			case "restart_ask", "shutdown_ask":
				switch {
				case !dk.canPower():
					dk.house.banner("Power", "godeep can't turn this machine off")
				case a.kind == "restart_ask":
					show(askMenu("Restart now?", "Restart", "reboot"))
				default:
					show(askMenu("Shut down now?", "Shut Down", "halt"))
				}
			case "halt", "reboot":
				if dk.canPower() {
					if err := dk.power(ctx, a.kind); err != nil {
						dk.house.banner("Power", err.Error())
					}
				}
			case "switch":
				shut()
				if !dk.m.SwitcherActive() {
					dk.swItems = dk.buildSwitcherItems(ctx)
					if len(dk.swItems) == 0 {
						break
					}
					if len(dk.swItems) == 1 {
						dk.swSel = 0
					} else if a.arg >= 0 {
						dk.swSel = 1
					} else {
						dk.swSel = len(dk.swItems) - 1
					}
				} else if len(dk.swItems) > 0 {
					n := len(dk.swItems)
					dk.swSel = (dk.swSel + a.arg + n) % n
				}
				_ = dk.m.SetSwitcher(ctx, dk.swItems, dk.swSel)
			case "switch_commit":
				_ = dk.m.HideSwitcher(ctx)
				if dk.swSel >= 0 && dk.swSel < len(dk.swItems) {
					_ = dk.m.FocusApp(ctx, dk.swItems[dk.swSel].App)
				}
				dk.swItems, dk.swSel = nil, 0
			case "switch_click":
				_ = dk.m.HideSwitcher(ctx)
				if a.arg >= 0 && a.arg < len(dk.swItems) {
					_ = dk.m.FocusApp(ctx, dk.swItems[a.arg].App)
				}
				dk.swItems, dk.swSel = nil, 0
			case "switch_cancel":
				_ = dk.m.HideSwitcher(ctx)
				dk.swItems, dk.swSel = nil, 0
			case "switch_quit":
				if dk.swSel >= 0 && dk.swSel < len(dk.swItems) {
					app := dk.swItems[dk.swSel].App
					dk.closeAll(ctx, app)
					dk.swItems = append(dk.swItems[:dk.swSel], dk.swItems[dk.swSel+1:]...)
					if len(dk.swItems) == 0 {
						dk.swSel = 0
						_ = dk.m.HideSwitcher(ctx)
					} else {
						if dk.swSel >= len(dk.swItems) {
							dk.swSel = len(dk.swItems) - 1
						}
						_ = dk.m.SetSwitcher(ctx, dk.swItems, dk.swSel)
					}
				}
			case "switch_hide":
				if dk.swSel >= 0 && dk.swSel < len(dk.swItems) {
					app := dk.swItems[dk.swSel].App
					_ = dk.m.HideApp(ctx, app)
					dk.swItems[dk.swSel].Hidden = true
					_ = dk.m.SetSwitcher(ctx, dk.swItems, dk.swSel)
				}
			case "cycle_app":
				app, _ := dk.frontApp(ctx)
				_ = dk.m.CycleAppFocus(ctx, app, a.arg)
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
			case "tile_top_half":
				_ = dk.m.Tile(ctx, dk.m.Focused(ctx), wm.TileTopHalf)
			case "tile_bottom_half":
				_ = dk.m.Tile(ctx, dk.m.Focused(ctx), wm.TileBottomHalf)
			case "tile_top_left":
				_ = dk.m.Tile(ctx, dk.m.Focused(ctx), wm.TileTopLeft)
			case "tile_top_right":
				_ = dk.m.Tile(ctx, dk.m.Focused(ctx), wm.TileTopRight)
			case "tile_bottom_left":
				_ = dk.m.Tile(ctx, dk.m.Focused(ctx), wm.TileBottomLeft)
			case "tile_bottom_right":
				_ = dk.m.Tile(ctx, dk.m.Focused(ctx), wm.TileBottomRight)
			case "tile_center":
				_ = dk.m.Tile(ctx, dk.m.Focused(ctx), wm.TileCenter)
			case "tile_top":
				_ = dk.m.Tile(ctx, dk.m.Focused(ctx), wm.TileTop)
			case "tile_restore":
				_ = dk.m.Tile(ctx, dk.m.Focused(ctx), wm.TileRestore)
			case "force_quit":
				shut()
				dk.openForceQuit(ctx)
			case "clip_history":
				shut()
				dk.openClipHist(ctx)
			case "pip":
				_ = dk.m.TogglePiP(ctx, dk.m.Focused(ctx))
			case "control_center":
				shut()
				dk.toggleControlCenter(ctx)
			case "notif_center":
				shut()
				dk.toggleNotifCenter(ctx)
			case "dock_click":
				shut()
				dk.handleDockClick(ctx, a.dockItem, a.flag)
			case "dock_trash":
				dk.handleDockTrashDrop(ctx, a.paths)
			case "focus_changed":
				dk.syncBarMenus(ctx)
				dk.syncDock(ctx)
			case "activity":
				shut()
				dk.openActivity(ctx)
			case "ws":
				_ = dk.m.SwitchWorkspace(ctx, a.arg)
			case "step_ws":
				_ = dk.m.StepWorkspace(ctx, a.arg)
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
			case "bar":
				_ = dk.m.ToggleBar(ctx)
			case "sleep":
				shut()
				dk.sleepNow()
			case "about":
				shut()
				dk.openAbout(groupOverview)
			case "key": // as if pressed
				shut()
				dk.press(a.name)
			case "window":
				if a.arg < len(dk.listed) {
					_ = dk.m.Show(ctx, dk.listed[a.arg])
				}
			case "mode":
				dk.switchMode(ctx, a.name)
			case "style":
				dk.chooseStyle(ctx, a.name)
			case "nightlight":
				p.Go(func(context.Context) {
					_, _ = changePref(ctx, env, "night", defNight, func(n *nightPref) error {
						if n.Mode = "on"; dk.house.warm.Load() {
							n.Mode = "off"
						}
						return nil
					})
					dk.house.now()
				})
			case "help":
				if overlayKind == "help" {
					shut()
				} else {
					shut()
					overlayKind = "help"
					_ = dk.overlay(ctx, dk.cheatSheetTitle(), dk.cheatSheetLines())
				}
			case "menu":
				if dk.items != nil && dk.items.id == a.name {
					shut()
				} else if m := dk.newMenu(ctx, a.name); m != nil {
					show(m)
				}
			case "popup":
				if a.menu.at.Eq(image.Point{}) {
					a.menu.at = dk.m.PointerAt(ctx)
				}
				show(a.menu)
			case "menu_close":
				if overlayKind == "items" {
					shut()
				}
			case "menu_key":
				if dk.items == nil {
					break
				}
				dk.items.point(dk.m.MenuSel(ctx))
				switch do, to := dk.items.key(a.ev); {
				case do == "":
					if to != 0 { // the menu beside it in the bar
						if m := dk.besideMenu(ctx, dk.items.id, to); m != nil {
							show(m)
						}
						break
					}
					dk.showItems(ctx)
				case do == menuEsc:
					shut()
				default:
					m := dk.items
					shut()
					m.act(dk, do)
				}
			case "mission": // Mission Control
				shut()
				_ = dk.m.ToggleOverview(ctx)
			case "app_expose":
				shut()
				app, _ := dk.frontApp(ctx)
				_ = dk.m.ToggleAppExpose(ctx, app)
			case "show_desktop":
				shut()
				_ = dk.m.ToggleShowDesktop(ctx)
			case "search":
				shut()
				dk.openSearch(ctx)
			case "files":
				if a.name == "" {
					a.name = "/Volumes/GODEEPDATA"
				}
				dk.openFiles(ctx, a.name)
			case "shot":
				dk.shoot(ctx, shotMenu[a.arg].kind)
			case "shot_menu":
				shut()
				overlayKind = "shot"
				_ = dk.menu(ctx, "Screenshot", shotMenuLines(&dk.mode.Load().Mode), everyLine)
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
				shut()
				dk.openSettings(a.name, "")
			case "dictation":
				shut()
				dk.dictateKey(ctx)
			case "quiet", "media-toggle", "media", "mute", "volume":
				// The key does the job. The bar shows quiet, the track, and
				// the volume. A click on that pill is what opens the menu.
				if macFnMenu(a.kind) != "" {
					break
				}
				if !pageMediaKey(env.MediaKeys, a.kind, a.arg, session.snap()) {
					applySessionKey(a.kind, a.arg)
				}
				if a.kind == "mute" || a.kind == "volume" {
					dk.levels.set(volumeLevel(session.snap()))
				}
				overlayKind = dk.barAfterSession(ctx, env, tray, overlayKind)
			case "esc":
				shut()
			case "pill":
				if a.name == wm.PillClock && dk.mode.Load().Name == "macos" {
					shut()
					dk.notesSeen(ctx)
					dk.toggleNotifCenter(ctx)
					break
				}
				if overlayKind == "pill:"+a.name { // a second click closes it
					shut()
					break
				}
				shut()
				lines, ok := dk.pillLines(tray, a.name)
				if !ok {
					lines = []string{"no details"}
				}
				overlayKind = "pill:" + a.name
				_ = dk.pillMenu(ctx, tray, a.name, lines)
				if a.name == wm.PillWiFi {
					dk.wifi.look()
				}
				if a.name == wm.PillTailscale && env.Tailscale != nil && env.Tailscale.Running() {
					p.Go(func(pctx context.Context) {
						rctx, cancel := context.WithTimeout(pctx, 3*time.Second)
						defer cancel()
						_, _ = env.Tailscale.Status(rctx)
					})
				}
				if a.name == wm.PillNetwork && env.GoShare != nil {
					p.Go(func(pctx context.Context) {
						env.GoShare.RefreshPeers(pctx)
					})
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
				if a.arg == -1 {
					shut()
					break
				}
				if a.arg < 0 {
					break
				}
				switch overlayKind {
				case "items":
					dk.items.point(a.arg)
					if do := dk.items.choose(); do != "" {
						m := dk.items
						shut()
						m.act(dk, do)
					} else {
						dk.showItems(ctx)
					}
				default:
					if id, ok := strings.CutPrefix(overlayKind, "pill:"); ok {
						lines, _ := dk.pillLines(tray, id)
						if menu, acts := dk.radioMenu(tray, id); menu != nil {
							var closeMenu bool
							if id == wm.PillTailscale || id == wm.PillNetwork {
								closeMenu = dk.netMenuClick(ctx, menu, acts, a.arg)
							} else {
								closeMenu = dk.radioClick(menu, acts, a.arg, id == wm.PillBluetooth)
							}
							if closeMenu {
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
		infoUp.Store(overlayKind == "help" || overlayKind == "shot" || strings.HasPrefix(overlayKind, "pill:"))
	}
}

// canPower: godeep can shut this machine down and restart it.
func (dk *desktop) canPower() bool {
	return !dk.env.NoPower && dk.env.Halt != nil && dk.env.Dev != nil
}

// power shuts down or restarts.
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
		if dk.menuUp.Load() || time.Since(time.Unix(0, dk.menuKey.Load())) < menuKeyEcho {
			continue // typed at a menu
		}
		// Not dk.focused: that waits for the compositor's frame.
		dk.mu.Lock()
		t := dk.terms[dk.m.FocusedNow()]
		dk.mu.Unlock()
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
// open one, and it leaves other menus alone.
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

// deskApp is an app: its name, what it is (with the shell command that
// opens it in parentheses), and how it opens.
type deskApp struct {
	name, label string
	open        func(ctx context.Context, dk *desktop)
}

// inTerminal opens a terminal that runs cmd.
func inTerminal(cmd string) func(context.Context, *desktop) {
	return func(ctx context.Context, dk *desktop) { dk.openApp(ctx, 0, cmd) }
}

// menuApps are every app godeep has, in the order the menu shows them.
// Gio apps get a window of their own; the others run in a terminal.
var menuApps = []deskApp{
	{"Terminal", "A shell (sh)", func(ctx context.Context, dk *desktop) { dk.open(ctx) }},
	{"Files", "Folders, volumes and the trash (files)", func(ctx context.Context, dk *desktop) { dk.openFiles(ctx, "/Volumes/GODEEPDATA") }},
	{"Screenshots", "The pictures taken (screenshot)", func(ctx context.Context, dk *desktop) { dk.openShots(ctx, "") }},
	{"Doc", "The latest document, in its own window (doc)", func(ctx context.Context, dk *desktop) { dk.openDoc(ctx) }},
	{"Edit", "Code and notes editor (edit)", func(ctx context.Context, dk *desktop) { dk.openEdit(ctx, "/ram/scratch.txt") }},
	{"Gomium", "Web browser (gomium)", func(ctx context.Context, dk *desktop) { dk.openGomium(ctx, gomiumgio.HomeURL) }},
	{"Sqliter", "Tables of SQLite files (sqliter)", func(ctx context.Context, dk *desktop) { dk.openSqliter(ctx, sqliterHome) }},
	{"Agy", "OS-native AI sidecar (agy-ui)", func(ctx context.Context, dk *desktop) { dk.openAgy(ctx) }},
	{"Bluetooth", "Devices and fast pairing (bt)", func(ctx context.Context, dk *desktop) { dk.openBT(ctx) }},
	{"Network", "Local network, IP, DNS, interfaces and LAN peers (network)", func(_ context.Context, dk *desktop) { dk.openSettings("network", "") }},
	{"Tailscale", "Tailnet VPN, devices, MagicDNS and sign-in (tailscale)", func(_ context.Context, dk *desktop) { dk.openSettings("tailscale", "") }},
	{"Sleep", "Screen and keyboard light off until a key or the trackpad (battery sleep)", func(ctx context.Context, dk *desktop) { dk.sleepNow() }},
	{"Focus", "Site blocker: its lists and timer (focus)", inTerminal("focus status")},
	{"Keybind", "Keybinding profiles (keybind)", inTerminal("keybind")},
	{"Settings", "Wi-Fi, Bluetooth, Audio, preferences and About System (prefs)", func(ctx context.Context, dk *desktop) { dk.openSettings("", "") }},
	{"Database", "godeep.db: every namespace (settings)", inTerminal("settings")},
	{"Startup", "What starts after the boot (startup)", inTerminal("startup")},
	{"Camera", "Record the camera and the microphone (camera)", func(ctx context.Context, dk *desktop) { dk.openCamera(ctx) }},
	{"Player", "Music: play, pause, next, volume (player)", inTerminal("player")},
	{"Claude", "AI in a terminal (claude)", inTerminal("claude")},
	{"Grok", "AI in a terminal (grok)", inTerminal("grok")},
	{"Antigravity", "AI in a terminal (agy)", inTerminal("agy")},
	{"Clipboard", "Searchable clipboard history (cliphist)", func(ctx context.Context, dk *desktop) { dk.openClipHist(ctx) }},
	{"Notes", "Quick notes stored in godeep.db (notes)", func(ctx context.Context, dk *desktop) { dk.openNotes(ctx) }},
	{"Calculator", "Basic and Programmer calculator (calc)", func(ctx context.Context, dk *desktop) { dk.openCalc(ctx) }},
	{"Preview", "Image and document viewer (preview)", func(ctx context.Context, dk *desktop) { dk.openPreview(ctx, "") }},
	{"Disk Utility", "Disks, partitions and volumes (diskutil)", func(ctx context.Context, dk *desktop) { dk.openDiskUtil(ctx) }},
	{"Timer", "Countdown timer and stopwatch (timer)", func(ctx context.Context, dk *desktop) { dk.openTimer(ctx) }},
	{"Color Meter", "Pixel RGB, Hex and HSL eyedropper (colormeter)", func(ctx context.Context, dk *desktop) { dk.openColorMeter(ctx) }},
	{"Control Center", "Wi-Fi, Bluetooth, Focus, brightness, sound and media (controlcenter)", func(ctx context.Context, dk *desktop) { dk.toggleControlCenter(ctx) }},
	{"Notification Center", "Calendar, widgets, Focus and grouped notifications (notifcenter)", func(ctx context.Context, dk *desktop) { dk.toggleNotifCenter(ctx) }},
	{"Activity", "Processes, CPU and memory (activity)", func(ctx context.Context, dk *desktop) { dk.openActivity(ctx) }},
	{"Force Quit", "Force quit unresponsive apps (forcequit)", func(ctx context.Context, dk *desktop) { dk.openForceQuit(ctx) }},
	{"About System", "The software, the hardware and the Mac's whole device tree (about)", func(ctx context.Context, dk *desktop) { dk.openAbout(groupOverview) }},
	{"Apple Neural Engine", "Live ANE Task Manager, 20-unit health grid, 8 Task Queues & DART explorer (ane)", func(ctx context.Context, dk *desktop) { dk.openANEDemo() }},
	{"Hardware", "Devices and drivers (lsdev)", inTerminal("lsdev")},
	{"Kernel Log", "The kernel log (dmesg)", inTerminal("dmesg")},
	{"Demo", "Run feature test & showcase (demo)", inTerminal("demo")},
	{"Record Demo", "Run feature demo and record to MP4 (demo record)", inTerminal("demo record")},
	{"Gio Demo", "What a Gio app looks like", func(ctx context.Context, dk *desktop) { dk.openGio(ctx) }},
	{"Countdown", "Two goroutines counting down (countdown)", inTerminal("countdown 10")},
}

// findApp is the app called name, or nil.
func findApp(name string) *deskApp {
	if strings.EqualFold(name, "GoFar") {
		name = "Gomium" // in modes and keys that people made before 2026-12-24
	}
	for i := range menuApps {
		if strings.EqualFold(menuApps[i].name, name) {
			return &menuApps[i]
		}
	}
	return nil
}

// openGomium opens a Gomium window on target.
func (dk *desktop) openGomium(ctx context.Context, target string) {
	err := openGomiumWindow(ctx, dk.env, target, &gomium.CLIOptions{}, func(_ context.Context, name string, mk func(*material.Theme, func()) GioApp) error {
		return dk.openGioApp(name, mk)
	}, nil)
	if err != nil {
		_ = dk.m.SetOverlay(ctx, "Gomium", []string{"", "  " + err.Error()})
	}
}

// openEdit opens the Gio code/notes editor on target.
func (dk *desktop) openEdit(_ context.Context, target string) {
	if err := dk.openGioApp("Edit", newEditGioApp(dk.env, target)); err != nil {
		_ = dk.m.SetOverlay(context.Background(), "Edit", []string{"", "  " + err.Error()})
	}
}

// openAgy opens the OS-native Agy AI sidecar window.
func (dk *desktop) openAgy(_ context.Context) {
	if err := dk.openGioSized("Agy", image.Pt(780, 620), newAgyPanelApp(dk.env)); err != nil {
		_ = dk.m.SetOverlay(context.Background(), "Agy", []string{"", "  " + err.Error()})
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
	if !th.Tiling { // fallback size: half the screen, leaving room for a second window
		availW = max(1, (sz.X-2*th.GapsOut-2*th.GapsIn)/2-2*th.BorderW)
	}
	w, h := max(1, availW), max(1, availH)
	title := name + " · sh"
	if cmd != "" {
		title = name + " · " + cmd
	}
	win, err := dk.m.NewHalfWindowOn(ctx, title, w, h, ws)
	if err != nil {
		return err
	}
	wb := win.Bounds()
	cols := max(20, (wb.Dx()-2*pad)/cw)
	rows := max(5, (wb.Dy()-2*pad)/ch)
	screen := vt.New(cols, rows)
	t := &terminal{p: p, in: make(chan byte, 1024), win: win, screen: screen}
	tt := tty.NewFor(p, t.in, screen, true)
	tt.SetSize(cols, rows)
	env := dk.env
	env.TTY, env.Out, env.In = tt, nil, nil
	env.desk = dk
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
	var drawn time.Time // when the last frame began
	back := 0
	lastWrites := screen.Writes()
	tp := termPaint{dk: dk, curY: -1}
	title := ""
	var (
		ptrCell   image.Point
		selA      image.Point
		selB      image.Point
		selecting bool
		hasSel    bool
		ptrAt     image.Point // the pointer, in pixels; where it was pressed
		pressAt   image.Point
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
			back = 0
		}
		var damage image.Rectangle
		sa, sb := normSel()
		tp.st, tp.pix, tp.stride = st, pix, stride
		screen.View(back, func(s vt.Screen) { damage = tp.draw(s, hasSel, sa, sb) })
		if !damage.Empty() {
			drawn = time.Now()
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
			back = 0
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
				ptrAt = image.Pt(int(e.X), int(e.Y))
				ptrCell = image.Pt(max(0, (int(e.X)-pad)/cw), max(0, (int(e.Y)-pad)/max(1, ch)))
				if selecting {
					if ptrCell != selB && (hasSel || dragged(pressAt, ptrAt, st.scale)) {
						selB = ptrCell
						hasSel = selA != selB
						screen.Invalidate()
					}
				}
			case input.Button:
				if e.Code == 1 && e.Down {
					dk.popup("Terminal", terminalMenu, nil)
				}
				if e.Code == 0 {
					if e.Down {
						selecting = true
						pressAt = ptrAt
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
		// A key's echo after a quiet moment shows at once.
		if wait := frame - time.Since(drawn); wait > 0 {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return
			}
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

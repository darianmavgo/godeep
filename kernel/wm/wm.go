// Package wm is a compositor: windows that client processes draw into with
// the CPU, stacked on one gpu.Display, with title bars, a pointer,
// click-to-focus and drag-to-move. Key events go to the focused window,
// pointer events to the window under the pointer.
//
// One goroutine (Run) owns the scene, like a driver owns its device; the
// methods hand it work over a channel. A Window is a gpu.Surface: the
// client draws into Pix and calls Present, which copies the damaged part
// into the compositor's copy before returning, so the client can go on
// drawing while the screen is composed. A window goes away with the ctx it
// was created with (its process ended).
//
// The look is a Theme: Classic (flat, bitmap title font: the `wm` demo
// and its checks) or Night (anti-aliased fonts, a [x] close button,
// shadows, a gradient: the desktop). The close button only asks: the
// window's CloseRequests channel fires, and its owner decides (the
// desktop kills the terminal's process, which closes the window).
package wm

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/image/font/basicfont"

	"godeep/kernel/font"
	"godeep/kernel/gpu"
	"godeep/kernel/input"
	"godeep/pkg/ca"
	"godeep/pkg/compositor"
)

// Classic layout, pixels.
const (
	TitleH = 18 // title bar height
	Border = 1

	// BaseFontSize is the shared logical font size (in dp/sp at 1x scale and
	// 100% text size) of Gio apps and terminals, so their text scales together.
	BaseFontSize = 14.0

	// ChromeBaseFontSize is the compact logical font size (in dp at 1x scale)
	// for window title bars and the top menu bar, matching macOS's ~13pt chrome.
	ChromeBaseFontSize = 12.5
)

// ScaledFontSize returns the pixel font size for base logical pixels at
// display scale and text size percentage (defaulting to BaseFontSize, 1, 100).
func ScaledFontSize(base float64, scale, text int) float64 {
	if base <= 0 {
		base = BaseFontSize
	}
	if scale < 1 {
		scale = 1
	}
	if text < 1 {
		text = 100
	}
	return base * float64(scale) * float64(text) / 100
}

// ChromeFontSize returns the pixel font size for window title bars and the top
// menu bar. It uses ChromeBaseFontSize and scales gently with text% (clamped to
// 80%–125%) so large terminal/app text settings never bloat title bars.
func ChromeFontSize(scale, text int) float64 {
	if scale < 1 {
		scale = 1
	}
	if text < 1 {
		text = 100
	}
	eff := 100 + (text-100)/2
	if eff < 80 {
		eff = 80
	} else if eff > 125 {
		eff = 125
	}
	return ChromeBaseFontSize * float64(scale) * float64(eff) / 100
}

// Classic colors.
var (
	Background = color.RGBA{0x2b, 0x3a, 0x4a, 0xff}
	TitleFocus = color.RGBA{0x3d, 0x7e, 0xd8, 0xff}
	TitleIdle  = color.RGBA{0x6a, 0x70, 0x78, 0xff}
	TitleText  = color.RGBA{0xff, 0xff, 0xff, 0xff}
	BorderCol  = color.RGBA{0x10, 0x14, 0x1c, 0xff}
)

// Theme is the compositor's look.
type Theme struct {
	Background, Background2   color.RGBA // top and bottom of the desktop (a gradient if they differ)
	TitleFocus, TitleIdle     color.RGBA
	TextFocus, TextIdle       color.RGBA
	BorderFocus, BorderIdle   color.RGBA
	BorderFocus2              color.RGBA // optional second color for active border gradient
	Close, CloseHover, CloseX color.RGBA // the close button and its ×
	Shadow                    color.RGBA
	TitleH, BorderW           int
	ShadowOff                 int        // shadow offset; 0: none
	CloseButton               bool       // draw [x] (CloseRequests)
	Font                      *font.Face // title text; nil: the 7x13 bitmap font
	Big                       *font.Face // a menu's title (BigSize times Font's size); nil: Font
	Hint                      string     // text at the bottom of the desktop
	HintColor                 color.RGBA
	Wallpaper                 string // picture name: built in (godeep_wallpaper_ocean.webp, godeep_isometric.webp, mars-sunrise), or WallpaperImage's; empty paints Background
	WallpaperFit              string // "", "cover", "contain", "center" (50% contain); "" uses center for isometric and cover for others
	// BarFont and BarFontBold, if set, are a TrueType font the GDL bar
	// sets its text in, like Omarchy's bar in the terminal font (a Nerd
	// Font there, so the tray can show icons; BarIcons).
	BarFont, BarFontBold []byte
	WallpaperImage       image.Image // a decoded picture (from godeep.db), scaled to cover the screen; nil: Wallpaper is built in
	Scale                int         // pointer size (1, or 2 on HiDPI)
	Gap                  int         // cascade step for new windows

	// Omarchy / Waybar & Hyprland-style tiling extensions (zero = disabled).
	ShowBar      bool
	TopBarH      int
	BarBG        color.RGBA
	BarBorder    color.RGBA
	BarFG        color.RGBA
	BarAccent    color.RGBA
	BarAccent2   color.RGBA
	BarMuted     color.RGBA
	Tiling       bool
	GapsIn       int
	GapsOut      int
	ContentBG    color.RGBA // fill behind window content when tiled slot > surface
	CornerRadius int        // window outline; 0 draws square
	ButtonsLeft  bool       // close, minimize and zoom at the left of the title bar, as on macOS (with CloseButton)
	BarAlert     color.RGBA // tray text that needs attention (Wi-Fi down, low battery)
}

// Classic is the original look (the wm demo; check-wm's pixels).
var Classic = Theme{Background: Background, Background2: Background, TitleFocus: TitleFocus, TitleIdle: TitleIdle,
	TextFocus: TitleText, TextIdle: TitleText, BorderFocus: BorderCol, BorderIdle: BorderCol,
	TitleH: TitleH, BorderW: Border, Scale: 1, Gap: 40}

// Night is a dark theme after Tokyo Night, for the desktop, scaled for
// HiDPI screens (scale 2 on the Mac's 3456x2234).
func Night(scale int) (Theme, error) {
	scale = max(1, scale)
	f, err := font.UI(ScaledFontSize(BaseFontSize, scale, 100))
	if err != nil {
		return Theme{}, err
	}
	return Theme{
		Background: color.RGBA{0x1f, 0x23, 0x35, 0xff}, Background2: color.RGBA{0x10, 0x11, 0x1a, 0xff},
		TitleFocus: color.RGBA{0x24, 0x28, 0x3b, 0xff}, TitleIdle: color.RGBA{0x16, 0x16, 0x1e, 0xff},
		TextFocus: color.RGBA{0xc0, 0xca, 0xf5, 0xff}, TextIdle: color.RGBA{0x56, 0x5f, 0x89, 0xff},
		BorderFocus: color.RGBA{0x7a, 0xa2, 0xf7, 0xff}, BorderIdle: color.RGBA{0x29, 0x2e, 0x42, 0xff},
		Close: color.RGBA{0xf7, 0x76, 0x8e, 0xff}, CloseHover: color.RGBA{0xff, 0x9e, 0xb0, 0xff},
		CloseX: color.RGBA{0x1a, 0x1b, 0x26, 0xff}, Shadow: color.RGBA{0x08, 0x09, 0x0e, 0xff},
		TitleH: 28 * scale, BorderW: scale, ShadowOff: 6 * scale, CloseButton: true, Font: f,
		HintColor: color.RGBA{0x41, 0x48, 0x68, 0xff}, Scale: scale, Gap: 36 * scale,
	}, nil
}

// Options configure a Manager.
type Options struct {
	Theme Theme
	// Keys, if set, sees every key event first, on the compositor's
	// goroutine; returning true keeps it from the focused window. It must
	// not call the Manager (that would deadlock): signal another goroutine.
	Keys func(input.Event) bool
	// Desktop, if set, is called (on the compositor's goroutine) with the
	// point of a left click on the empty desktop. Same rule as Keys.
	Desktop func(image.Point)
	// BarMenu, if set, is called (on the compositor's goroutine) with a
	// menu's id when its place in the bar is clicked, or pointed at while
	// another of the bar's menus is open. Same rule as Keys.
	BarMenu func(id string)
	// BarAction, if set, runs a bar document's "do ACTION". Same rule as Keys.
	BarAction func(action string)
	// AppName, if set, names the app a window title belongs to, for the
	// bar ("" is the empty desktop). Same rule as Keys.
	AppName func(title string) string
	// BarPill, if set, is called (on the compositor's goroutine) with a tray
	// pill's id when that pill is clicked. Same rule as Keys.
	BarPill func(id string)
	// Status, if set, is called on the compositor's goroutine while the bar
	// is drawn. It must return promptly and must not call the Manager.
	Status func() BarStatus
	// OverlayClick, if set, is called (on the compositor's goroutine) when an
	// open overlay is clicked: line is the 0-based index into overlayLines, or
	// -1 if the click landed outside the overlay box. Same rule as Keys.
	OverlayClick func(line int)
	// RightClick, if set, is called (on the compositor's goroutine) when the
	// right button goes down on the empty desktop (w nil) or on a window's
	// title bar, at p on the screen; returning true keeps the click from
	// the window. A right click in a window's content always goes to the
	// window, which may ask for a menu itself (Menu.Here). Same rule as Keys.
	RightClick func(w *Window, p image.Point) bool
	// ToastClick, if set, is called (on the compositor's goroutine) when a
	// notice is clicked: open, or put away with another button. Same rule
	// as Keys.
	ToastClick func(id int64, open bool)
	// SwitcherClick, if set, is called (on the compositor's goroutine) when the
	// Cmd+Tab app switcher HUD is clicked (idx >= 0 for a tile, -1 outside).
	SwitcherClick func(idx int)
	// ZoomMenu, if set, is called (on the compositor's goroutine) when hovering
	// or right-clicking the green zoom button on a floating window.
	ZoomMenu func(w *Window, anchor image.Point)
	// DockClick, if set, is called (on the compositor's goroutine) when a Dock
	// icon is clicked.
	DockClick func(item DockItem, rightClick bool)
	// DockTrashDrop, if set, is called (on the compositor's goroutine) when
	// files are dropped onto the Dock's Trash icon.
	DockTrashDrop func(paths []string)
	// FocusChanged, if set, is called (on the compositor's goroutine) when the
	// focused application name changes.
	FocusChanged func(app string)
	// HotCorner, if set, is called (on the compositor's goroutine) with the
	// configured action string after dwelling in a screen corner.
	HotCorner func(action string)
	// Now returns the current wall-clock time for the top bar (nil: time.Now).
	Now func() time.Time
}

// ErrClosed is returned once the compositor has stopped.
var ErrClosed = errors.New("wm: compositor stopped")

// Manager is the compositor.
type Manager struct {
	d    gpu.Display
	opt  Options
	th   *Theme
	req  chan func()
	done chan struct{}

	// owned by Run's goroutine
	screen      gpu.Surface
	size        image.Point
	wins        []*Window // bottom to top
	focus       *Window
	repeats     uint16 // the key held down in focus, which may repeat there
	focusAtomic atomic.Pointer[Window]
	ptr         image.Point
	ptrOn       bool
	shape       Pointer // the one the pointer has now
	ptrDirty    bool    // the software cursor moved or has not been stamped yet
	// Software cursor: the scene pixels under the arrow, so a move puts
	// them back and draws the arrow again instead of repainting every
	// window the arrow crossed. ptrBox is the rectangle ptrUnder covers.
	ptrSaved bool
	ptrBox   image.Rectangle
	ptrUnder []byte
	// Relative motion summed from Input (another goroutine) until Run
	// applies it. Counts are already device pixels (scalePointer).
	motMu     sync.Mutex
	motDX     int32
	wheelX    int // scroll left over from whole clicks, in percent of one
	wheelY    int
	tune      PointerTuning
	motDY     int32
	pxScale   atomic.Int32 // theme scale, for Input's goroutine
	sceneSnap *ca.RenderNode
	// The display's hardware pointer (gpu.Cursor), set up at the first
	// pointer motion; nil: the arrow is drawn into the screen instead.
	hwCursor gpu.Cursor
	hwScale  int  // the scale its image was made at (0: not set up)
	hwShown  bool // it shows the pointer now; not while that is on the monitor
	hwTried  bool // set up was tried at this scale and screen
	drag     *Window
	dragOff  image.Point
	press    titlePress // the last press on a title bar (resize.go)
	hover    *Window    // its close button is under the pointer
	next     int        // cascade position for new windows
	damage   image.Rectangle
	drawn    gpu.Areas // what windows have drawn, damage too
	ctx      context.Context

	// Core Animation layer tree & compositor (owned by Run's goroutine).
	caTree                      *ca.Tree
	sceneLayer                  *ca.Layer
	comp                        *compositor.Compositor
	compCancel                  context.CancelFunc // ends the compositor's surface
	frames, drawing, presenting atomic.Int64       // FrameTimes

	lastPlan compositor.PlanStats

	// Omarchy workspaces, tiling, and overlay state (owned by Run's goroutine).
	ws            int // active workspace 1..10
	prevWS        int
	splitVertical bool
	masterRatio   float64
	gapsOff       bool
	overlayTitle  string
	overlayLines  []string
	overlayHot    []bool       // the lines a click does something on; nil: not known
	overlayOver   int          // the one under the pointer, or -1
	overlayMenu   *menuList    // the open menu when it is a list of items (menulist.go)
	overlayAnchor string       // the bar command whose place the menu hangs from; "": centered
	barAsked      string       // the menu the bar last asked for
	barReveal     bool         // top-edge pointer reveal of menu bar while focused window is true fullscreen
	logo          *image.NRGBA // barLogo's cache
	wallName      string
	wallFit       string
	wallImg       image.Image
	wallSize      image.Point
	wallBG1       color.RGBA
	wallBG2       color.RGBA
	wallPix       []byte // BGRX, one full screen of Wallpaper
	wallStride    int

	// Dwindle is the tiled layout. masterWS selects master-and-stack for
	// that workspace. flipNext inverts the direction of the next split.
	// Run's goroutine owns all of it.
	masterWS    [10]bool
	droots      [10]*tileNode
	flipNext    bool
	splitTarget *Window
	gaps        []liveGap
	gapDrag     gapDrag
	sw          swipe
	tap         input.TapDetector

	gdlBar // the bar drawn from a gdl document (gdlbar.go)

	outputs             // the second monitor (outputs.go)
	toasts  toastState  // notices at the top right (toast.go)
	level   levelState  // what a volume or brightness key has set (level.go)
	pick    pickState   // choosing a part of the screen (pick.go)
	over    overview    // every window at once (overview.go)
	dnd     dndState    // something dragged between windows (dnd.go)
	dndAt   image.Point // where its label was drawn last
	filter  compositor.Filter
	modal   atomic.Bool // pick or overview takes the keyboard
	button  bool        // the left button is down
	sizing        sizing        // a window being resized by its edge (resize.go)
	switcher      switcherState // Cmd+Tab app switcher HUD (switcher.go)
	switcherOn    atomic.Bool
	snapOK        bool
	snapMode      TileMode
	snapRect      image.Rectangle
	mods          byte // last seen modifier bitmask (for Option-click zoom & glyphs)
	hoverBtnWin   *Window
	hoverBtnIdx   int // -1 when not hovering a leftButton cluster
	zoomMenuFired bool
	zoomTimer     *time.Timer
	dock           dockState
	lastFocusApp   string
	gest           gestureTracker
	desktopShown   bool
	desktopHidden  []*Window
	hotCorners     HotCorners
	hotCornerIdx   int
	hotCornerFired bool
	hotCornerTimer *time.Timer
}

// New returns a compositor for d with the Classic theme; Run starts it.
func New(d gpu.Display) *Manager { return NewWith(d, Options{Theme: Classic}) }

// NewWith returns a compositor for d with options.
func NewWith(d gpu.Display, opt Options) *Manager {
	m := &Manager{
		d:           d,
		opt:         opt,
		req:         make(chan func(), 64),
		done:        make(chan struct{}),
		ws:          1,
		prevWS:      1,
		hoverBtnIdx:  -1,
		hotCornerIdx: -1,
		dock:         dockState{hover: -1},
		masterRatio:  0.5,
	}
	m.th = &m.opt.Theme
	if m.th.ShowBar {
		m.barDoc, _ = Doc(DefaultBar)
	}
	if m.th.Scale < 1 {
		m.th.Scale = 1
	}
	m.fitNotch()
	m.pxScale.Store(int32(m.th.Scale))
	if m.th.Gap == 0 {
		m.th.Gap = 40
	}
	return m
}

// Theme is the compositor's theme.
func (m *Manager) Theme() Theme { return *m.th }

// CATree returns the Core Animation layer tree backing this Manager (nil before Run).
func (m *Manager) CATree() *ca.Tree { return m.caTree }

// LastPlanStats returns the compositor plane plan stats from the most recent frame.
func (m *Manager) LastPlanStats() compositor.PlanStats { return m.lastPlan }

// sceneSurface is an offscreen BGRX gpu.Surface backed by a linear byte slice
// so wm can render into it and hand it to pkg/ca + pkg/compositor.
type sceneSurface struct {
	size   image.Point
	stride int
	pix    []byte
}

func newSceneSurface(size image.Point) *sceneSurface {
	stride := size.X * 4
	return &sceneSurface{size: size, stride: stride, pix: make([]byte, stride*size.Y)}
}

func (s *sceneSurface) Bounds() image.Rectangle                        { return image.Rect(0, 0, s.size.X, s.size.Y) }
func (s *sceneSurface) Stride() int                                    { return s.stride }
func (s *sceneSurface) Pix() []byte                                    { return s.pix }
func (s *sceneSurface) Present(context.Context, image.Rectangle) error { return nil }
func (s *sceneSurface) Close() error                                   { return nil }

// Run shows the desktop and composes until ctx ends. A display whose size
// can change (gpu.Resizer: Parallels' virtio-gpu following its window) is
// followed: the screen is rebuilt at the new size and windows retiled.
func (m *Manager) Run(ctx context.Context) error {
	defer close(m.done)
	m.ctx = ctx
	if err := m.setupScreen(ctx); err != nil {
		return err
	}
	defer func() {
		if m.zoomTimer != nil {
			m.zoomTimer.Stop()
			m.zoomTimer = nil
		}
		if m.hotCornerTimer != nil {
			m.hotCornerTimer.Stop()
			m.hotCornerTimer = nil
		}
		m.comp.Close()
		m.compCancel()
	}()
	var resized <-chan image.Point
	if r, ok := m.d.(gpu.Resizer); ok {
		resized = r.Watch(ctx)
	}
	m.ptr = m.size.Div(2)
	m.flush()
	for {
		var zoomCh, hotCh <-chan time.Time
		if m.zoomTimer != nil {
			zoomCh = m.zoomTimer.C
		}
		if m.hotCornerTimer != nil {
			hotCh = m.hotCornerTimer.C
		}
		select {
		case <-ctx.Done():
			return nil
		case <-hotCh:
			m.hotCornerTimer = nil
			if m.hotCornerIdx >= 0 && !m.hotCornerFired &&
				m.drag == nil && m.sizing.win == nil &&
				m.overlayTitle == "" && !m.over.on && !m.pick.on && !m.switcher.on {
				if act := m.hotCorners.Action(m.hotCornerIdx); act != "" && m.opt.HotCorner != nil {
					m.hotCornerFired = true
					m.opt.HotCorner(act)
				}
			}
			m.flush()
		case <-zoomCh:
			m.zoomTimer = nil
			if m.hoverBtnWin != nil && m.hoverBtnIdx == 2 && !m.zoomMenuFired &&
				!m.hoverBtnWin.closed && m.drag == nil && m.sizing.win == nil &&
				m.overlayTitle == "" && !m.over.on && !m.pick.on && !m.switcher.on && m.opt.ZoomMenu != nil {
				m.zoomMenuFired = true
				b := m.hoverBtnWin.leftButton(2)
				m.opt.ZoomMenu(m.hoverBtnWin, image.Pt(b.Min.X, b.Max.Y+4*m.th.Scale))
			}
			m.flush()
		case <-resized:
			if err := m.setupScreen(ctx); err != nil {
				return err
			}
			m.screenResized()
			m.flush()
		case f := <-m.req:
			f()
			// take whatever else is queued before composing
			for more := true; more; {
				select {
				case f := <-m.req:
					f()
				default:
					more = false
				}
			}
			m.flush()
		}
	}
}

// setupScreen (re)builds the scene, layer tree and compositor at the
// display's current size. A rebuild shows the new frame before the old
// one's surface goes, so the screen never blanks.
func (m *Manager) setupScreen(ctx context.Context) error {
	size := m.d.Size()
	cctx, cancel := context.WithCancel(ctx)
	backend, err := compositor.NewGPUDisplayBackend(cctx, m.d)
	if err != nil {
		cancel()
		return err
	}
	if m.comp != nil {
		m.comp.Close()
		m.compCancel() // frees the old surface
	}
	m.comp, m.compCancel, m.backend = compositor.New(backend, nil), cancel, backend
	m.size = size
	m.filterTo(backend)
	m.fitNotch()
	m.newScene()
	return nil
}

// newScene makes the picture everything is drawn into: the panel's, with
// the second monitor's to its right.
func (m *Manager) newScene() {
	size := m.size
	if m.mon != nil {
		m.mon.rect = image.Rectangle{Max: m.mon.size}.Add(image.Pt(m.size.X, 0))
		size = image.Pt(m.mon.rect.Max.X, max(size.Y, m.mon.rect.Max.Y))
	}
	s := newSceneSurface(size)
	m.screen, m.ptrSaved = s, false
	m.sceneLayer = ca.NewLayer("desktop.scene", s.Bounds())
	m.sceneLayer.Pixels = s.Pix()
	m.sceneLayer.Stride = s.Stride()
	m.caTree = ca.NewTree(m.sceneLayer)
	m.sceneSnap = nil
	m.damage = s.Bounds()
}

// screenResized fits the scene to a new screen size: the pointer and
// floating windows stay on it, tiled windows get new slots (and their
// clients a Resizes notice).
func (m *Manager) screenResized() {
	m.ptr = m.onScreen(m.ptr)
	for _, w := range m.wins {
		if !w.floating || !w.slot.Empty() {
			continue
		}
		m.keepOn(w, m.workRect(w.ws))
	}
	if m.th.Tiling {
		m.retile()
	}
	m.damage = m.all()
}

// Size is the screen's size: the display's preferred size (it follows a
// resizable display).
func (m *Manager) Size() image.Point { return m.d.Size() }

// do runs f on the compositor's goroutine and waits for it.
func (m *Manager) do(ctx context.Context, f func()) error {
	ack := make(chan struct{})
	select {
	case m.req <- func() { f(); close(ack) }:
	case <-m.done:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-ack:
		return nil
	case <-m.done:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Input hands the compositor one event from an input device. It doesn't
// block: events beyond what the queue holds are dropped. Relative motion
// is not: the counts are summed and applied on the next frame, so a slow
// compose loses no travel and still draws the arrow once.
func (m *Manager) Input(e input.Event) {
	switch e.Kind {
	case input.Motion:
		dx, dy := scalePointer(e.DX, e.DY, m.pointerScale())
		m.motMu.Lock()
		dx, dy = m.tune.move(dx, dy)
		m.motDX += int32(dx)
		m.motDY += int32(dy)
		m.motMu.Unlock()
		e.DX, e.DY = 0, 0
	case input.Wheel:
		m.motMu.Lock()
		e.DX, e.DY = m.scroll(e.DX, e.DY)
		m.motMu.Unlock()
		if e.DX == 0 && e.DY == 0 {
			return
		}
	}
	select {
	case m.req <- func() { m.handle(e) }:
	default:
	}
}

// PointerTuning is how the person wants the pointer and the wheel. The
// zero value changes nothing.
type PointerTuning struct {
	Speed        int  // percent of the usual (0: 100)
	Scroll       int  // percent of the usual (0: 100)
	Natural      bool // the content follows the fingers
	NoTapToClick bool // disables trackpad tap-to-click (enabled by default)
}

func (m *Manager) tapDisabled() bool {
	m.motMu.Lock()
	off := m.tune.NoTapToClick
	m.motMu.Unlock()
	return off
}

// SetPointer changes it, from any goroutine.
func (m *Manager) SetPointer(t PointerTuning) {
	m.motMu.Lock()
	defer m.motMu.Unlock()
	if t != m.tune {
		m.tune, m.wheelX, m.wheelY = t, 0, 0
	}
}

// move applies the speed. A report that moved at all still moves.
func (t PointerTuning) move(dx, dy int) (int, int) {
	if t.Speed <= 0 || t.Speed == 100 {
		return dx, dy
	}
	f := func(d int) int {
		switch v := d * t.Speed / 100; {
		case v == 0 && d > 0:
			return 1
		case v == 0 && d < 0:
			return -1
		default:
			return v
		}
	}
	return f(dx), f(dy)
}

// scroll applies speed and direction to wheel clicks (motMu held).
func (m *Manager) scroll(dx, dy int32) (int32, int32) {
	if m.tune.Natural {
		dx, dy = -dx, -dy
	}
	if p := m.tune.Scroll; p > 0 && p != 100 {
		m.wheelX += int(dx) * p
		m.wheelY += int(dy) * p
		dx, dy = int32(m.wheelX/100), int32(m.wheelY/100)
		m.wheelX -= int(dx) * 100
		m.wheelY -= int(dy) * 100
	}
	return dx, dy
}

// pointerScale is the theme's device pixels per point.
func (m *Manager) pointerScale() int {
	if s := int(m.pxScale.Load()); s > 0 {
		return s
	}
	return 1
}

// takeMotion returns pending pointer pixels and clears them.
func (m *Manager) takeMotion(dx, dy int32) (int32, int32) {
	m.motMu.Lock()
	dx += m.motDX
	dy += m.motDY
	m.motDX, m.motDY = 0, 0
	m.motMu.Unlock()
	return dx, dy
}

// scalePointer turns one report's counts into device pixels. One count is
// one point (scale pixels) so a Retina panel is not half speed. A faster
// report accelerates: a flick crosses the screen, a slow move stays precise.
func scalePointer(dx, dy int32, scale int) (int, int) {
	if scale < 1 {
		scale = 1
	}
	ax, ay := dx, dy
	if ax < 0 {
		ax = -ax
	}
	if ay < 0 {
		ay = -ay
	}
	mag := ax
	if ay > mag {
		mag = ay
	}
	g := scale
	switch {
	case mag >= 30:
		g = scale * 4
	case mag >= 12:
		g = scale * 2
	}
	return int(dx) * g, int(dy) * g
}

// Focused is the window with the keyboard focus (nil: none).
func (m *Manager) Focused(ctx context.Context) *Window {
	var w *Window
	m.do(ctx, func() { w = m.focus })
	return w
}

// FocusedNow returns the latest focused window lock-free (safe to call from
// wm.Options.Keys on the compositor's goroutine without deadlocking m.do).
func (m *Manager) FocusedNow() *Window {
	return m.focusAtomic.Load()
}

// MissionWin is one open window for the F3 window list.
type MissionWin struct {
	Title string
	WS    int
}

// Mission lists open windows, focused first in the title with a star.
func (m *Manager) Mission(ctx context.Context) []MissionWin {
	var out []MissionWin
	_ = m.do(ctx, func() {
		for _, w := range m.wins {
			if w.closed {
				continue
			}
			title := w.title
			if w == m.focus {
				title = "* " + title
			}
			out = append(out, MissionWin{Title: title, WS: w.ws})
		}
	})
	return out
}

// Show brings w to the front with the keyboard: out of hiding, and its
// workspace with it.
func (m *Manager) Show(ctx context.Context, w *Window) error {
	if w == nil {
		return nil
	}
	return m.do(ctx, func() {
		if w.closed {
			return
		}
		w.hidden = false
		if !w.sticky {
			m.switchWorkspace(w.ws)
		}
		m.raise(w)
		m.setFocus(w)
		if m.th.Tiling {
			m.retile()
		}
		m.damage = m.all()
	})
}

// FocusMission focuses the nth open window and switches to its workspace.
func (m *Manager) FocusMission(ctx context.Context, n int) error {
	if n < 0 {
		return nil
	}
	return m.do(ctx, func() {
		i := 0
		for _, w := range m.wins {
			if w.closed {
				continue
			}
			if i == n {
				if w.ws >= 1 && w.ws != m.ws {
					m.switchWorkspace(w.ws)
				}
				m.raise(w)
				m.setFocus(w)
				return
			}
			i++
		}
	})
}

// TileMode selects a window placement preset (Apple window tiling shortcuts).
type TileMode int

const (
	TileLeft TileMode = iota
	TileRight
	TileCenter
	TileTop
	TileRestore
	TileTopLeft
	TileTopRight
	TileBottomLeft
	TileBottomRight
	TileTopHalf
	TileBottomHalf
)

// CycleFocus cycles focus forward (dir >= 0) or backward (dir < 0) through
// open windows, unhiding the target if it was minimized/hidden.
func (m *Manager) CycleFocus(ctx context.Context, dir int) error {
	return m.do(ctx, func() {
		n := len(m.wins)
		for n > 0 && m.wins[n-1].over.on {
			n-- // those stay where they are
		}
		if n == 0 {
			return
		}
		var target *Window
		if n == 1 {
			target = m.wins[0]
		} else if dir >= 0 {
			target = m.wins[0]
		} else {
			top := m.wins[n-1]
			copy(m.wins[1:], m.wins[:n-1])
			m.wins[0] = top
			target = m.wins[n-1]
		}
		if target.hidden {
			target.hidden = false
		}
		if target.ws != 0 && target.ws != m.ws {
			m.ws = target.ws
		}
		m.raise(target)
		m.setFocus(target)
		m.damage = m.all()
	})
}

// Minimize hides win (Cmd+M / Cmd+H) and focuses the topmost remaining visible window.
func (m *Manager) Minimize(ctx context.Context, win *Window) error {
	if win == nil {
		return nil
	}
	return m.do(ctx, func() { m.minimize(win) })
}

func (m *Manager) minimize(win *Window) {
	if win.closed || win.hidden {
		return
	}
	m.damage = m.damage.Union(win.outer())
	win.hidden = true
	if m.focus == win {
		m.setFocus(m.topOn(win.ws))
	}
	if m.th.Tiling {
		m.retile()
	}
}

// HideOthers hides every window except keep (Option+Cmd+H).
func (m *Manager) HideOthers(ctx context.Context, keep *Window) error {
	return m.do(ctx, func() {
		for _, w := range m.wins {
			if w == keep || w.hidden {
				continue
			}
			m.damage = m.damage.Union(w.outer())
			w.hidden = true
		}
		if keep != nil && !keep.closed {
			keep.hidden = false
			m.raise(keep)
			m.setFocus(keep)
			m.damage = m.damage.Union(keep.outer())
		}
	})
}

// RestoreAll unhides all minimized/hidden windows (Shift+Cmd+M).
func (m *Manager) RestoreAll(ctx context.Context) error {
	return m.do(ctx, func() {
		var top *Window
		for _, w := range m.wins {
			if w.hidden {
				w.hidden = false
				m.damage = m.damage.Union(w.outer())
			}
			top = w
		}
		if m.focus == nil && top != nil {
			m.setFocus(top)
		}
	})
}

// Tile repositions win according to mode (Ctrl+Cmd+Arrows / Ctrl+Cmd+C / Ctrl+Cmd+F).
func (m *Manager) Tile(ctx context.Context, win *Window, mode TileMode) error {
	if win == nil {
		return nil
	}
	return m.do(ctx, func() {
		if win.closed {
			return
		}
		win.hidden = false
		if !win.floating && m.th.Tiling {
			win.floating = true
			win.slot = image.Rectangle{}
			win.fullscreen = 0
			m.retile()
		}
		if !m.th.Tiling {
			m.tileFloating(win, mode)
			return
		}
		m.damage = m.damage.Union(win.outer())
		tb := m.th.TitleH
		bd := m.th.BorderW
		pad := 16 * m.th.Scale
		work := m.workRect(win.ws)
		center := image.Pt(work.Min.X+(work.Dx()-win.w)/2, work.Min.Y+(work.Dy()-win.h)/2)
		top := work.Min.Y + pad + tb + bd
		var dst image.Point
		switch mode {
		case TileRestore:
			if win.hasSaved {
				dst = win.savedAt
				win.hasSaved = false
			} else {
				dst = center
			}
		case TileLeft:
			if !win.hasSaved {
				win.savedAt, win.hasSaved = win.at, true
			}
			dst = image.Pt(work.Min.X+pad+bd, top)
		case TileRight:
			if !win.hasSaved {
				win.savedAt, win.hasSaved = win.at, true
			}
			dst = image.Pt(work.Max.X-win.w-pad-bd, top)
		case TileCenter:
			if !win.hasSaved {
				win.savedAt, win.hasSaved = win.at, true
			}
			dst = center
		case TileTop:
			if win.hasSaved && win.at.Y == top && win.at.X == center.X {
				dst = win.savedAt
				win.hasSaved = false
			} else {
				if !win.hasSaved {
					win.savedAt, win.hasSaved = win.at, true
				}
				dst = image.Pt(center.X, top)
			}
		}
		dst.X = max(dst.X, work.Min.X+bd)
		dst.Y = max(dst.Y, work.Min.Y+tb+bd)
		win.at = dst
		m.raise(win)
		m.setFocus(win)
		m.damage = m.damage.Union(win.outer())
	})
}

// Window is a client's window (a gpu.Surface).
type Window struct {
	m           *Manager
	title       string
	titleAtomic atomic.Pointer[string]
	w, h        int
	over        onTop
	pix         []byte // the client's
	shown       []byte // the compositor's copy
	at          image.Point
	savedAt     image.Point
	hasSaved    bool
	hidden      bool
	pointer     Pointer         // over its content
	ws          int             // workspace 1..10
	floating    bool            // true = floating; false = tiled (when Theme.Tiling)
	panel       bool            // opened floating: it floats in a tiling layout too
	sticky      bool            // visible on all workspaces
	fullscreen  int             // 0 = normal, 1 = workspace max, 2 = full screen
	slot        image.Rectangle // assigned frame rectangle when tiled/fullscreen/resized
	untiled     image.Rectangle // its frame before it was put in a half of the screen
	unfull      image.Rectangle // a floating window's frame before full screen
	savedFloat  image.Rectangle // floating frame remembered across tiling/floating mode switches
	events      chan input.Event
	closeReq    chan struct{}
	resizeCh    chan image.Point
	drops       chan Drop // dnd.go
	closed      bool
	own         ownBar // ownbar.go
}

// NewWindow opens a w x h window on the current workspace and focuses it;
// it closes when ctx ends.
func (m *Manager) NewWindow(ctx context.Context, title string, w, h int) (*Window, error) {
	return m.NewWindowOn(ctx, title, w, h, 0)
}

type openPlace int

const (
	openDefault openPlace = iota
	openHalf
	openBeside
)

// NewWindowOn opens a window on workspace ws (1..10; 0: the current one).
// On another workspace it neither takes the focus nor moves the current
// workspace's tiles: it is there when you switch to it.
func (m *Manager) NewWindowOn(ctx context.Context, title string, w, h, ws int) (*Window, error) {
	return m.open(ctx, title, w, h, ws, false)
}

// NewHalfWindowOn opens a window sized to one half of the work area in
// floating mode (leaving room beside it for another window), or tiles normally
// when Theme.Tiling is enabled.
func (m *Manager) NewHalfWindowOn(ctx context.Context, title string, w, h, ws int) (*Window, error) {
	return m.openAs(ctx, title, w, h, ws, false, onTop{}, openHalf)
}

// NewWindowBeside opens a window in the unoccupied half of the work area when
// exactly one half is occupied in floating mode; otherwise it uses default
// placement (or tiles normally when Theme.Tiling is enabled).
func (m *Manager) NewWindowBeside(ctx context.Context, title string, w, h int) (*Window, error) {
	return m.openAs(ctx, title, w, h, 0, false, onTop{}, openBeside)
}

// NewFloating opens a window above the tiles, centered, a little higher
// than the middle as macOS places its panels.
func (m *Manager) NewFloating(ctx context.Context, title string, w, h int) (*Window, error) {
	return m.open(ctx, title, w, h, 0, true)
}

func (m *Manager) open(ctx context.Context, title string, w, h, ws int, float bool) (*Window, error) {
	return m.openAs(ctx, title, w, h, ws, float, onTop{}, openDefault)
}

func (m *Manager) openAs(ctx context.Context, title string, w, h, ws int, float bool, ov onTop, place openPlace) (*Window, error) {
	if ws < 0 || ws > 10 {
		return nil, errors.New("wm: bad workspace")
	}
	if w < 1 || h < 1 || w > 8192 || h > 8192 {
		return nil, errors.New("wm: bad window size")
	}
	win := &Window{m: m, title: title, w: w, h: h,
		events: make(chan input.Event, 64), closeReq: make(chan struct{}, 1), resizeCh: make(chan image.Point, 1), drops: make(chan Drop, 1)}
	win.titleAtomic.Store(&title)
	err := m.do(ctx, func() {
		win.ws = m.ws
		if ws != 0 {
			win.ws = ws
		}
		win.floating, win.panel = float || !m.th.Tiling, float
		g := m.th.Gap
		work := m.workRect(win.ws)
		placedHalf := false
		if !float && !ov.on && win.floating && m.size.X > 0 && m.size.Y > 0 {
			switch place {
			case openHalf:
				mode, _, _ := m.pickHalfSide(win.ws)
				slot := snapRectFor(work, mode, m.th.GapsOut, m.th.GapsIn)
				win.w = max(1, min(8192, slot.Dx()-2*m.th.BorderW))
				win.h = max(1, min(8192, slot.Dy()-win.titleH()-2*m.th.BorderW))
				win.at = image.Pt(slot.Min.X+m.th.BorderW, slot.Min.Y+win.titleH()+m.th.BorderW)
				placedHalf = true
			case openBeside:
				mode, leftOcc, rightOcc := m.pickHalfSide(win.ws)
				if leftOcc != rightOcc {
					slot := snapRectFor(work, mode, m.th.GapsOut, m.th.GapsIn)
					win.w = max(1, min(8192, slot.Dx()-2*m.th.BorderW))
					win.h = max(1, min(8192, slot.Dy()-win.titleH()-2*m.th.BorderW))
					win.at = image.Pt(slot.Min.X+m.th.BorderW, slot.Min.Y+win.titleH()+m.th.BorderW)
					placedHalf = true
				}
			}
		}
		if !placedHalf {
			n := m.next % 8
			m.next++
			win.at = work.Min.Add(image.Pt(g+g*n, g+m.th.TitleH+g*n))
			if float {
				m.next--
				win.at = m.centered(win)
				win.at.Y -= max(0, win.at.Y-work.Min.Y) / 3
			}
		}
		// keep it on screen when the screen is small
		if m.size.X > 0 {
			win.at.X = max(work.Min.X+m.th.BorderW, min(win.at.X, work.Max.X-win.w-m.th.BorderW))
			win.at.Y = max(work.Min.Y+m.th.TitleH+m.th.BorderW, min(win.at.Y, work.Max.Y-win.h-m.th.BorderW))
		}
		win.pix = make([]byte, 4*win.w*win.h)
		win.shown = make([]byte, 4*win.w*win.h)
		if ov.on {
			win.over, win.own.on, win.sticky = ov, true, true
			win.at = win.corner(work)
			m.wins = append(m.wins, win)
			m.damage = m.damage.Union(win.outer())
			return
		}
		m.wins = append(m.wins, win)
		m.overLast()
		if win.ws != m.ws {
			m.damageBar() // its workspace number shows it has windows
			return
		}
		prev := m.focus
		if !win.floating {
			m.splitTarget = prev
		}
		m.setFocus(win)
		if m.th.Tiling {
			m.retile()
		} else {
			m.damage = m.damage.Union(win.outer())
		}
		m.damageBar()
	})
	if err != nil {
		return nil, err
	}
	var once sync.Once
	context.AfterFunc(ctx, func() {
		once.Do(func() {
			select {
			case m.req <- func() { m.remove(win) }:
			case <-m.done:
			}
		})
	})
	return win, nil
}

func (w *Window) Bounds() image.Rectangle { return image.Rect(0, 0, w.w, w.h) }
func (w *Window) Pix() []byte             { return w.pix }
func (w *Window) Stride() int             { return 4 * w.w }

// Events are the window's input events: keys while it has the focus,
// pointer events (Absolute with window coordinates, Button, Wheel) while
// the pointer is over it.
func (w *Window) Events() <-chan input.Event { return w.events }

// CloseRequests receives when the close button is clicked. Closing is the
// owner's decision: end the window's ctx.
func (w *Window) CloseRequests() <-chan struct{} { return w.closeReq }

// CloseButton is where the close button is on screen (empty without one).
func (w *Window) CloseButton(ctx context.Context) (image.Rectangle, error) {
	var r image.Rectangle
	err := w.m.do(ctx, func() { r = w.closeBox() })
	return r, err
}

// TitleNow returns the window's latest title lock-free (safe from wm.Options.Keys).
func (w *Window) TitleNow() string {
	if w == nil {
		return ""
	}
	if p := w.titleAtomic.Load(); p != nil {
		return *p
	}
	return ""
}

// SetTitle changes the title bar's text.
func (w *Window) SetTitle(ctx context.Context, title string) error {
	return w.m.do(ctx, func() {
		if w.title != title && !w.closed {
			w.title = title
			t := title
			w.titleAtomic.Store(&t)
			w.m.damage = w.m.damage.Union(w.titleBar())
			if w == w.m.focus {
				w.m.damageBar()
			}
		}
	})
}

// Present shows the damaged part of the window's pixels.
func (w *Window) Present(ctx context.Context, damage image.Rectangle) error {
	return w.PresentAreas(ctx, []image.Rectangle{damage})
}

// PresentAreas shows several damaged parts of the window's pixels at once.
func (w *Window) PresentAreas(ctx context.Context, damage []image.Rectangle) error {
	var areas gpu.Areas
	for _, r := range damage {
		areas.Add(r.Intersect(w.Bounds()))
	}
	if areas.Empty() {
		return nil
	}
	return w.m.do(ctx, func() {
		if w.closed {
			return
		}
		for _, r := range areas.All() {
			o := r.Min.Y*4*w.w + 4*r.Min.X
			gpu.CopyRows(w.shown[o:], 4*w.w, w.pix[o:], 4*w.w, 4*r.Dx(), r.Dy())
		}
		if w.m.over.on {
			w.m.overviewChanged(w)
			return
		}
		for _, r := range areas.All() {
			w.m.drawn.Add(r.Add(w.content().Min))
		}
	})
}

// Position is where the window's contents are on screen (for tests).
func (w *Window) Position() (image.Point, error) {
	var p image.Point
	err := w.m.do(context.Background(), func() { p = w.at })
	return p, err
}

// --- the compositor's goroutine ----------------------------------------

func (w *Window) visible() bool {
	if w.hidden || w.closed {
		return false
	}
	if w.sticky || w.ws == 0 {
		return true
	}
	return w.ws == w.m.ws || w.m.mon != nil && w.ws == w.m.otherWS
}

func (w *Window) content() image.Rectangle {
	if !w.slot.Empty() {
		if w.fullscreen == 2 { // neither border nor title
			return w.slot
		}
		th := w.m.th
		return image.Rect(w.slot.Min.X+th.BorderW, w.slot.Min.Y+th.BorderW+w.titleH(),
			w.slot.Max.X-th.BorderW, w.slot.Max.Y-th.BorderW)
	}
	return image.Rect(0, 0, w.w, w.h).Add(w.at)
}

func (w *Window) titleBar() image.Rectangle {
	if w.fullscreen == 2 {
		return image.Rectangle{}
	}
	c, th := w.content(), w.m.th
	if w.own.on {
		return image.Rect(c.Min.X-th.BorderW, c.Min.Y, c.Max.X+th.BorderW, c.Min.Y+w.own.free.Max.Y)
	}
	return image.Rect(c.Min.X-th.BorderW, c.Min.Y-th.TitleH, c.Max.X+th.BorderW, c.Min.Y)
}

// frame is everything the window covers: border, title bar, contents.
func (w *Window) frame() image.Rectangle {
	if !w.slot.Empty() {
		return w.slot
	}
	c, th := w.content(), w.m.th
	return image.Rect(c.Min.X-th.BorderW, c.Min.Y-w.titleH()-th.BorderW, c.Max.X+th.BorderW, c.Max.Y+th.BorderW)
}

// outer is the frame plus its shadow: what to redraw when the window changes.
func (w *Window) outer() image.Rectangle {
	f := w.frame()
	if o := w.m.th.ShadowOff; o > 0 {
		f.Max = f.Max.Add(image.Pt(o, o))
	}
	return f
}

// closeBox is the close button's square, at the right of the title bar or
// the first of three at its left.
func (w *Window) closeBox() image.Rectangle {
	if !w.m.th.CloseButton || w.fullscreen == 2 || w.over.on {
		return image.Rectangle{}
	}
	if w.m.th.ButtonsLeft {
		return w.leftButton(0)
	}
	t := w.titleBar()
	d := t.Dy() * 5 / 9
	if w.own.on { // no larger than in the desktop's own
		d = min(d, w.m.th.TitleH*5/9)
	}
	x1 := t.Max.X - (t.Dy()-d)/2 - w.m.th.BorderW
	y0 := t.Min.Y + (t.Dy()-d)/2 + w.m.th.BorderW/2
	return image.Rect(x1-d, y0, x1, y0+d)
}

func (m *Manager) remove(win *Window) {
	for i, x := range m.wins {
		if x == win {
			m.wins = append(m.wins[:i], m.wins[i+1:]...)
			break
		}
	}
	win.closed = true
	if m.drag == win {
		m.drag = nil
	}
	if m.hover == win {
		m.hover = nil
	}
	if m.hoverBtnWin == win {
		m.hoverBtnWin = nil
		m.hoverBtnIdx = -1
		if m.zoomTimer != nil {
			m.zoomTimer.Stop()
			m.zoomTimer = nil
		}
	}
	if m.focus == win {
		m.focus = nil
		m.focusAtomic.Store(nil)
		if w := m.topOn(m.ws); w != nil {
			m.setFocus(w)
		}
	}
	m.damage = m.damage.Union(win.outer())
	if m.th.Tiling {
		m.retile()
	}
	m.damageBar()
}

func (m *Manager) setFocus(win *Window) {
	if m.focus != nil {
		m.damage = m.damage.Union(m.focus.frame())
	}
	m.focus = win
	m.focusAtomic.Store(win)
	if win != nil && m.mon != nil && win.ws == m.otherWS && !win.sticky {
		m.activate(!m.onMon)
	}
	if win != nil {
		m.desktopShown = false
		m.desktopHidden = nil
		m.damage = m.damage.Union(win.frame())
	}
	m.damageBar()
	if m.opt.FocusChanged != nil && m.opt.AppName != nil {
		title := ""
		if win != nil && !win.closed {
			title = win.title
		}
		if app := m.opt.AppName(title); app != m.lastFocusApp {
			m.lastFocusApp = app
			m.opt.FocusChanged(app)
		}
	}
}

func (m *Manager) raise(win *Window) {
	for i, x := range m.wins {
		if x == win && i != len(m.wins)-1 {
			m.wins = append(append(m.wins[:i], m.wins[i+1:]...), win)
			m.overLast()
			m.damage = m.damage.Union(win.outer())
			return
		}
	}
}

// under is the topmost visible window whose frame contains p.
func (m *Manager) under(p image.Point) *Window {
	for i := len(m.wins) - 1; i >= 0; i-- {
		if !m.wins[i].visible() {
			continue
		}
		if p.In(m.wins[i].frame()) {
			return m.wins[i]
		}
	}
	return nil
}

func send(w *Window, e input.Event) {
	select {
	case w.events <- e:
	default: // a slow client loses events, the compositor doesn't wait
	}
}

func (m *Manager) movePointer(p image.Point) {
	p = m.onScreen(p)
	if m.hwPointer(p) {
		m.ptr, m.ptrOn = p, true
	} else if !m.ptrOn || p != m.ptr {
		// The arrow is stamped over saved pixels in flush. A move must
		// not damage the band between the old and new spot: that band is
		// a full-screen cache clean on the Mac, and the arrow trails it.
		m.ptr, m.ptrOn, m.ptrDirty = p, true, true
	}
	if m.filter.Zoom > 100 && !p.Eq(m.filter.Center) {
		m.filter.Center = p
		m.filterTo(m.backend)
		m.filterMoved = true
	}
	if m.modalMove(p) {
		return
	}
	if m.sizing.win != nil {
		m.sizeTo(p)
		return
	}
	if m.gapDrag.on {
		r := ratioAlong(m.gapDrag.span, m.gapDrag.topBottom, p)
		switch {
		case m.gapDrag.master && m.masterRatio != r:
			m.masterRatio = r
			m.retile()
		case m.gapDrag.node != nil && m.gapDrag.node.ratio != r:
			m.gapDrag.node.ratio = r
			m.retile()
		}
		return
	}
	if m.drag != nil {
		if m.drag.fullscreen == 1 && !m.dragOut(p) {
			return
		}
		m.damage = m.damage.Union(m.drag.outer())
		to := p.Sub(m.dragOff)
		if !m.drag.over.on {
			minY := m.workRect(m.drag.ws).Min.Y + m.th.BorderW + m.drag.titleH()
			if to.Y < minY {
				to.Y = minY
			}
		}
		if s := m.drag.slot; !s.Empty() { // its client hasn't taken a new size yet
			m.drag.slot = s.Add(to.Sub(m.drag.at))
		}
		m.drag.at = to
		m.damage = m.damage.Union(m.drag.outer())
		if !m.th.Tiling && m.drag.floating && !m.drag.over.on && m.drag.fullscreen == 0 {
			work := m.workRect(m.drag.ws)
			mode, ok := snapModeFor(work, p, m.th.Scale)
			var rect image.Rectangle
			if ok {
				rect = snapRectFor(work, mode, m.th.GapsOut, m.th.GapsIn)
			}
			if ok != m.snapOK || rect != m.snapRect || mode != m.snapMode {
				m.damage = m.damage.Union(m.snapRect).Union(rect)
				m.snapOK, m.snapMode, m.snapRect = ok, mode, rect
			}
		} else if m.snapOK {
			m.damage = m.damage.Union(m.snapRect)
			m.snapOK, m.snapRect = false, image.Rectangle{}
		}
		return
	}
	m.overlayHover(p)
	if m.th.ShowBar && m.focus != nil && m.focus.visible() && m.focus.fullscreen == 2 {
		edge := max(8, 4*m.th.Scale)
		if !m.barReveal && p.Y <= edge && p.X < m.size.X {
			m.barReveal = true
			m.damage = m.damage.Union(image.Rect(0, 0, m.size.X, m.barHeight()))
		} else if m.barReveal && m.overlayTitle == "" && p.Y > m.barHeight() {
			m.barReveal = false
			m.damage = m.damage.Union(image.Rect(0, 0, m.size.X, m.barHeight()))
		}
	} else if m.barReveal {
		m.barReveal = false
	}
	if m.barDoc != nil && m.barVisible() {
		m.gdlBarHover(p)
	}
	m.dockPointerMove(p)
	m.hotCornerMove(p)
	w := m.under(p)
	hover := w
	if w == nil || !p.In(w.closeBox()) {
		hover = nil
	}
	if hover != m.hover {
		for _, x := range []*Window{m.hover, hover} {
			if x != nil {
				m.damage = m.damage.Union(x.closeBox())
			}
		}
		m.hover = hover
	}
	btnWin := w
	btnIdx := -1
	if w != nil && m.th.ButtonsLeft && m.th.CloseButton {
		if cl := w.leftButtonCluster(); p.In(cl) {
			btnIdx = w.leftButtonAt(p)
			if btnIdx < 0 {
				btnIdx = 99 // inside cluster gap: still reveal glyphs on all 3 dots
			}
		} else {
			btnWin = nil
		}
	} else {
		btnWin = nil
	}
	if btnWin != m.hoverBtnWin || btnIdx != m.hoverBtnIdx {
		for _, x := range []*Window{m.hoverBtnWin, btnWin} {
			if x != nil {
				m.damage = m.damage.Union(x.leftButtonCluster())
			}
		}
		m.hoverBtnWin = btnWin
		m.hoverBtnIdx = btnIdx
		m.zoomMenuFired = false
		if m.zoomTimer != nil {
			m.zoomTimer.Stop()
			m.zoomTimer = nil
		}
		if btnWin != nil && btnIdx == 2 && m.opt.ZoomMenu != nil && m.overlayTitle == "" && !m.over.on && !m.pick.on && !m.switcher.on {
			m.zoomTimer = time.NewTimer(350 * time.Millisecond)
		}
	}
	if w != nil && p.In(w.content()) {
		l := p.Sub(w.content().Min)
		send(w, input.Event{Kind: input.Absolute, X: int32(l.X), Y: int32(l.Y)})
	}
}

func (m *Manager) handle(e input.Event) {
	switch e.Kind {
	case input.Absolute:
		m.movePointer(image.Pt(int(e.X)*(m.size.X-1)/input.AbsMax, int(e.Y)*(m.size.Y-1)/input.AbsMax))
	case input.Motion:
		if dx, dy := m.takeMotion(e.DX, e.DY); dx != 0 || dy != 0 {
			var mon image.Rectangle
			if m.mon != nil {
				mon = m.mon.rect
			}
			m.movePointer(cross(m.ptr, image.Pt(int(dx), int(dy)), image.Rectangle{Max: m.size}, mon, m.side))
		}
	case input.Button:
		m.tap.Cancel()
		if e.Code == 0 {
			m.button = e.Down
		}
		if m.modalButton(e) {
			return
		}
		if e.Down && e.Code == 0 && m.barHit(m.ptr) {
			m.gdlBarClick(m.ptr)
			return
		}
		if m.dockClick(e) {
			return
		}
		if e.Down && e.Code == 0 && m.overlayTitle != "" {
			m.handleOverlayClick(m.ptr)
			return
		}
		if e.Down && e.Code == 1 && m.overlayTitle != "" && m.overlayMenu != nil {
			if i := m.overlayMenu.click(m, m.ptr); i != -1 { // on the menu: as a left click
				m.handleOverlayClick(m.ptr)
				return
			}
			m.handleOverlayClick(m.ptr) // outside: it goes, and the click opens what is there
		}
		if !e.Down && m.sizing.win != nil {
			m.endSizing()
			return
		}
		if !e.Down && m.gapDrag.on {
			m.gapDrag = gapDrag{}
			return
		}
		w := m.under(m.ptr)
		if e.Down && e.Code == 1 && m.rightClick(w) {
			return
		}
		if e.Down && e.Code == 0 && w == nil {
			if m.mon != nil && m.ptr.In(m.mon.rect) != m.onMon {
				m.activate(!m.onMon)
				m.setFocus(m.topOn(m.ws))
			}
			if g := m.gapAt(m.ptr); g != nil {
				m.gapDrag = gapDrag{on: true, master: g.master, node: g.node, topBottom: g.hit.TopBottom, span: g.hit.Span}
				return
			}
			if m.opt.Desktop != nil {
				m.opt.Desktop(m.ptr)
			}
			return
		}
		if e.Down && e.Code == 0 && w != nil {
			m.raise(w)
			m.setFocus(w)
			if m.ptr.In(w.closeBox()) {
				select {
				case w.closeReq <- struct{}{}:
				default:
				}
				return
			}
			if i := w.leftButtonAt(m.ptr); i > 0 {
				if m.zoomTimer != nil {
					m.zoomTimer.Stop()
					m.zoomTimer = nil
				}
				if i == 1 {
					m.minimize(w)
				} else if m.mods&(input.ModLAlt|input.ModRAlt) != 0 {
					m.toggleFullscreen(w, 1) // Option-click green button zooms instead of fullscreen
				} else {
					m.toggleFullscreen(w, 2)
				}
				return
			}
			if m.startSizing(w, m.ptr) {
				return
			}
			if w.moves(m.ptr) {
				if !w.over.on && m.press.again(w, m.ptr, e.Time, 4*m.th.Scale) {
					m.toggleFullscreen(w, 1)
					return
				}
				if w.fullscreen == 1 {
					if w.floating {
						m.drag = w
					}
					return
				}
				if !w.floating && m.th.Tiling {
					w.at = w.content().Min
					w.floating = true
					w.slot = image.Rectangle{}
					w.fullscreen = 0
					m.retile()
				}
				m.drag, m.dragOff = w, m.ptr.Sub(w.at)
				return
			}
		}
		if !e.Down && m.drag != nil {
			w := m.drag
			if m.snapOK {
				m.damage = m.damage.Union(m.snapRect)
				m.snapOK, m.snapRect = false, image.Rectangle{}
			}
			m.droppedOn(w)
			m.drag = nil
			m.snapOnDrop(w, m.ptr)
			return
		}
		if w != nil && m.ptr.In(w.content()) {
			send(w, e)
		}
	case input.Wheel:
		if w := m.under(m.ptr); w != nil {
			send(w, e)
		}
	case input.Touch:
		if g := m.gest.touch(e); g != GestureNone {
			m.tap.Cancel()
			switch g {
			case GestureSpaceLeft:
				m.switchWorkspace(m.ws - 1)
			case GestureSpaceRight:
				m.switchWorkspace(m.ws + 1)
			case GestureMissionControl:
				m.toggleOverview("")
			case GestureAppExpose:
				app := ""
				if m.focus != nil && m.opt.AppName != nil {
					app = m.opt.AppName(m.focus.title)
				}
				m.toggleOverview(app)
			case GestureShowDesktop:
				m.toggleShowDesktop()
			}
			return
		}
		if code, ok := m.tap.Touch(e); ok && !m.tapDisabled() {
			m.handle(input.Event{Kind: input.Button, Code: code, Down: true, Time: e.Time})
			m.handle(input.Event{Kind: input.Button, Code: code, Down: false, Time: e.Time})
		}
	case input.KeyRepeat: // of a key that went to the window
		if m.focus != nil && m.repeats == e.Code {
			send(m.focus, e)
		}
	case input.KeyDown, input.KeyUp:
		oldAlt := m.mods&(input.ModLAlt|input.ModRAlt) != 0
		m.mods = e.Mods
		newAlt := m.mods&(input.ModLAlt|input.ModRAlt) != 0
		if oldAlt != newAlt && m.hoverBtnWin != nil {
			m.damage = m.damage.Union(m.hoverBtnWin.leftButtonCluster())
		}
		m.repeats = 0
		if m.modalKey(e) {
			return
		}
		if m.opt.Keys != nil && m.opt.Keys(e) {
			return
		}
		if e.Kind == input.KeyDown && e.Code == 0x29 && (m.overlayMenu != nil || len(m.overlayLines) > 0) {
			m.overlayTitle = ""
			m.overlayLines = nil
			m.overlayHot = nil
			m.overlayOver = -1
			m.overlayMenu = nil
			m.overlayAnchor = ""
			m.damage = m.all()
			if m.opt.OverlayClick != nil {
				m.opt.OverlayClick(-1)
			}
			return
		}
		if m.focus != nil {
			send(m.focus, e)
			if e.Kind == input.KeyDown {
				m.repeats = e.Code
			}
		}
	}
}

// flush composes and presents what changed. The software cursor is not part
// of that damage: flush puts the saved pixels back, paints the scene, then
// stamps the arrow and presents the arrow's old and new rectangles on their
// own. One present of the rectangle that joins them would cache-clean every
// row the arrow crossed.
func (m *Manager) flush() {
	if m.screen == nil {
		return
	}
	if dx, dy := m.takeMotion(0, 0); dx != 0 || dy != 0 {
		m.movePointer(m.ptr.Add(image.Pt(int(dx), int(dy))))
	}
	m.shapePointer()
	if m.filter.Dim >= 100 && m.darkShown && !m.filterMoved {
		// Screen is off/blacked out: remember that the scene needs a full
		// repaint on wake, but burn zero CPU/DMA presenting while dark.
		if !m.damage.Empty() || !m.drawn.Empty() {
			m.damage = m.all()
			m.drawn = gpu.Areas{}
		}
		m.ptrDirty = false
		return
	}
	t0 := time.Now()
	areas := gpu.AreasOf(m.damage.Intersect(m.screen.Bounds()))
	for _, r := range m.drawn.All() {
		areas.Add(r.Intersect(m.screen.Bounds()))
	}
	if m.over.on {
		areas = gpu.AreasOf(areas.Box())
	}
	m.damage, m.drawn = image.Rectangle{}, gpu.Areas{}
	redrawCursor := m.ptrOn && !m.hwShown && (m.ptrDirty || !m.ptrSaved || areas.Overlaps(m.ptrBox))
	m.ptrDirty = false
	var oldCursor image.Rectangle
	if m.ptrSaved && (m.hwShown || redrawCursor) {
		oldCursor = m.restorePointer()
	}
	for _, r := range areas.All() {
		m.drawScene(r)
	}
	var cur image.Rectangle
	if redrawCursor {
		cur = m.stampPointer()
	}
	t1 := time.Now()
	if m.filterMoved { // the magnifier's view moved: all of it changes
		m.filterMoved = false
		m.presentRects([]image.Rectangle{m.all()})
		if m.filter.Dim >= 100 {
			m.darkShown = true
		}
	} else {
		m.presentRects(areas.All(), oldCursor, cur)
	}
	if !areas.Empty() {
		m.frames.Add(1)
		m.drawing.Add(int64(t1.Sub(t0)))
		m.presenting.Add(int64(time.Since(t1)))
	}
}

// drawScene draws all of the scene in r, but for the pointer.
func (m *Manager) drawScene(r image.Rectangle) {
	if m.over.on {
		m.drawOverview(r)
	} else {
		// The desktop shows wherever the window that covers most of r doesn't.
		var most image.Rectangle
		for _, w := range m.wins {
			if c := w.covers().Intersect(r); w.visible() && c.Dx()*c.Dy() > most.Dx()*most.Dy() {
				most = c
			}
		}
		for _, p := range around(r, most) {
			m.background(p)
		}
		for _, w := range m.wins {
			if w.visible() && !w.floating {
				m.drawWindow(w, r)
			}
		}
		for _, w := range m.wins {
			if w.visible() && w.floating {
				if m.snapOK && w == m.drag {
					m.drawSnapPreview(r)
				}
				m.drawWindow(w, r)
			}
		}
		if m.snapOK && (m.drag == nil || !m.drag.visible() || !m.drag.floating) {
			m.drawSnapPreview(r)
		}
		focusedTrueFS := m.focus != nil && m.focus.visible() && m.focus.fullscreen == 2
		if n := m.notch(); focusedTrueFS && !m.barVisible() && !n.Empty() {
			// Full screen starts under the notch; the rows beside it are black.
			gpu.Fill(m.screen, image.Rect(0, 0, m.size.X, n.Max.Y).Intersect(r), color.RGBA{A: 0xff})
		}
		if m.barVisible() {
			m.drawBar(r)
		}
		if m.dockVisible() {
			m.drawDock(r)
		}
		if m.overlayTitle != "" {
			m.drawOverlay(r)
		}
		if m.switcher.on {
			m.drawSwitcher(r)
		}
	}
	m.drawToasts(r)
	m.drawLevel(r)
	m.drawPick(r)
	m.drawDrag(r)
}

// FrameTimes is how many times the manager of w has drawn, and how long
// drawing and giving it to the display took, all together.
func (w *Window) FrameTimes() (frames int, drawing, presenting time.Duration) {
	return int(w.m.frames.Load()), time.Duration(w.m.drawing.Load()), time.Duration(w.m.presenting.Load())
}

// presentRects pushes the scene's areas in one frame, then any cursor
// rectangle not already inside one of them. Cursor rectangles stay separate so
// a long move does not repaint the span between them.
func (m *Manager) presentRects(scene []image.Rectangle, extra ...image.Rectangle) {
	var frames [][]image.Rectangle
	if len(scene) > 0 {
		frames = append(frames, scene)
	}
	for _, r := range extra {
		in := func(rs []image.Rectangle) bool { return slices.ContainsFunc(rs, r.In) }
		if r = r.Intersect(m.screen.Bounds()); !r.Empty() && !slices.ContainsFunc(frames, in) {
			frames = append(frames, []image.Rectangle{r})
		}
	}
	if len(frames) == 0 {
		return
	}
	if m.caTree != nil && m.comp != nil {
		if len(scene) > 0 || m.sceneSnap == nil {
			m.caTree.Commit(func(root *ca.Layer) {
				root.Dirty = true
				// Keep Core Animation sublayer metadata in sync with visible windows.
				root.Sublayers = root.Sublayers[:0]
				for i, w := range m.wins {
					if !w.visible() {
						continue
					}
					fr := w.frame()
					l := ca.NewLayer(w.title, image.Rect(0, 0, fr.Dx(), fr.Dy()))
					l.PosX = float64(fr.Min.X)
					l.PosY = float64(fr.Min.Y)
					l.ZIndex = i + 1
					l.Parent = root
					root.Sublayers = append(root.Sublayers, l)
				}
			})
			m.sceneSnap, _ = m.caTree.Snapshot(time.Now())
		}
		for _, rs := range frames {
			if stats, err := m.comp.ComposeDamage(m.ctx, m.sceneSnap, rs...); err == nil {
				m.lastPlan = stats
			}
			m.presentMonitor(rs...)
		}
		return
	}
	for _, rs := range frames {
		_ = gpu.PresentAreas(m.ctx, m.screen, rs)
	}
}

// restorePointer puts back the scene pixels under the software cursor.
// The rectangle it returns is where the arrow was drawn.
func (m *Manager) restorePointer() image.Rectangle {
	if !m.ptrSaved || m.screen == nil {
		return image.Rectangle{}
	}
	r := m.ptrBox
	pix, stride := m.screen.Pix(), m.screen.Stride()
	i := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		w := 4 * r.Dx()
		copy(pix[y*stride+4*r.Min.X:], m.ptrUnder[i:i+w])
		i += w
	}
	m.ptrSaved = false
	return r
}

// stampPointer saves the scene under the arrow and draws it. The rectangle
// is what a later restore puts back.
func (m *Manager) stampPointer() image.Rectangle {
	if !m.ptrOn || m.hwShown || m.screen == nil {
		return image.Rectangle{}
	}
	r := m.pointerRect(m.ptr).Intersect(m.screen.Bounds())
	if r.Empty() {
		return image.Rectangle{}
	}
	n := 4 * r.Dx() * r.Dy()
	if cap(m.ptrUnder) < n {
		m.ptrUnder = make([]byte, n)
	} else {
		m.ptrUnder = m.ptrUnder[:n]
	}
	pix, stride := m.screen.Pix(), m.screen.Stride()
	i := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		w := 4 * r.Dx()
		copy(m.ptrUnder[i:i+w], pix[y*stride+4*r.Min.X:])
		i += w
	}
	m.ptrBox = r
	m.ptrSaved = true
	m.drawPointer(r)
	return r
}

// background paints the desktop in r: the theme's picture, or a flat
// color, or a vertical gradient, then the hint text.
func (m *Manager) background(r image.Rectangle) {
	if m.mon != nil {
		m.monitorBackground(r.Intersect(m.mon.rect))
		if r = r.Intersect(image.Rectangle{Max: m.size}); r.Empty() {
			return
		}
	}
	th := m.th
	if !m.paintWallpaper(r) {
		if th.Background == th.Background2 {
			gpu.Fill(m.screen, r, th.Background)
		} else {
			h := max(1, m.size.Y-1)
			lerp := func(a, b uint8, y int) uint8 { return uint8((int(a)*(h-y) + int(b)*y) / h) }
			for y := r.Min.Y; y < r.Max.Y; y++ {
				a, b := th.Background, th.Background2
				gpu.Fill(m.screen, image.Rect(r.Min.X, y, r.Max.X, y+1),
					color.RGBA{lerp(a.R, b.R, y), lerp(a.G, b.G, y), lerp(a.B, b.B, y), 0xff})
			}
		}
	}
	if th.Hint != "" && th.Font != nil {
		w := th.Font.Width(th.Hint)
		x, y := (m.size.X-w)/2, m.size.Y-th.Font.Height*2
		if image.Rect(x, y, x+w, y+th.Font.Height).Overlaps(r) {
			th.Font.String(m.screen.Pix(), m.screen.Stride(), r, x, y, th.Hint, font.Regular, th.HintColor)
		}
	}
}

// covers is the part of the screen that w's pixels fill whatever is under
// them: all of its contents but the rows with rounded corners.
func (w *Window) covers() image.Rectangle {
	c, f := w.content(), w.frame()
	r := image.Rect(c.Min.X, c.Min.Y, c.Min.X+w.w, c.Min.Y+w.h).Intersect(c)
	if rad := w.radius(); rad > 0 {
		r = r.Intersect(image.Rect(f.Min.X, f.Min.Y+rad, f.Max.X, f.Max.Y-rad))
	}
	return r
}

// radius is how round w's corners are; a full screen window has none.
func (w *Window) radius() int {
	if w.fullscreen == 2 {
		return 0
	}
	return w.m.th.CornerRadius
}

// inside is the outline within w's border, and how round it is: what the
// title and the contents are cut to, so the border goes round the corner.
func (w *Window) inside() (image.Rectangle, int) {
	bd := w.m.th.BorderW
	if w.fullscreen == 2 {
		bd = 0
	}
	return w.frame().Inset(bd), max(0, w.radius()-bd)
}

// around is r without hole: up to four rectangles.
func around(r, hole image.Rectangle) []image.Rectangle {
	h := hole.Intersect(r)
	if h.Empty() {
		return []image.Rectangle{r}
	}
	var out []image.Rectangle
	for _, p := range []image.Rectangle{
		image.Rect(r.Min.X, r.Min.Y, r.Max.X, h.Min.Y),
		image.Rect(r.Min.X, h.Min.Y, h.Min.X, h.Max.Y),
		image.Rect(h.Max.X, h.Min.Y, r.Max.X, h.Max.Y),
		image.Rect(r.Min.X, h.Max.Y, r.Max.X, r.Max.Y),
	} {
		if !p.Empty() {
			out = append(out, p)
		}
	}
	return out
}

// drawWindow draws what of w lies in clip: the frame around its pixels,
// then those.
func (m *Manager) drawWindow(w *Window, clip image.Rectangle) {
	if !w.outer().Overlaps(clip) {
		return
	}
	for _, r := range around(clip, w.covers()) {
		m.drawFrame(w, r)
	}
	m.drawContent(w, clip)
	m.drawOwnButtons(w, clip)
}

func (m *Manager) drawFrame(w *Window, clip image.Rectangle) {
	th := m.th
	focused := w == m.focus
	f := w.frame()
	rad := w.radius()
	in, inRad := w.inside()
	if th.ShadowOff > 0 && w.fullscreen != 2 {
		s := f.Add(image.Pt(th.ShadowOff, th.ShadowOff))
		if rad > 0 {
			m.fillRounded(s, s, clip, rad, th.Shadow)
		} else {
			// only the part not under the window itself
			for _, part := range []image.Rectangle{
				image.Rect(f.Max.X, s.Min.Y, s.Max.X, s.Max.Y),
				image.Rect(s.Min.X, f.Max.Y, f.Max.X, s.Max.Y),
			} {
				gpu.Fill(m.screen, part.Intersect(clip), th.Shadow)
			}
		}
	}
	if th.BorderW > 0 && w.fullscreen != 2 {
		if focused && th.BorderFocus2.A != 0 {
			if rad > 0 {
				m.fillGradientRounded(f, clip, th.BorderFocus, th.BorderFocus2, rad)
			} else {
				m.fillGradientBorder(f, clip, th.BorderFocus, th.BorderFocus2)
			}
		} else {
			border := th.BorderIdle
			if focused {
				border = th.BorderFocus
			}
			if rad > 0 {
				m.fillRounded(f, f, clip, rad, border)
			} else {
				gpu.Fill(m.screen, f.Intersect(clip), border)
			}
		}
	}
	if w.titleH() > 0 && w.fullscreen != 2 {
		bar := w.titleBar()
		bar.Min.X += th.BorderW
		bar.Max.X -= th.BorderW
		title, text := th.TitleIdle, th.TextIdle
		if focused {
			title, text = th.TitleFocus, th.TextFocus
		}
		if rad > 0 {
			m.fillRounded(bar, in, clip, inRad, title)
		} else {
			gpu.Fill(m.screen, bar.Intersect(clip), title)
		}
		tclip := bar.Intersect(clip)
		if cb := w.closeBox(); !cb.Empty() && !th.ButtonsLeft {
			tclip.Max.X = min(tclip.Max.X, cb.Min.X-th.BorderW*4)
		}
		if th.Font != nil {
			x := bar.Min.X + 10*th.Scale
			if th.ButtonsLeft && th.CloseButton { // in the middle, right of the buttons
				left := w.leftButton(2).Max.X + 8*th.Scale
				x = max(left, (bar.Min.X+bar.Max.X-th.Font.Width(w.title))/2)
			}
			y := bar.Min.Y + (bar.Dy()-th.Font.Height)/2
			th.Font.String(m.screen.Pix(), m.screen.Stride(), tclip, x, y, w.title, font.Regular, text)
		} else {
			drawText(m.screen, bar.Min.X+6, bar.Min.Y+(bar.Dy()-basicfont.Face7x13.Height)/2, w.title, text, tclip)
		}
		m.drawButtons(w, focused, clip)
	}
	contentRect := w.content()
	c := contentRect.Intersect(clip)
	if c.Empty() {
		return
	}
	if th.ContentBG.A != 0 && (contentRect.Dx() > w.w || contentRect.Dy() > w.h) {
		if rad > 0 {
			m.fillRounded(c, in, clip, inRad, th.ContentBG)
		} else {
			gpu.Fill(m.screen, c, th.ContentBG)
		}
	}
}

func (m *Manager) drawContent(w *Window, clip image.Rectangle) {
	in, inRad := w.inside()
	contentRect := w.content()
	c := contentRect.Intersect(clip)
	if c.Empty() {
		return
	}
	origin := contentRect.Min
	blitRect := image.Rect(origin.X, origin.Y, origin.X+w.w, origin.Y+w.h).Intersect(c)
	if blitRect.Empty() {
		return
	}
	pix, stride := m.screen.Pix(), m.screen.Stride()
	full := w.covers().Intersect(clip)
	if !full.Empty() {
		gpu.CopyRows(pix[full.Min.Y*stride+4*full.Min.X:], stride,
			w.shown[(full.Min.Y-origin.Y)*4*w.w+4*(full.Min.X-origin.X):], 4*w.w, 4*full.Dx(), full.Dy())
	}
	px := func(x, y int) int { return (y-origin.Y)*4*w.w + 4*(x-origin.X) }
	for _, r := range around(blitRect, full) { // the rows with corners
		m.paintRounded(r, in, inRad, func(row []byte, x0, _, y int) {
			copy(row, w.shown[px(x0, y):])
		}, func(x, y int) (byte, byte, byte) {
			p := w.shown[px(x, y):]
			return p[0], p[1], p[2]
		})
	}
}

// drawCloseButton draws an anti-aliased disc in box with an × across it.
func drawCloseButton(s gpu.Surface, box image.Rectangle, disc, x color.RGBA, clip image.Rectangle) {
	cx, cy := float64(box.Min.X+box.Max.X)/2, float64(box.Min.Y+box.Max.Y)/2
	rad := float64(box.Dx()) / 2
	arm := rad * 0.42
	thick := max(1.0, rad*0.16)
	r := box.Intersect(clip)
	pix, stride := s.Pix(), s.Stride()
	for py := r.Min.Y; py < r.Max.Y; py++ {
		for px := r.Min.X; px < r.Max.X; px++ {
			fx, fy := float64(px)+0.5-cx, float64(py)+0.5-cy
			// disc coverage: 1 inside, fading over one pixel at the edge
			d := rad - hypot(fx, fy)
			a := min(1, max(0, d+0.5))
			if a == 0 {
				continue
			}
			col := disc
			// the ×: distance to either diagonal, within the arm length
			if abs(fx) <= arm+0.5 && abs(fy) <= arm+0.5 {
				dd := min(abs(fx-fy), abs(fx+fy)) / 1.41421356
				if xa := min(1, max(0, thick/2-dd+0.5)); xa > 0 {
					col = mix(disc, x, xa)
				}
			}
			p := pix[py*stride+4*px:]
			under := color.RGBA{p[2], p[1], p[0], 0xff}
			out := mix(under, col, a)
			p[0], p[1], p[2] = out.B, out.G, out.R
		}
	}
}

func hypot(x, y float64) float64 { return math.Sqrt(x*x + y*y) }

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func mix(a, b color.RGBA, t float64) color.RGBA {
	l := func(x, y uint8) uint8 { return uint8(float64(x)*(1-t) + float64(y)*t + 0.5) }
	return color.RGBA{l(a.R, b.R), l(a.G, b.G), l(a.B, b.B), 0xff}
}

// DrawText draws str at x, y (top left) in s with the 7x13 bitmap font:
// for clients writing into their windows.
func DrawText(s gpu.Surface, x, y int, str string, c color.RGBA) {
	drawText(s, x, y, str, c, s.Bounds())
}

// drawText draws s with the 7x13 bitmap font, clipped.
func drawText(s gpu.Surface, x, y int, str string, c color.RGBA, clip image.Rectangle) {
	face := basicfont.Face7x13
	for _, r := range str {
		idx := -1
		for _, rg := range face.Ranges {
			if r >= rg.Low && r < rg.High {
				idx = rg.Offset + int(r-rg.Low)
				break
			}
		}
		if idx >= 0 {
			for gy := 0; gy < face.Height; gy++ {
				for gx := 0; gx < face.Width; gx++ {
					if _, _, _, a := face.Mask.At(gx, idx*face.Height+gy).RGBA(); a > 0x7fff {
						if p := image.Pt(x+gx, y+gy); p.In(clip) {
							gpu.Set(s, p.X, p.Y, c)
						}
					}
				}
			}
		}
		x += face.Advance
	}
}

// hwPointer moves the hardware pointer to p, setting it up first if the
// display has one (or the scale changed); false: draw it in software.
// Moving a hardware pointer is one small device command, where a drawn one
// costs a recomposition and an upload of the rows it crossed.
func (m *Manager) hwPointer(p image.Point) bool {
	if m.hwCursor != nil && m.hwScale != m.th.Scale {
		m.hwCursor, m.hwTried, m.hwShown = nil, false, false
	}
	// On the monitor it is drawn there. On a screen that is off it has to
	// go too: the filter that makes the picture black doesn't reach it.
	if !p.In(image.Rectangle{Max: m.size}) || m.filter.Dim >= 100 {
		if m.hwShown {
			m.hwShown = false
			_ = m.hwCursor.SetCursor(m.ctx, nil, image.Point{}, image.Point{})
		}
		return false
	}
	if m.hwCursor != nil && !m.hwShown {
		m.hwShown = m.setHardware(m.shape, p)
		return m.hwShown
	}
	if m.hwCursor == nil && !m.hwTried {
		m.hwTried = true
		if c, ok := m.d.(gpu.Cursor); ok && m.ctx != nil {
			if m.hwCursor = c; !m.setHardware(m.shape, p) {
				m.hwCursor = nil
			} else {
				m.hwScale, m.hwShown = m.th.Scale, true
				m.damage = m.damage.Union(m.pointerRect(m.ptr)) // the drawn one goes
				return true
			}
		}
	}
	if m.hwCursor == nil {
		return false
	}
	if m.hwCursor.MoveCursor(m.ctx, p) != nil {
		m.hwCursor, m.hwShown = nil, false // stays drawn from now on
		return false
	}
	return true
}

// rightClick takes the right button going down over w (nil: the desktop):
// the window comes to the front, and the desktop may answer with a menu.
// true: the window doesn't get the click.
func (m *Manager) rightClick(w *Window) bool {
	if m.barHit(m.ptr) {
		return true
	}
	if w == nil {
		return m.opt.RightClick != nil && m.opt.RightClick(nil, m.ptr)
	}
	m.raise(w)
	m.setFocus(w)
	if w.leftButtonAt(m.ptr) == 2 && m.opt.ZoomMenu != nil {
		b := w.leftButton(2)
		m.zoomMenuFired = true
		if m.zoomTimer != nil {
			m.zoomTimer.Stop()
			m.zoomTimer = nil
		}
		m.opt.ZoomMenu(w, image.Pt(b.Min.X, b.Max.Y+4*m.th.Scale))
		return true
	}
	if !m.ptr.In(w.content()) || w.own.on && w.moves(m.ptr) {
		return m.opt.RightClick != nil && m.opt.RightClick(w, m.ptr)
	}
	return false
}

// PointerAt is where the pointer is on the screen.
func (m *Manager) PointerAt(ctx context.Context) image.Point {
	var p image.Point
	_ = m.do(ctx, func() { p = m.ptr })
	return p
}

// PixelAt samples the composed scene pixel color at p (in screen pixels).
func (m *Manager) PixelAt(ctx context.Context, p image.Point) (color.RGBA, bool) {
	var c color.RGBA
	var ok bool
	_ = m.do(ctx, func() {
		if m.screen == nil {
			return
		}
		b := m.screen.Bounds()
		if !p.In(b) {
			return
		}
		pix, stride := m.screen.Pix(), m.screen.Stride()
		off := p.Y*stride + 4*p.X
		if off+3 >= len(pix) {
			return
		}
		c = color.RGBA{R: pix[off+2], G: pix[off+1], B: pix[off], A: 0xff}
		ok = true
	})
	return c, ok
}

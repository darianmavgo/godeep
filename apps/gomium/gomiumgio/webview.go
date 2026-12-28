package gomiumgio

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"golang.org/x/net/publicsuffix"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/cookies"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/fetch"
	weblayout "github.com/darianmavgo/gomium/web/layout"
	webpaint "github.com/darianmavgo/gomium/web/paint"
)

// webState holds the live Blink DOM/CSS/layout/paint + QuickJS viewport state
// for an HTML/web tab.
type webState struct {
	page *content.Page
	away *awayPage // the page while its tasks run; page is nil then
	full bool      // the page has the whole window
	held []heldEvent
	// What the last run of the page's tasks came to, until a frame has used it.
	ticked bool
	tick   tickResult
	ring   fieldRing
	// Until when this frame waits for scripts that events start.
	waitUntil time.Time
	margin    margin
	tip       tip               // of what is under the mouse
	paints     uint64            // how often the page has been painted anew
	moved      []image.Rectangle // what a motion of the page's changed, in CSS px of it
	videoBlits content.VideoBlitCache

	rawBytes int

	box               *weblayout.Box
	docW              float64
	docH              float64
	layoutW           float64
	viewW             float64
	viewH             float64
	zoomURL, zoomHost string  // see Zoom
	zoomRest          float64 // part of a notch, see wheelZoom
	scrollX           float64
	scrollY           float64
	scrollMx          float64
	across            across
	goal              scrollGoal
	focused           *dom.Node

	// Smooth scroll animation state.
	scrollTarget    float64
	scrollAnimating bool
	scrollLastFrame time.Time
	inner           innerScroll

	// Instant first-paint preview shown while JS is still executing.

	// Cached painted viewport slice (paint.ImageOp) + back buffer for off-thread RenderViewport.
	cacheImg     *image.NRGBA
	cachePix     webpaint.Sliding // the pixels of cacheImg
	backImg      *image.NRGBA
	backPix      webpaint.Sliding
	cacheOp      paint.ImageOp
	pictures     int      // how often cacheImg was painted
	over         overPage // with what the developer tools draw on it
	meter        meterShown
	cacheValid   bool
	cacheScrollX int
	shownBy      float64 // and those of the device for one of the page
	ownScale     float64 // the window's pixels for one of the page, or of the device that shows it
	cacheScrollY int
	cacheSize    image.Point
	cacheScale   float64
	cacheFocused *dom.Node
	dirtyLayout  bool
	dirtyPaint   bool
	dirtyWhy     string

	// What is under the mouse, and the action toast.
	hoverPtr    bool
	hoverText   bool
	cursor      pointer.Cursor // the one the page asks for
	moveAt      time.Time      // last native mousemove sent to the page (~60 Hz)
	mouse       mouseAt
	pressed     bool // the page was told that the button is down
	actionToast string
	actionUntil time.Time
	viewTag     int

	// Interactive vertical scrollbar (a hit strip along the right edge).
	sbHover bool    // pointer over the strip: the thumb widens and brightens
	sbDrag  bool    // the thumb is being dragged
	sbGrab  float64 // pointer Y minus the thumb's top when the drag began, px

	// Text entry: the focus ring and caret overlay, and the key.Event
	// fallback for platforms that send no key.EditEvent.
	caretAt     time.Time                          // last keystroke or focus change: the caret shows solid
	scriptFocus *dom.Node                          // what syncWebFocus last saw focused by the page's scripts
	wantKeys    bool                               // a script has focused something: the page takes the keyboard
	opened      bool                               // the page has just come: it does so too
	used        bool                               // the user has clicked or typed in this page
	editSeen    bool                               // an EditEvent arrived: printable key.Events are not typed
	pendingKey  string                             // a printable key.Event's text, waiting a frame for its EditEvent
	pendingFrm  uint64                             // the frame pendingKey arrived in
	down        map[key.Name]content.KeyInputEvent // keys whose keyup the page is owed
	turns       []wheelTurn                        // of the wheel, that the page is to hear of
	other       pointer.Buttons                    // the middle or the right one, if it is down
	row         wheelRow
	unstopped   []wheelTurn            // that no script has kept from scrolling
	freeKeys    []event.Filter         // of what it hears of when nothing has the focus
	filters     []event.Filter         // of what the page hears of
	shortcuts   []key.Event            // the same, of those held with others
	copied      string                 // for the clipboard
	puts        atomic.Pointer[string] // the same, of a script
	typedKey    key.Event              // whose text is to come
	scrollKeys  []key.Event            // that the page has left to the window
	frameN      uint64                 // webView frames

	// Fast resize: blit the cached slice while the size keeps changing.
	lastSize       image.Point
	lastResizeAt   time.Time // last frame the viewport size changed
	resizeLayoutAt time.Time // last full layout+raster done during a resize
}

func (ws *webState) reset() {
	if ws.page != nil {
		_ = ws.page.Close()
		ws.page = nil
	}
	if ws.away != nil {
		ws.away.leave()
		ws.away = nil
	}
	ws.held, ws.ticked, ws.ring = nil, false, fieldRing{}
	ws.margin = margin{}
	ws.rawBytes = 0
	ws.box = nil
	ws.docW, ws.docH = 0, 0
	ws.layoutW = 0
	ws.scrollY, ws.scrollMx = 0, 0
	ws.scrollX, ws.across = 0, across{}
	ws.goal = scrollGoal{}
	ws.scrollTarget = 0
	ws.scrollAnimating = false
	ws.scrollLastFrame = time.Time{}
	ws.inner = innerScroll{}
	ws.scriptFocus, ws.used = nil, false
	ws.focused = nil
	ws.cacheValid = false
	ws.videoBlits.Clear()
	ws.cacheFocused = nil
	ws.dirtyLayout = false
	ws.dirtyPaint = false
	ws.hoverPtr = false
	ws.hoverText = false
	ws.cursor = pointer.CursorDefault
	ws.actionToast = ""
	ws.actionUntil = time.Time{}
	ws.sbHover, ws.sbDrag, ws.sbGrab = false, false, 0
	ws.caretAt = time.Time{}
	ws.pendingKey = ""
	ws.down, ws.scrollKeys, ws.turns, ws.unstopped = nil, nil, nil, nil
	ws.other = 0
	ws.shortcuts, ws.typedKey = nil, key.Event{}
}

// pageOptions are those of a page in this tab.
func (w *Tab) pageOptions(ctx, load context.Context, view viewSize, f *fetch.Fetcher, onLive func(*content.Page) func(func()) bool) content.Options {
	o := content.Options{
		ViewportWidth:  view.w,
		ViewportHeight: view.h,
		Fetcher:        f,
		Store:          w.opt.Store,
		Window:         w.seat,
		History:        view.past,
		Visit:          view.visit,
		NoWorkerPages:  w.noWorkerPages(ctx),
		Broadcast:      w.win.profile.shared,
		ScriptCache:    w.win.profile.scripts,
		Icons:          w.win.icons,
		Hidden:         w.behind.Load(),
		Unfocused:      w.toolsKeys.Load(),
		BindWebRTC:     w.opt.BindWebRTC,
		Media:          w.opt.Media,
		Sound:          w.sound(),
		SoundDelay:     w.opt.SoundDelay,
		SoundClock:     w.opt.SoundClock,
		VideoDecoder:   w.opt.VideoDecoder,
		NoVP9:          w.opt.NoVP9,
		MediaKeys:      w.opt.MediaKeys,
		ChooseFiles:    w.opt.ChooseFiles,
		Fullscreen:     true,
		MediaLog:       w.opt.MediaLog,
		WallClock:      true,
		DarkMode:       true,
		AsyncImages:    true,
		OnUpdate:       w.poke,
		OnLive:         onLive,
		Begins:         w.toolsBegin,
		Load:           load,
		Emulation:      w.device.Load(),
		PixelRatio:     view.scale,
		Where:          w.display,
		Spawn:          w.spawnFor(ctx, "gomium-subresource"),
		OnHeard:        w.heard,
		OnCopy:         w.toClipboard,
		Permissions:    w.permissions(),
		Passwords:      w.passwords(),
		Authenticators: w.passkeys(),
		Dialog:         w.showDialog,
	}
	if w.opt.OpenFloat != nil {
		o.Float = w.float
	}
	if !w.opt.FreeSound {
		o.Engaged = func(u *url.URL) bool { return w.engaged(ctx, u) }
	}
	return o
}

// viewSize is the room the window has for a page, in CSS px, and how many
// pixels of the screen make one.
type viewSize struct {
	w, h, scale float64
	dp          float64          // scale at 100% zoom
	top         int              // where in the window the page begins, in pixels
	past        *content.History // of the tab, for the page
	cache       string           // how the page is asked for: content.Options.Cache
	visit       string           // Options.Visit
}

// measured notes the room there is for a page.
func (w *Tab) measured(gtx layout.Context) {
	scale := float64(gtx.Metric.PxPerDp)
	if scale <= 0 {
		scale = 1
	}
	dp := scale
	scale *= w.Zoom()
	size := gtx.Constraints.Max
	if size.X > 0 && size.Y > 0 {
		w.win.view.Store(&viewSize{w: float64(size.X) / scale, h: float64(size.Y) / scale, scale: scale, dp: dp, top: w.viewY})
	}
}

// awaitView is the room for a page. The first page of a window begins to load
// before the window has a size, so it waits a moment for that.
func (w *Tab) awaitView(ctx context.Context) viewSize {
	for wait := time.Millisecond; wait < 100*time.Millisecond; wait *= 2 {
		if v := w.win.view.Load(); v != nil {
			return *v
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
	return viewSize{w: content.DefaultViewport, h: 640, scale: 1}
}

// spawnFor adapts the window's supervised Options.Go to content.Options.Spawn:
// subresource workers (parallel fetches, streaming images) run as accounted
// goroutines of Gomium's process and see ctx, the load, which ends on the next
// navigation or when the tab closes.
func (w *Tab) spawnFor(ctx context.Context, name string) func(func(context.Context)) {
	return func(fn func(context.Context)) {
		w.opt.Go(name, func() { fn(ctx) })
	}
}

func localFileURL(p string) string {
	if strings.HasPrefix(p, "file://") {
		return p
	}
	if abs, err := filepath.Abs(p); err == nil {
		slashed := filepath.ToSlash(abs)
		if !strings.HasPrefix(slashed, "/") {
			slashed = "/" + slashed
		}
		u := url.URL{Scheme: "file", Path: slashed}
		return u.String()
	}
	u := url.URL{Scheme: "file", Path: "/" + strings.TrimLeft(filepath.ToSlash(p), "/")}
	return u.String()
}

// notCode is what begins as a javascript: address but is hardly a script
// (Chromium's kJavaScriptPattern).
var notCode = regexp.MustCompile(`(?i)^javascript:[^;=()."]*$`)

// normalizeAddressBarTarget resolves user input from the address bar into a
// built-in URL, local path, HTTP(S) URL, or what search makes of it.
func normalizeAddressBarTarget(raw string, exists func(string) bool, search func(string) string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return HomeURL
	}
	if isBuiltInURL(s) {
		return builtInURL(s)
	}
	switch fetch.SchemeOf(s) {
	case "":
	case "javascript":
		if notCode.MatchString(s) {
			return search(s)
		}
		return s
	case "data":
		return fetch.DataAddress(s)
	default:
		return s
	}
	if isLocalPathInput(s) {
		return s
	}
	if exists != nil && exists(s) {
		return s
	}
	if !strings.ContainsAny(hostPart(s), " \t\r\n") {
		if isLocalhostTarget(s) {
			return "http://" + s
		}
		if looksLikeDomainTarget(s) {
			return "https://" + s
		}
		if host, port, ok := strings.Cut(hostPart(s), ":"); ok && startsWithPort(port) && isHostName(host) {
			return "http://" + s // a machine at home, as in Chromium
		}
	}
	return search(s)
}

func isLocalPathInput(s string) bool {
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") || strings.HasPrefix(s, "~/") {
		return true
	}
	// Windows drive path (e.g. C:\... or C:/...).
	if len(s) >= 3 && ((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z')) && s[1] == ':' && (s[2] == '\\' || s[2] == '/') {
		return true
	}
	// GoDeep VFS volume prefix (e.g. ram:notes.md, host:index.html, GODEEPDATA:log.txt)
	// without spaces and not a host:port address.
	if !strings.ContainsAny(s, " \t\r\n") {
		if colon := strings.IndexByte(s, ':'); colon > 0 && !strings.Contains(s[:colon], ".") {
			host := strings.ToLower(s[:colon])
			rest := s[colon+1:]
			if host != "localhost" && !strings.HasPrefix(rest, "//") && !startsWithPort(rest) {
				return true
			}
		}
	}
	return false
}

func startsWithPort(rest string) bool {
	if rest == "" {
		return false
	}
	end := strings.IndexAny(rest, "/?#")
	port := rest
	if end >= 0 {
		port = rest[:end]
	}
	if len(port) == 0 || len(port) > 5 {
		return false
	}
	for i := 0; i < len(port); i++ {
		if port[i] < '0' || port[i] > '9' {
			return false
		}
	}
	return true
}

// hostPart is what stands before the path in s, an address without a scheme.
func hostPart(s string) string {
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		return s[:i]
	}
	return s
}

func isLocalhostTarget(s string) bool {
	hostPort := s
	if i := strings.IndexAny(hostPort, "/?#"); i >= 0 {
		hostPort = hostPort[:i]
	}
	lower := strings.ToLower(hostPort)
	if lower == "localhost" || strings.HasPrefix(lower, "localhost:") {
		return true
	}
	if strings.HasPrefix(lower, "127.") || strings.HasPrefix(lower, "[::1]") {
		return true
	}
	return false
}

func looksLikeDomainTarget(s string) bool {
	hostPort := s
	if i := strings.IndexAny(hostPort, "/?#"); i >= 0 {
		hostPort = hostPort[:i]
	}
	host := hostPort
	if colon := strings.LastIndexByte(hostPort, ':'); colon >= 0 {
		if !startsWithPort(hostPort[colon+1:]) {
			return false
		}
		host = hostPort[:colon]
	}
	if !strings.Contains(host, ".") || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") || strings.Contains(host, "..") {
		return false
	}
	parts := strings.Split(host, ".")
	// IPv4 literal check (4 numeric octets).
	if len(parts) == 4 {
		allNum := true
		for _, p := range parts {
			if len(p) == 0 || len(p) > 3 {
				allNum = false
				break
			}
			for i := 0; i < len(p); i++ {
				if p[i] < '0' || p[i] > '9' {
					allNum = false
					break
				}
			}
		}
		if allNum {
			return true
		}
	}
	tld := parts[len(parts)-1]
	// The endings that Chromium knows (AutocompleteInput::Parse), so that
	// "node.js" is searched for.
	switch tld = strings.ToLower(tld); tld {
	case "localhost", "example", "test", "local", "internal":
	default:
		if _, known := publicsuffix.PublicSuffix(tld); !known && tld[0] < 0x80 {
			return false
		}
	}
	return isHostName(host)
}

func isHostName(s string) bool {
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c > '~') {
			return false
		}
	}
	return s != ""
}

// ---- Web viewport layout, caching, painting, and events

// scrollExtent is the document's full scrollable size in CSS px: every
// box, line and run (overflowing descendants included, Box.Extent) and the
// root's bottom margin, which Extent leaves out.
func scrollExtent(root *weblayout.Box) (w, h float64) {
	if root == nil {
		return 0, 0
	}
	w, h = root.Extent()
	if b := root.Y + root.H + root.Margin[2]; b > h {
		h = b
	}
	if r := root.X + root.W + root.Margin[1]; r > w {
		w = r
	}
	return w + root.WindowBars[0], h + root.WindowBars[1]
}

func (w *Tab) syncDirty() bool {
	ws := &w.web
	dirty := ws.page.TakeDirty()
	ws.moved = append(ws.moved, ws.page.TakeMoved()...)
	if ws.page.TakeRestyled() {
		ws.paints++
	}
	if dirty {
		ws.dirtyLayout = true
		ws.dirtyPaint = true
		if ws.dirtyWhy == "" {
			ws.dirtyWhy = ws.page.TakeDirtyWhy()
		}
	}
	return dirty
}

// EnsureWebLayout guarantees the Blink layout tree is up to date for the given
// viewport CSS width and height, returning the root layout box.
func (w *Tab) EnsureWebLayout(viewCSSW, viewCSSH float64) *weblayout.Box {
	ws := &w.web
	if ws.page == nil {
		return nil
	}
	if viewCSSW <= 0 {
		viewCSSW = content.DefaultViewport
	}
	if viewCSSH <= 0 {
		viewCSSH = 600
	}
	ws.viewW, ws.viewH = viewCSSW, viewCSSH

	w.syncDirty()
	ws.page.ShownBy = ws.shownBy
	ws.page.SetViewport(viewCSSW, viewCSSH)
	if ws.box == nil || ws.dirtyLayout || math.Abs(ws.layoutW-viewCSSW) > 0.5 || ws.cacheFocused != ws.focused {
		ws.page.ShowFrom(ws.scrollX, ws.scrollY)
		at := ws.box.Anchor(weblayout.View{Top: ws.scrollY, H: viewCSSH})
		ws.box = ws.page.LayoutBox(viewCSSW, ws.focused)
		if ws.box != nil {
			ws.docW, ws.docH = scrollExtent(ws.box)
		}
		if by := at.Moved(ws.box) + ws.page.TakeShift(); by != 0 { // what is in the window stays there
			ws.scrollY = max(0, min(ws.scrollY+by, ws.docH-viewCSSH))
			ws.scrollTarget += by
			ws.page.ShowFrom(ws.scrollX, ws.scrollY)
		}
		ws.layoutW = viewCSSW
		ws.dirtyLayout = false
		ws.dirtyPaint = true
	}
	ws.limits(viewCSSH)
	if x, y, ok := ws.page.ScrollAsked(); ok {
		ws.goal = scrollGoal{}
		ws.scrollX, ws.across.going = max(0, min(x, ws.across.most)), false
		ws.scrollY, ws.scrollAnimating = min(y, ws.scrollMx), false
		ws.page.ShowFrom(ws.scrollX, ws.scrollY)
	}
	ws.followGoal()
	if ws.scrollY < 0 {
		ws.scrollY = 0
	}
	if ws.scrollY > ws.scrollMx {
		ws.scrollY = ws.scrollMx
	}
	return ws.box
}

// PaintWebViewport rasterizes (or reuses the cached NRGBA slice of) the visible
// web viewport at device size viewPx and DPI scale via content.Page.RenderViewport.
func (w *Tab) PaintWebViewport(viewPx image.Point, scale float64) *image.NRGBA {
	ws := &w.web
	if ws.page == nil || viewPx.X <= 0 || viewPx.Y <= 0 {
		return nil
	}
	if scale <= 0 {
		scale = 1
	}
	viewCSSW := float64(viewPx.X) / scale
	viewCSSH := float64(viewPx.Y) / scale
	w.syncDirty()
	if ws.box == nil || ws.dirtyLayout || math.Abs(ws.layoutW-viewCSSW) > 0.5 || ws.cacheFocused != ws.focused {
		w.EnsureWebLayout(viewCSSW, viewCSSH)
	}
	scrollPx, left := int(math.Round(ws.scrollY*scale)), int(math.Round(ws.scrollX*scale))
	if ws.cacheValid && ws.inner.part.Empty() && len(ws.moved) == 0 && !ws.dirtyPaint &&
		!ws.page.HasDirtyVideos() &&
		ws.cacheSize == viewPx &&
		ws.cacheScrollY == scrollPx && ws.cacheScrollX == left &&
		math.Abs(ws.cacheScale-scale) < 0.001 &&
		ws.cacheFocused == ws.focused {
		return ws.cacheImg
	}
	ws.pictures++
	if ws.cacheImg == nil || ws.cacheImg.Bounds().Size() != viewPx {
		ws.cacheImg = ws.cachePix.New(viewPx)
	}
	ws.cacheImg.Rect = image.Rect(left, scrollPx, left+viewPx.X, scrollPx+viewPx.Y)
	var parts []image.Rectangle // of cacheImg, if no more than those are painted
	whole := false
	if ws.cacheValid && !ws.dirtyPaint && ws.cacheScrollX == left && ws.cacheSize == viewPx && math.Abs(ws.cacheScale-scale) < 0.001 && ws.cacheFocused == ws.focused {
		sameScroll := ws.cacheScrollY == scrollPx
		ws.docW, ws.docH = ws.page.ScrollViewport(ws.cacheImg, &ws.cachePix, scale, ws.focused, ws.cacheScrollY)
		if sameScroll {
			blitted, fallback := ws.page.BlitVideos(ws.cacheImg, scale, &ws.videoBlits, ws.paints, scrollPx, viewPx)
			parts = append(parts, blitted...)
			ws.moved = append(ws.moved, fallback...)
		} else {
			ws.videoBlits.Clear()
			ws.page.FallbackDirtyVideos()
			ws.moved = append(ws.moved, ws.page.TakeMoved()...)
		}
		if !ws.inner.part.Empty() {
			part := ws.page.PaintPart(ws.cacheImg, scale, ws.inner.part)
			ws.videoBlits.Invalidate(part)
			parts = append(parts, part)
			ws.paints++
		}
		if len(ws.moved) > 0 { // the margin can wait for the end of it
			begun := time.Now()
			for _, r := range ws.moved {
				part := ws.page.PaintPart(ws.cacheImg, scale, r)
				ws.videoBlits.Invalidate(part)
				parts = append(parts, part)
			}
			ws.page.MovedIn(time.Since(begun))
		}
		whole = !sameScroll || ws.box != ws.page.LayoutBox(viewCSSW, ws.focused)
		if whole {
			ws.videoBlits.Clear()
		}
	} else {
		ws.videoBlits.Clear()
		w.win.pace.countWhole(ws.dirtyWhy)
		ws.dirtyWhy = ""
		ws.docW, ws.docH = ws.page.RenderViewport(ws.cacheImg, scale, ws.focused)
		ws.paints++
		whole = true
	}
	for i := range parts {
		parts[i] = parts[i].Sub(ws.cacheImg.Rect.Min)
	}
	ws.cacheImg.Rect = image.Rect(0, 0, viewPx.X, viewPx.Y)

	ws.box = ws.page.LayoutBox(viewCSSW, ws.focused)
	if ws.box != nil {
		ws.docW, ws.docH = scrollExtent(ws.box)
	}
	ws.viewW, ws.viewH = viewCSSW, viewCSSH
	ws.layoutW = viewCSSW
	ws.limits(viewCSSH)
	if ws.scrollY > ws.scrollMx {
		ws.scrollY = ws.scrollMx
	}

	// A page is opaque, so its pixels are the same in both formats, and Gio
	// makes no copy of an RGBA. It has drawn it before the next frame.
	if whole {
		ws.cacheOp = paint.NewImageOp(&image.RGBA{Pix: ws.cacheImg.Pix, Stride: ws.cacheImg.Stride, Rect: ws.cacheImg.Rect})
	} else {
		ws.cacheOp = ws.cacheOp.Changed(parts...)
	}
	ws.cacheValid = true
	ws.dirtyLayout = false
	ws.inner.part = image.Rectangle{}
	ws.moved = nil
	ws.dirtyPaint = false
	ws.cacheSize = viewPx
	ws.cacheScrollX, ws.cacheScrollY = left, scrollPx
	ws.cacheScale = scale
	ws.cacheFocused = ws.focused
	return ws.cacheImg
}

// webView renders the active content.Page inside gtx via Page.RenderViewport ->
// Gio widget.Image, advancing JS timers/rAF with Page.Tick and routing pointer
// hover/click/scroll and keyboard input through Page.HoverInfo, Page.Click, and
// Page.KeyInput.
func (w *Tab) webView(gtx layout.Context) {
	ws := &w.web
	if !ws.has() {
		return
	}
	size := gtx.Constraints.Max
	if size.X <= 0 || size.Y <= 0 {
		return
	}
	baseScale := float64(gtx.Metric.PxPerDp)
	if baseScale <= 0 {
		baseScale = 1
	}
	ownScale := baseScale * w.Zoom()
	ws.ownScale = ownScale
	scale := ws.shown().ShownScale(ownScale)
	ws.shownBy = scale / ownScale
	viewCSSW := float64(size.X) / scale
	viewCSSH := float64(size.Y) / scale

	if across := w.stepAcross(gtx.Now); w.advanceSmoothScroll(gtx.Now) || across {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(16 * time.Millisecond)})
	}
	w.stepInner(gtx)

	// Run the page's timers, tasks and animation frames. Before its first
	// picture there is nothing to show meanwhile, so that comes first.
	pace := &w.win.pace
	begun := time.Now()
	w.takeBack(0)
	var early []event.Event
	switch {
	case ws.away != nil || ws.ticked:
	case !ws.cacheValid:
		w.poke()
	default:
		// Keys and clicks come first: what is typed shows in this frame, and
		// the page's own tasks run in the next.
		var typed bool
		if early, typed = w.earlyEvents(gtx); typed || ws.heldFirst() {
			gtx.Execute(op.InvalidateCmd{})
			break
		}
		w.sendAway(viewCSSW)
		w.takeBack(tickWait)
	}
	if ws.away != nil {
		pace.now[stageTasks] += time.Since(begun)
		pace.alone++
		for _, ev := range early {
			w.awayEvent(gtx, ev, size, scale, viewCSSH)
		}
		w.awayView(gtx, size, scale, viewCSSH)
		return
	}
	if ws.ticked {
		ws.ticked = false
		if ws.tick.wantsFrame {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(16 * time.Millisecond)})
		} else if ws.tick.wait > 0 {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(ws.tick.wait)})
		}
		idle := idleTick
		if ws.page.HasMedia() {
			idle = mediaTick
		}
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(idle)})
	}
	for _, ev := range early {
		ws.held = append(ws.held, heldEvent{ev, ws.scrollX, ws.scrollY})
	}

	pace.now[stageTasks] += time.Since(begun)
	ws.frameN++
	begun = time.Now()
	// While the window is being resized, blit the cached slice scaled to the
	// new size instead of a full Blink layout + raster on every pixel.
	fast := w.resizeBlit(gtx.Now, size, scale)
	if !fast {
		w.EnsureWebLayout(viewCSSW, viewCSSH)
		if now := ws.shown().ShownScale(ownScale); now != scale { // the emulated device has found how much of the page fits
			ws.shownBy = now / ownScale
			scale, viewCSSW, viewCSSH = now, float64(size.X)/now, float64(size.Y)/now
			w.EnsureWebLayout(viewCSSW, viewCSSH)
		}
	}
	pace.now[stageLayout] += time.Since(begun)
	w.drainPageSignals()
	if ws.page == nil {
		return
	}

	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &ws.viewTag)
	w.takeKeys(gtx)
	ws.waitUntil = time.Now().Add(tickWait)
	w.handleWebEvents(gtx, size, scale, viewCSSH)
	if ws.away == nil {
		w.flushPendingKey()
	}
	if ws.away != nil {
		w.awayPicture(gtx, size, scale, viewCSSH)
		return
	}

	// Re-check signals & DOM mutations triggered by click/key/input events.
	w.drainPageSignals()
	if ws.page == nil {
		return
	}
	w.syncDirty()

	// Set appropriate pointer cursor (the scrollbar keeps the arrow).
	if ws.cursor != pointer.CursorDefault && !ws.sbHover && !ws.sbDrag {
		ws.cursor.Add(gtx.Ops)
	}

	paints := ws.paints
	begun = time.Now()
	defer func() { pace.now[stagePaint] += time.Since(begun) }()
	igtx := gtx
	igtx.Constraints = layout.Exact(size)
	switch {
	case fast:
		widget.Image{Src: ws.cacheOp, Fit: widget.Fill}.Layout(igtx)
		next := ws.lastResizeAt.Add(resizeSettle)
		if t := ws.resizeLayoutAt.Add(resizeSettle); t.Before(next) {
			next = t
		}
		gtx.Execute(op.InvalidateCmd{At: next})
	case w.PaintWebViewport(size, scale) != nil:
		widget.Image{Src: w.pageOp(scale), Fit: widget.Fill}.Layout(igtx)
		w.paintFlashes(gtx, size, scale)
		w.countFrame(gtx)
		w.paintMeter(gtx)
		w.paintFindHighlights(gtx, size, scale)
		w.paintFocusedInput(gtx, size, scale)
		w.keepMargin(gtx, ws.paints != paints)
	}

	w.paintInnerBar(gtx, size, scale)
	w.paintScrollbar(gtx, size, viewCSSH)
	w.paintAcross(gtx, size, scale)
	w.statusBubble(gtx, size)
	// Top-center action toast (e.g. "Opening hardware video player…").
	w.paintActionToast(gtx, size)
}

// A page that has nothing to do is still looked at this often, for what comes
// without waking the window: fonts, and what decoders have ready.
const (
	idleTick  = 200 * time.Millisecond
	mediaTick = 30 * time.Millisecond
)

// earlyEvents takes the events that are waiting for the page, and reports
// whether a key or a click is among them.
func (w *Tab) earlyEvents(gtx layout.Context) (evs []event.Event, typed bool) {
	for {
		ev, ok := w.nextWebEvent(gtx)
		if !ok {
			return evs, typed
		}
		evs = append(evs, ev)
		switch e := ev.(type) {
		case key.EditEvent:
			typed = true
		case key.Event:
			typed = typed || e.State == key.Press
		case pointer.Event:
			typed = typed || e.Kind == pointer.Press
		}
	}
}

// resizeSettle is how long the fast resize path blits the cached slice:
// a full re-layout at most this often while the size keeps changing, and
// a crisp one this long after it stops.
const resizeSettle = 90 * time.Millisecond

// resizeBlit reports whether this frame shows the cached slice scaled to
// size rather than laying out and rasterizing again. Only while a resize
// is going on: the first paint, a zoom and a resize after a quiet spell
// are done at once.
func (w *Tab) resizeBlit(now time.Time, size image.Point, scale float64) bool {
	ws := &w.web
	if size != ws.lastSize {
		if ws.lastSize != (image.Point{}) {
			ws.lastResizeAt = now
		}
		ws.lastSize = size
	}
	if !ws.cacheValid || ws.cacheSize == size || now.IsZero() || math.Abs(ws.cacheScale-scale) > 0.001 {
		return false
	}
	if now.Sub(ws.lastResizeAt) >= resizeSettle {
		return false // the resize stopped: the final crisp repaint
	}
	if ws.resizeLayoutAt.IsZero() || now.Sub(ws.resizeLayoutAt) >= resizeSettle {
		ws.resizeLayoutAt = now // the throttled re-layout during the drag
		return false
	}
	return true
}

// Scrollbar sizes, in dp.
const (
	sbHitDp      = 16 // the right-edge strip that takes pointer events
	sbBarDp      = 6
	sbBarHoverDp = 10
	sbMarginDp   = 3
	sbMinThumbDp = 24
)

// scrollThumb places the thumb in a track of trackH px from trackY for a
// viewport viewH tall over a document docH tall scrolled to scrollY of
// scrollMx.
func scrollThumb(trackY, trackH, minThumb int, viewH, docH, scrollY, scrollMx float64) (thumbY, thumbH int) {
	trackH = max(1, trackH)
	thumbH = trackH
	if docH > 0 {
		thumbH = int(float64(trackH) * (viewH / docH))
	}
	thumbH = min(trackH, max(minThumb, thumbH))
	frac := 0.0
	if scrollMx > 0 {
		frac = math.Min(1, math.Max(0, scrollY/scrollMx))
	}
	return trackY + int(math.Round(frac*float64(trackH-thumbH))), thumbH
}

// scrollForThumb is the scroll offset that puts the thumb's top at top.
func scrollForThumb(top float64, trackY, trackH, thumbH int, scrollMx float64) float64 {
	span := float64(trackH - thumbH)
	if span <= 0 || scrollMx <= 0 {
		return 0
	}
	frac := math.Min(1, math.Max(0, (top-float64(trackY))/span))
	return frac * scrollMx
}

type scrollbarGeom struct {
	hit            image.Rectangle // pointer strip
	trackY, trackH int
	thumbY, thumbH int
}

func (w *Tab) scrollbar(gtx layout.Context, size image.Point, viewCSSH float64) (scrollbarGeom, bool) {
	ws := &w.web
	if ws.scrollMx <= 0 || ws.docH <= 0 || size.X <= 0 || size.Y <= 0 {
		return scrollbarGeom{}, false
	}
	margin := max(2, gtx.Dp(sbMarginDp))
	g := scrollbarGeom{
		hit:    image.Rect(size.X-max(8, gtx.Dp(sbHitDp)), 0, size.X, size.Y),
		trackY: margin,
		trackH: max(1, size.Y-2*margin),
	}
	g.thumbY, g.thumbH = scrollThumb(g.trackY, g.trackH, gtx.Dp(sbMinThumbDp), viewCSSH, ws.docH, ws.scrollY, ws.scrollMx)
	return g, true
}

// scrollbarEvent handles e if it belongs to the scrollbar: press on the
// thumb starts a drag, press on the track glides there, drag follows the
// pointer 1:1, hover widens the thumb. It reports whether e was used up.
func (w *Tab) scrollbarEvent(gtx layout.Context, e pointer.Event, size image.Point, viewCSSH float64) bool {
	ws := &w.web
	g, ok := w.scrollbar(gtx, size, viewCSSH)
	pos := image.Pt(int(e.Position.X), int(e.Position.Y))
	in := ok && pos.In(g.hit)
	y := float64(e.Position.Y)
	switch e.Kind {
	case pointer.Press:
		if !in || (e.Buttons != 0 && !e.Buttons.Contain(pointer.ButtonPrimary)) {
			return false
		}
		if y >= float64(g.thumbY) && y < float64(g.thumbY+g.thumbH) {
			ws.sbGrab = y - float64(g.thumbY)
		} else {
			ws.sbGrab = float64(g.thumbH) / 2
			w.smoothScrollWebTo(scrollForThumb(y-ws.sbGrab, g.trackY, g.trackH, g.thumbH, ws.scrollMx))
		}
		ws.sbDrag, ws.sbHover = true, true
		w.clearWebHover()
	case pointer.Drag:
		if !ws.sbDrag {
			return false
		}
		if ok {
			w.scrollWebBy(scrollForThumb(y-ws.sbGrab, g.trackY, g.trackH, g.thumbH, ws.scrollMx) - ws.scrollY)
		}
	case pointer.Release, pointer.Cancel:
		if !ws.sbDrag {
			return false
		}
		ws.sbDrag, ws.sbHover = false, in
	case pointer.Move:
		if in != ws.sbHover {
			ws.sbHover = in
			gtx.Execute(op.InvalidateCmd{})
		}
		if !in {
			return false
		}
		w.clearWebHover()
		return true
	case pointer.Leave:
		if ws.sbHover && !ws.sbDrag {
			ws.sbHover = false
			gtx.Execute(op.InvalidateCmd{})
		}
		return false
	default:
		return false
	}
	gtx.Execute(op.InvalidateCmd{})
	return true
}

// paintScrollbar draws the thumb (wider and brighter when hovered or
// dragged, over a faint track) when the page overflows.
func (w *Tab) paintScrollbar(gtx layout.Context, size image.Point, viewCSSH float64) {
	ws := &w.web
	g, ok := w.scrollbar(gtx, size, viewCSSH)
	if !ok {
		return
	}
	margin := g.trackY
	barW, alpha := max(4, gtx.Dp(sbBarDp)), uint8(0x80)
	if ws.sbHover || ws.sbDrag {
		barW, alpha = max(6, gtx.Dp(sbBarHoverDp)), 0xd0
		if ws.sbDrag {
			alpha = 0xff
		}
		track := op.Offset(image.Pt(size.X-barW-margin, g.trackY)).Push(gtx.Ops)
		rrect(gtx, image.Pt(barW, g.trackH), barW/2, withAlpha(w.pal.dim, 0x22))
		track.Pop()
	}
	st := op.Offset(image.Pt(size.X-barW-margin, g.thumbY)).Push(gtx.Ops)
	rrect(gtx, image.Pt(barW, g.thumbH), barW/2, withAlpha(w.pal.dim, alpha))
	st.Pop()
}

// caretBlink is half the caret's blink period.
const caretBlink = 530 * time.Millisecond

// paintFocusedInput rings the focused text field and draws a blinking caret
// in it, solid for a moment after every keystroke, so typing shows at once.
func (w *Tab) paintFocusedInput(gtx layout.Context, size image.Point, scale float64) {
	ws := &w.web
	ws.ring.shown = false
	n := ws.focused
	if c, ok := ws.page.CaretIn(n); ok {
		ws.ring = fieldRing{shown: true, ink: c.Ink, field: c.Room, caret: [4]float64{c.X, c.Y, 1 / scale, c.H}}
		w.paintRing(gtx, size, scale)
		return
	}
	if n == nil || !isTextInput(n) || ws.box == nil {
		return
	}
	b := findBoxForNode(ws.box, n)
	if b == nil || b.W <= 0 || b.H <= 0 {
		return
	}
	_, y, _, _, _ := ws.page.Rect(n)
	down := y + ws.scrollY - b.Y // a bar that stays in place moves with the window
	cx, cy, ch := b.CaretX, b.CaretY+down, b.CaretH
	if ch < 0 { // it has a selection
		return
	}
	if ch <= 0 {
		cx = b.X + b.BorderW[3] + b.Pad[3]
		cy = b.Y + down + b.BorderW[0] + b.Pad[0]
		ch = b.H - b.BorderW[0] - b.BorderW[2] - b.Pad[0] - b.Pad[2]
	}
	ink := color.NRGBA{R: 0x80, G: 0x80, B: 0x80, A: 0xff}
	if b.Style != nil && b.Style.Color.A > 0 {
		ink = b.Style.Color
	}
	ws.ring = fieldRing{shown: true, ink: ink, field: [4]float64{b.X, b.Y + down, b.W, b.H}, caret: [4]float64{cx, cy, 1 / scale, math.Max(ch, 10)}}
	w.paintRing(gtx, size, scale)
}

// fieldRing is where the focused text field and its caret are, in CSS px of
// the document. The page itself draws how a field with the focus looks.
type fieldRing struct {
	shown        bool
	field, caret [4]float64
	ink          color.NRGBA
}

func (w *Tab) paintRing(gtx layout.Context, size image.Point, scale float64) {
	ws := &w.web
	if !ws.ring.shown {
		return
	}
	r := docRectToViewport(ws.ring.field, ws.scrollX, ws.scrollY, scale, size)
	if r.Empty() {
		return
	}
	elapsed := gtx.Now.Sub(ws.caretAt)
	if elapsed < 0 {
		elapsed = 0
	}
	if (elapsed/caretBlink)%2 == 0 {
		caret := docRectToViewport(ws.ring.caret, ws.scrollX, ws.scrollY, scale, size)
		caret.Max.X = caret.Min.X + max(1, int(math.Round(scale)))
		if caret = caret.Intersect(r); !caret.Empty() {
			paint.FillShape(gtx.Ops, ws.ring.ink, clip.Rect(caret).Op())
		}
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(caretBlink - elapsed%caretBlink)})
}

func (w *Tab) drainPageSignals() {
	ws := &w.web
	if ws.page == nil {
		return
	}
	w.byPage = true
	defer func() { w.byPage = false }()
	w.watchSignIn()
	w.takeSteps()
	if ws.page == nil {
		return
	}
	if ws.page.URLDirty {
		ws.page.URLDirty = false
		if ws.page.URL != "" && w.showsAt() {
			w.setAddress(addressText(ws.page.URL))
			w.history[w.at] = ws.page.URL
		}
	}
	w.noteTitle()
	if ws.page.PendingReload {
		ws.page.PendingReload = false
		if w.toolsIn != nil {
			w.toolsIn.again()
			return
		}
		if w.err == nil { // else it is the button of an error page: the user's
			from := ws.page.Referral(ws.page.URL, nil)
			w.from = &from
		}
		w.reload()
		w.from = nil
		return
	}
	if ws.page.PendingPost != nil {
		sub := *ws.page.PendingPost
		ws.page.PendingPost = nil
		w.navigateFormPost(sub)
		return
	}
	if next := strings.TrimSpace(ws.page.PendingNav); next != "" {
		ws.page.PendingNav = ""
		if !ws.page.Leads(next) {
			return
		}
		from := ws.page.Referral(strings.TrimSpace(next), nil)
		w.from = &from
		defer func() { w.from = nil }()
		if ws.page.PendingNavReplace {
			w.navigateReplace(next)
			return
		}
		if next != ws.url() {
			w.passBy()
		}
		w.navigate(strings.TrimSpace(next), true)
	}
}

// navigateReplace loads target in place of the page shown now.
func (w *Tab) navigateReplace(target string) {
	if fetch.SchemeOf(target) != "javascript" && !w.mayGo(false, func() { w.navigateReplace(target) }) {
		return
	}
	if w.at >= 0 && w.at < len(w.history) {
		w.mark()
		was := w.history[w.at]
		w.history[w.at] = target
		w.places.forget(w.at)
		w.setStep(w.at, w.newDocHere(was, target))
		w.navigate(target, false)
		return
	}
	w.navigate(target, true)
}

// syncWebFocus gives the keyboard to what a script has focused, and takes it
// from a field that a script has blurred or removed.
func (w *Tab) syncWebFocus() {
	ws := &w.web
	n := ws.page.FocusedByScript()
	if n == ws.scriptFocus {
		return
	}
	ws.scriptFocus = n
	if n == ws.focused {
		return
	}
	ws.focused = n
	ws.wantKeys = n != nil
	ws.caretAt = time.Now()
	ws.dirtyLayout, ws.dirtyPaint = true, true
}

// takeKeys gives the page the window's keyboard when it has just opened or its
// script has focused a field. A person who is typing somewhere else in the
// window goes on there.
func (w *Tab) takeKeys(gtx layout.Context) {
	ws := &w.web
	if !ws.wantKeys && !ws.opened {
		return
	}
	busy := w.editing(gtx)
	ws.wantKeys, ws.opened = false, false
	if !busy && !gtx.Focused(&ws.viewTag) {
		gtx.Execute(key.FocusCmd{Tag: &ws.viewTag})
	}
}

// nextWebEvent is the next event for the page shown. What is typed once the site
// has answered a load is for the page that comes, as in Chromium, which has it
// already then.
func (w *Tab) nextWebEvent(gtx layout.Context) (event.Event, bool) {
	for {
		ev, ok := w.anyWebEvent(gtx)
		if _, focus := ev.(key.FocusEvent); ok && !focus && w.deaf() {
			continue
		}
		if !ok || !w.forNext(ev) {
			return ev, ok
		}
		if len(w.next) < maxHeld {
			w.next = append(w.next, heldEvent{ev: ev})
		}
	}
}

// giveNext gives the page that has come what was typed for it, once it has said
// where the keys go: a field with autofocus gets them from its script.
func (w *Tab) giveNext(gtx layout.Context) {
	if len(w.next) == 0 || w.nextBy.IsZero() {
		return
	}
	if !w.web.typing() && time.Now().Before(w.nextBy) {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(16 * time.Millisecond)})
		return
	}
	w.web.held, w.next = append(w.web.held, w.next...), nil
}

func (w *Tab) forNext(ev event.Event) bool {
	if len(w.next) == 0 && (!w.loading || w.live || !w.answered.Load()) {
		return false
	}
	switch e := ev.(type) {
	case key.EditEvent:
		return true
	case key.Event:
		_, down := w.web.down[e.Name]
		return e.Modifiers&^key.ModShift == 0 && !(down && e.State == key.Release)
	}
	return false
}

func (w *Tab) anyWebEvent(gtx layout.Context) (event.Event, bool) {
	tag := &w.web.viewTag
	if ws := &w.web; ws.filters == nil {
		ws.filters = append(chordFilters(tag),
			key.FocusFilter{Target: tag},
			transfer.TargetFilter{Target: tag, Type: "application/text"},
			// Every other key, as of other scripts.
			key.Filter{Focus: tag, Optional: key.ModShift},
			pointer.Filter{
				Target:  tag,
				Kinds:   pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Move | pointer.Leave | pointer.Scroll,
				ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
				ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
			},
		)
	}
	return gtx.Event(w.web.filters...)
}

func (w *Tab) handleWebEvents(gtx layout.Context, size image.Point, scale, viewCSSH float64) {
	ws := &w.web
	w.runScrollKeys(gtx, viewCSSH)
	w.runShortcuts(gtx)
	w.runWheel(gtx)
	w.giveNext(gtx)
	held := ws.held
	ws.held = nil
	for i, h := range held {
		if ws.away != nil {
			ws.held = append(ws.held, held[i:]...)
			break
		}
		w.webEvent(gtx, h.ev, size, scale, viewCSSH, h.scrollX, h.scrollY)
	}
	for {
		ev, ok := w.nextWebEvent(gtx)
		if !ok {
			w.followMouse(gtx, scale)
			return
		}
		if ws.away != nil {
			w.awayEvent(gtx, ev, size, scale, viewCSSH)
			continue
		}
		w.webEvent(gtx, ev, size, scale, viewCSSH, ws.scrollX, ws.scrollY)
	}
}

// webEvent gives the page an event that came when it was scrolled to scrollX and scrollY.
func (w *Tab) webEvent(gtx layout.Context, ev event.Event, size image.Point, scale, viewCSSH, scrollX, scrollY float64) {
	ws := &w.web
	tag := &ws.viewTag
	switch e := ev.(type) {
	case key.EditEvent:
		// The platform types: its key.Events' text is never typed again.
		ws.editSeen = true
		ws.pendingKey = ""
		if ws.takesText(ws.focused) && e.Text != "" {
			w.typeKeyText(e.Text)
		}
	case transfer.DataEvent:
		if r := e.Open(); r != nil {
			b, _ := io.ReadAll(io.LimitReader(r, 4<<20))
			r.Close()
			if len(b) > 0 {
				w.pasteIn(string(b))
			}
		}
	case key.FocusEvent:
		if !e.Focus {
			ws.down = nil
		}
	case key.Event:
		if e.State != key.Press {
			w.webKeyUp(e)
			return
		}
		if w.win.dropper.key(e) {
			return
		}
		w.overlayKey(e)
		if printableKeyText(e) != "" && ws.takesText(ws.focused) {
			ws.typedKey = e
		}
		if txt := printableKeyText(e); txt != "" && !ws.editSeen && ws.takesText(ws.focused) {
			// Wait a frame for this key's EditEvent before typing it.
			if ws.pendingKey != "" {
				w.typeText(ws.pendingKey)
			}
			ws.pendingKey, ws.pendingFrm = txt, ws.frameN
			gtx.Execute(op.InvalidateCmd{})
		}
		w.handleWebKey(gtx, e, viewCSSH)
	case pointer.Event:
		if e.Kind == pointer.Press {
			w.win.workIn(w.toolsHere())
		}
		if w.scrollbarEvent(gtx, e, size, viewCSSH) || w.acrossEvent(gtx, e, size, scale) || w.innerBarEvent(gtx, e, scale) {
			return
		}
		if w.overlayEvent(e, scale) {
			if e.Kind == pointer.Press {
				gtx.Execute(key.FocusCmd{Tag: tag})
			}
			return
		}
		if w.otherButton(e, float64(e.Position.X)/scale+scrollX, float64(e.Position.Y)/scale+scrollY) {
			if e.Kind == pointer.Press {
				gtx.Execute(key.FocusCmd{Tag: tag})
			}
			return
		}
		switch e.Kind {
		case pointer.Scroll:
			deltaCSS := float64(e.Scroll.Y) / scale
			if ws.page != nil && ws.page.MenuOpen() {
				took := ws.page.ScrollMenu(float64(e.Position.X)/scale+scrollX, float64(e.Position.Y)/scale+scrollY, deltaCSS)
				ws.dirtyLayout, ws.dirtyPaint = true, true
				if took {
					return
				}
			}
			t := turnOf(gtx, e, scale, scrollX, scrollY)
			t.row = w.rowOf(gtx.Now, e)
			switch ws.page.HearsWheel(t.x, t.y) {
			case content.WheelAsked:
				w.tellWheel(t)
				w.runWheel(gtx)
				return
			case content.WheelTold:
				t.told = true
				w.tellWheel(t)
			}
			w.scrollAt(gtx, t)
			w.runWheel(gtx)
		case pointer.Move:
			ws.mouse.at, ws.mouse.in, ws.mouse.moved, ws.mouse.held = e.Position, true, true, held(e.Modifiers)
		case pointer.Leave:
			ws.mouse.in, ws.mouse.moved = false, true
		case pointer.Press:
			if e.Buttons.Contain(pointer.ButtonPrimary) || e.Buttons == 0 {
				gtx.Execute(key.FocusCmd{Tag: tag})
				docX := float64(e.Position.X)/scale + scrollX
				docY := float64(e.Position.Y)/scale + scrollY
				extend, newTab := e.Modifiers.Contain(key.ModShift), opensElsewhere(e.Modifiers)
				glass := w.glass(e.Position)
				w.click(docX, docY, e.Modifiers, nil, func(p *content.Page, x, y float64, focused *dom.Node) content.ClickResult {
					p.Glass = glass
					defer func() { p.Glass = nil }()
					p.Extend, p.NewTab, p.Held = extend, newTab, held(e.Modifiers)
					return p.Press(x, y, focused)
				})
			}
		case pointer.Drag: // the way of the mouse while its button is down
			ws.mouse.at, ws.mouse.in, ws.mouse.moved, ws.mouse.held = e.Position, true, true, held(e.Modifiers)
		case pointer.Release, pointer.Cancel:
			if !ws.pressed {
				return
			}
			ws.pressed, ws.mouse.moved = false, false
			docX, docY := float64(e.Position.X)/scale+scrollX, float64(e.Position.Y)/scale+scrollY
			if d := w.device.Load(); d != nil && d.Mouse {
				docX, docY = docX+ws.scrollX-scrollX, docY+ws.scrollY-scrollY // a finger, which has scrolled the page itself
			}
			glass := w.glass(e.Position)
			w.script(func(p *content.Page, focused *dom.Node) content.ClickResult {
				if e.Kind == pointer.Cancel {
					p.CancelPress()
					return content.ClickResult{}
				}
				p.Glass = glass
				defer func() { p.Glass = nil }()
				p.NewTab, p.Held = opensElsewhere(e.Modifiers), held(e.Modifiers)
				return p.Release(docX, docY, focused)
			}, func(res content.ClickResult) { w.applyWebResult(res, e.Modifiers) })
		}
	}
}

// opensElsewhere reports whether a click with mods opens a link in a new tab or
// window.
func opensElsewhere(mods key.Modifiers) bool { return mods&(key.ModShift|key.ModShortcut) != 0 }

// held is mods for the events of a page.
func held(mods key.Modifiers) content.Held {
	return content.Held{Shift: mods.Contain(key.ModShift), Ctrl: mods.Contain(key.ModCtrl), Alt: mods.Contain(key.ModAlt), Meta: mods.Contain(key.ModCommand) || mods.Contain(key.ModSuper)}
}

// scrollWheel scrolls by what a wheel or a trackpad sent.
func (w *Tab) scrollWheel(deltaCSS float64) {
	if math.Abs(deltaCSS) < 24 {
		// Fine trackpad gesture: direct 1:1 tracking with zero lag.
		w.scrollWebBy(deltaCSS)
	} else {
		// Mouse wheel or fast scroll impulse: smooth eased glide.
		w.smoothScrollWebBy(deltaCSS)
	}
}

// flushPendingKey types a printable key.Event's text whose EditEvent did
// not come within a frame (platforms that send key.Events only).
func (w *Tab) flushPendingKey() {
	ws := &w.web
	if ws.pendingKey == "" || ws.pendingFrm >= ws.frameN {
		return
	}
	txt := ws.pendingKey
	ws.pendingKey = ""
	if ws.takesText(ws.focused) {
		w.typeText(txt)
	}
}

// usShift is what Shift makes of the US keyboard's non-letter keys.
var usShift = map[key.Name]string{
	"1": "!", "2": "@", "3": "#", "4": "$", "5": "%", "6": "^", "7": "&", "8": "*", "9": "(", "0": ")",
	"-": "_", "=": "+", "[": "{", "]": "}", "\\": "|", ";": ":", "'": "\"", "`": "~", ",": "<", ".": ">", "/": "?",
}

// printableKeyText is the text a key press types on a US keyboard, or ""
// for keys that type nothing (named keys, shortcuts).
func printableKeyText(e key.Event) string {
	if e.Modifiers&^key.ModShift != 0 {
		return ""
	}
	shift := e.Modifiers.Contain(key.ModShift)
	if e.Name == key.NameSpace {
		return " "
	}
	s := string(e.Name)
	if utf8.RuneCountInString(s) != 1 {
		return ""
	}
	r, _ := utf8.DecodeRuneInString(s)
	switch {
	case r >= 'A' && r <= 'Z':
		if shift {
			return s
		}
		return strings.ToLower(s)
	case shift:
		return usShift[e.Name]
	case r >= 0x20 && r < 0x7f: // Gio names named keys with symbols (⏎, ⌫, ←)
		return s
	}
	return ""
}

func (w *Tab) scrollWebBy(deltaCSS float64) {
	ws := &w.web
	if !ws.has() || deltaCSS == 0 {
		return
	}
	ws.page.StopGlide(nil)
	next := ws.scrollY + deltaCSS
	if next < 0 {
		next = 0
	}
	if next > ws.scrollMx {
		next = ws.scrollMx
	}
	ws.scrollTarget = next
	ws.scrollAnimating = false
	ws.scrollLastFrame = time.Time{}
	if math.Abs(next-ws.scrollY) > 0.01 {
		ws.scrollY = next
		ws.pageScrolled()
	}
}

func (w *Tab) smoothScrollWebTo(targetCSS float64) {
	ws := &w.web
	if !ws.has() {
		return
	}
	ws.page.StopGlide(nil)
	if targetCSS < 0 {
		targetCSS = 0
	}
	if targetCSS > ws.scrollMx {
		targetCSS = ws.scrollMx
	}
	ws.scrollTarget = targetCSS
	diff := ws.scrollTarget - ws.scrollY
	if math.Abs(diff) < 0.5 {
		ws.scrollAnimating = false
		ws.scrollLastFrame = time.Time{}
		if math.Abs(diff) > 0.01 {
			ws.scrollY = ws.scrollTarget
			ws.pageScrolled()
		}
		return
	}
	// Advance immediately for instant visual feedback, then glide smoothly.
	ws.scrollY += diff * 0.35
	ws.pageScrolled()
	ws.scrollAnimating = true
}

func (w *Tab) smoothScrollWebBy(deltaCSS float64) {
	ws := &w.web
	if !ws.has() || deltaCSS == 0 {
		return
	}
	base := ws.scrollY
	if ws.scrollAnimating {
		base = ws.scrollTarget
	}
	ws.page.Nudged(nil, 0, deltaCSS)
	w.smoothScrollWebTo(base + deltaCSS)
}

func (w *Tab) advanceSmoothScroll(now time.Time) bool {
	ws := &w.web
	if !ws.has() || !ws.scrollAnimating {
		return false
	}
	if ws.scrollTarget < 0 {
		ws.scrollTarget = 0
	}
	if ws.scrollTarget > ws.scrollMx {
		ws.scrollTarget = ws.scrollMx
	}
	dt := 16 * time.Millisecond
	if !ws.scrollLastFrame.IsZero() {
		if d := now.Sub(ws.scrollLastFrame); d >= 8*time.Millisecond && d <= 50*time.Millisecond {
			dt = d
		}
	}
	ws.scrollLastFrame = now
	diff := ws.scrollTarget - ws.scrollY
	if math.Abs(diff) < 0.5 {
		ws.scrollY = ws.scrollTarget
		ws.scrollAnimating = false
		ws.scrollLastFrame = time.Time{}
		ws.pageScrolled()
		return false
	}
	alpha := 1.0 - math.Exp(-dt.Seconds()*18.0)
	ws.scrollY += diff * alpha
	ws.pageScrolled()
	return true
}

// moveMods can be held with the keys that move the caret of a field.
const moveMods = key.ModShift | key.ModShortcut | key.ModShortcutAlt

// fieldKey is what a key does in a text field.
func fieldKey(e key.Event) (ev content.KeyInputEvent, ok bool) { return fieldKeyOn(onMac, e) }

func fieldKeyOn(mac bool, e key.Event) (ev content.KeyInputEvent, ok bool) {
	short, word := key.ModCtrl, key.ModCtrl
	if mac {
		short, word = key.ModCommand, key.ModAlt
	}
	ev = content.KeyInputEvent{Shift: e.Modifiers.Contain(key.ModShift), Word: e.Modifiers.Contain(word)}
	arrow := e.Name == key.NameLeftArrow || e.Name == key.NameRightArrow
	if mac && e.Modifiers.Contain(short|key.ModAlt) ||
		!mac && (arrow || e.Name == key.NameHome) && e.Modifiers.Contain(key.ModAlt) ||
		!mac && e.Name == key.NameDeleteForward && e.Modifiers == key.ModCtrl|key.ModShift {
		return ev, false // for the window
	}
	switch e.Name {
	case key.NameDeleteBackward:
		ev.Key = "Backspace"
	case key.NameDeleteForward:
		ev.Key = "Delete"
	case key.NameEscape:
		ev.Key = "Escape"
	case key.NameTab:
		ev.Key = "Tab"
	case "Z", "Y":
		if !e.Modifiers.Contain(short) || mac && e.Name == "Y" {
			return ev, false
		}
		if ev.Key = "Undo"; ev.Shift || e.Name == "Y" {
			ev.Key = "Redo"
		}
	case "B", "I", "U":
		if e.Modifiers != short {
			return ev, false
		}
		ev.Key = map[key.Name]string{"B": "Bold", "I": "Italic", "U": "Underline"}[e.Name]
	default:
		ev.Key = selectKeys[e.Name]
	}
	if mac && e.Modifiers.Contain(short) {
		switch ev.Key {
		case "ArrowLeft":
			ev.Key = "Home"
		case "ArrowRight":
			ev.Key = "End"
		case "ArrowUp":
			ev.Key, ev.Word = "Home", true
		case "ArrowDown":
			ev.Key, ev.Word = "End", true
		}
	}
	return ev, ev.Key != ""
}

// selectKeys are the keys that a drop-down takes.
var selectKeys = map[key.Name]string{
	key.NameDownArrow: "ArrowDown", key.NameUpArrow: "ArrowUp", key.NameLeftArrow: "ArrowLeft", key.NameRightArrow: "ArrowRight",
	key.NamePageDown: "PageDown", key.NamePageUp: "PageUp", key.NameHome: "Home", key.NameEnd: "End",
	key.NameReturn: "Enter", key.NameEnter: "Enter",
}

func (w *Tab) handleWebKey(gtx layout.Context, e key.Event, viewCSSH float64) {
	if commandIn(shortcuts(), e) == cmdAddress {
		w.command(gtx, cmdAddress)
		return
	}
	ws := &w.web
	if ws.page == nil {
		return
	}
	inText := ws.takesText(ws.focused)
	if inText && modifierNames[e.Name] == "" {
		if ev, ok := fieldKey(e); ok {
			w.pressInput(e, ev)
			return
		}
		if e.Name == "A" && e.Modifiers == key.ModShortcut {
			w.pressInput(e, content.KeyInputEvent{Key: "SelectAll"})
			return
		}
	}
	if modifierNames[e.Name] != "" || w.isChord(e) || isFunctionKey(e.Name) {
		w.tellKey(gtx, e)
		return
	}
	_, again := ws.down[e.Name]
	if inText {
		return
	}
	if ws.page.TakesArrows(ws.focused) {
		if k := selectKeys[e.Name]; k != "" {
			w.pressInput(e, content.KeyInputEvent{Key: k})
			return
		}
		if txt := printableKeyText(e); txt != "" {
			w.pressInput(e, content.KeyInputEvent{Text: txt})
			return
		}
	}
	ev := pageKey(e)
	if ev.Key == "" && ev.Text == "" {
		return
	}
	ev.Again = again
	w.keyIsDown(e.Name, ev)
	ws.used = true
	w.script(func(p *content.Page, focused *dom.Node) content.ClickResult {
		return p.KeyDown(focused, ev)
	}, func(res content.ClickResult) {
		w.applyWebResult(res, 0)
		if res.Default {
			ws.scrollKeys = append(ws.scrollKeys, e)
		}
		w.poke()
	})
	w.runScrollKeys(gtx, viewCSSH)
}

// pageNames are the keys that have a name of their own in a page's events, or
// "" for those that only the window hears of.
var pageNames = map[key.Name]string{
	key.NameUpArrow: "ArrowUp", key.NameDownArrow: "ArrowDown", key.NameLeftArrow: "ArrowLeft", key.NameRightArrow: "ArrowRight",
	key.NameHome: "Home", key.NameEnd: "End", key.NamePageUp: "PageUp", key.NamePageDown: "PageDown",
	key.NameReturn: "Enter", key.NameEnter: "Enter", key.NameTab: "Tab", key.NameEscape: "Escape",
	key.NameDeleteBackward: "Backspace", key.NameDeleteForward: "Delete",
	key.NameF1: "F1", key.NameF2: "F2", key.NameF3: "F3", key.NameF4: "F4", key.NameF5: "F5", key.NameF6: "F6",
	key.NameF7: "F7", key.NameF8: "F8", key.NameF9: "F9", key.NameF10: "F10", key.NameF11: "F11", key.NameF12: "F12",
}

// pageKey is e for a page whose focus isn't in a text field.
func pageKey(e key.Event) content.KeyInputEvent {
	ev := content.KeyInputEvent{Key: pageNames[e.Name], Shift: e.Modifiers.Contain(key.ModShift), Held: held(e.Modifiers), Down: true}
	if ev.Key == "" {
		ev.Text = printableKeyText(e)
	}
	return ev
}

// keyIsDown notes what the page is to hear when the key is up again.
func (w *Tab) keyIsDown(name key.Name, ev content.KeyInputEvent) {
	if w.web.down == nil {
		w.web.down = map[key.Name]content.KeyInputEvent{}
	}
	w.web.down[name] = ev
	if name == key.NameShift {
		w.web.mouse.held.Shift = true // the cursor on a device says so
	}
}

func (w *Tab) pageEscape() {
	ev := content.KeyInputEvent{Key: "Escape"}
	w.keyIsDown(key.NameEscape, ev)
	w.webKeyInput(ev)
}

func (w *Tab) webKeyUp(e key.Event) {
	ws := &w.web
	if ws.typedKey.Name == e.Name { // its text comes later than this
		ws.typedKey = key.Event{}
	}
	if e.Name == key.NameShift {
		ws.mouse.held.Shift = false
	}
	ev, ok := ws.down[e.Name]
	if !ok || ws.page == nil {
		return
	}
	delete(ws.down, e.Name)
	ev.Shift, ev.Held, ev.Again, ev.Told = e.Modifiers.Contain(key.ModShift), held(e.Modifiers), false, false
	switch modifierNames[e.Name] { // it no longer is
	case "Shift":
		ev.Shift, ev.Held.Shift = false, false
	case "Control":
		ev.Held.Ctrl = false
	case "Alt":
		ev.Held.Alt = false
	case "Meta":
		ev.Held.Meta = false
	}
	w.script(func(p *content.Page, focused *dom.Node) content.ClickResult {
		return p.KeyUp(focused, ev)
	}, func(res content.ClickResult) {
		w.applyWebResult(res, 0)
		w.poke()
	})
}

// runScrollKeys scrolls by the keys that the page has left to the window.
func (w *Tab) runScrollKeys(gtx layout.Context, viewCSSH float64) {
	keys := w.web.scrollKeys
	w.web.scrollKeys = nil
	page := math.Max(120, viewCSSH*0.875)
	for _, e := range keys {
		far, dy := e.Modifiers.Contain(key.ModShortcut), 0.0
		switch e.Name {
		case key.NameLeftArrow, key.NameRightArrow:
			if dx := 40.0; !far && e.Name == key.NameRightArrow {
				w.scrollAcross(dx, true)
			} else if !far {
				w.scrollAcross(-dx, true)
			}
			continue
		case key.NameDownArrow:
			dy = 56
		case key.NameUpArrow:
			dy = -56
		case key.NamePageDown:
			dy = page
		case key.NamePageUp:
			dy = -page
		case key.NameSpace:
			dy = page
			if e.Modifiers.Contain(key.ModShift) {
				dy = -page
			}
		case key.NameHome:
			dy = math.Inf(-1)
		case key.NameEnd:
			dy = math.Inf(1)
		default:
			continue
		}
		if far && (e.Name == key.NameUpArrow || e.Name == key.NameDownArrow) {
			dy = math.Inf(int(dy))
		}
		w.keyScroll(gtx, dy)
	}
}

// HitTestWeb returns the deepest DOM node under document coordinates (docX, docY).
func (w *Tab) HitTestWeb(docX, docY float64) *dom.Node {
	if w.web.page == nil {
		return nil
	}
	if w.web.box == nil {
		w.EnsureWebLayout(w.web.viewW, w.web.viewH)
	}
	return w.web.page.HitTest(docX, docY)
}

func (w *Tab) clearWebHover() {
	w.web.hoverPtr = false
	w.web.hoverText = false
	w.web.cursor = pointer.CursorDefault
	w.hover = ""
	w.web.tip = tip{}
}

// mouseAt is where the mouse is in the window, for a page that is told at most
// once a frame, and again when it has scrolled under a mouse that is still.
type mouseAt struct {
	at        f32.Point
	in, moved bool
	held      content.Held
	scrollX   float64
	scrollY   float64 // of the page when it was last told or found moved
	since     time.Time
}

// followMouse tells the page where the mouse is now.
func (w *Tab) followMouse(gtx layout.Context, scale float64) {
	ws := &w.web
	m := &ws.mouse
	if ws.away != nil || ws.page == nil {
		return
	}
	due := ws.moveAt.Add(16 * time.Millisecond)
	if m.in && (m.scrollY != ws.scrollY || m.scrollX != ws.scrollX) {
		m.scrollX, m.scrollY, m.since = ws.scrollX, ws.scrollY, gtx.Now
	}
	if !m.moved {
		if m.since.IsZero() {
			return
		}
		due = m.since.Add(100 * time.Millisecond) // it has come to rest
	}
	if gtx.Now.Before(due) {
		gtx.Execute(op.InvalidateCmd{At: due})
		return
	}
	moved := m.moved
	m.moved, m.since = false, time.Time{}
	ws.moveAt = gtx.Now
	// A selection that is dragged past an edge scrolls the page.
	if ws.pressed && ws.page.Selecting() {
		past := min(float64(m.at.Y)/scale, 0) + max(float64(m.at.Y)/scale-ws.viewH, 0)
		if was := ws.scrollY; past != 0 {
			if w.scrollWebBy(max(-60, min(60, past/2))); ws.scrollY != was {
				m.moved = true
				gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(16 * time.Millisecond)})
			}
		}
	}
	if !m.in {
		ws.inner.shown = ws.inner.drag != nil
		if o := w.overlay(); o != nil {
			o.MouseLeave()
		}
		w.clearWebHover()
		w.script(func(p *content.Page, _ *dom.Node) content.ClickResult {
			return content.ClickResult{Changed: p.MouseLeave()}
		}, func(content.ClickResult) {})
		return
	}
	if o := w.overlay(); o != nil && moved && o.MouseMove(float64(m.at.X)/scale, float64(m.at.Y)/scale, m.held) {
		w.clearWebHover()
		return
	}
	ws.inner.bar, ws.inner.shown = ws.page.ScrollBarAt(float64(m.at.X)/scale+ws.scrollX, float64(m.at.Y)/scale+ws.scrollY)
	w.updateWebHover(float64(m.at.X)/scale+ws.scrollX, float64(m.at.Y)/scale+ws.scrollY, moved)
}

// updateWebHover tells the page that the mouse is there: that it has moved, or
// that the page has.
func (w *Tab) updateWebHover(docX, docY float64, moved bool) {
	ws := &w.web
	if ws.page == nil {
		w.clearWebHover()
		return
	}
	if ws.box == nil {
		w.EnsureWebLayout(ws.viewW, ws.viewH)
	}
	// Pages see the mouse as in Chrome: trusted pointer/mouse move, over and
	// out events.
	keys, glass := ws.mouse.held, w.glass(ws.mouse.at)
	w.script(func(p *content.Page, _ *dom.Node) content.ClickResult {
		p.Held = keys
		if !moved {
			return content.ClickResult{Changed: p.MouseRests(docX, docY)}
		}
		p.Glass = glass
		defer func() { p.Glass = nil }()
		return content.ClickResult{Changed: p.MouseMove(docX, docY)}
	}, func(content.ClickResult) { w.showHover(docX, docY) })
}

// showHover shows what is under the mouse.
func (w *Tab) showHover(docX, docY float64) {
	ws := &w.web
	w.clearWebHover()
	href, cursor := ws.page.HoverInfo(docX, docY)
	if href != "" {
		w.hover = strings.TrimSpace(href)
	}
	if n, says := ws.page.Tooltip(docX, docY); n != nil {
		ws.tip = tip{n, says}
	}
	ws.cursor = cursors[cursor]
	switch cursor {
	case "pointer", "zoom-in", "zoom-out": // Gio has no magnifying glass
		ws.hoverPtr = true
	case "text":
		ws.hoverText = true
	}
}

func (w *Tab) showActionToast(msg string, dur time.Duration) {
	w.web.actionToast = msg
	w.web.actionUntil = time.Now().Add(dur)
	w.poke()
}

func (w *Tab) paintActionToast(gtx layout.Context, size image.Point) {
	ws := &w.web
	if ws.actionToast == "" {
		return
	}
	if !ws.actionUntil.IsZero() && gtx.Now.After(ws.actionUntil) {
		ws.actionToast = ""
		ws.actionUntil = time.Time{}
		return
	}
	margin := gtx.Dp(10)
	maxW := size.X - 2*margin
	if maxW < gtx.Dp(120) {
		return
	}
	pgtx := gtx
	pgtx.Constraints = layout.Constraints{Max: image.Pt(maxW, gtx.Dp(36))}
	m := op.Record(pgtx.Ops)
	d := layout.Inset{Left: 12, Right: 12, Top: 6, Bottom: 6}.Layout(pgtx, func(gtx layout.Context) layout.Dimensions {
		return w.text(gtx, ws.actionToast, sans, 12, w.pal.ink, font.Bold)
	})
	call := m.Stop()
	if d.Size.X <= 0 || d.Size.Y <= 0 {
		return
	}
	pillW := min(d.Size.X, maxW)
	pillH := d.Size.Y
	pillSz := image.Pt(pillW, pillH)
	pos := image.Pt((size.X-pillW)/2, margin)
	st := op.Offset(pos).Push(gtx.Ops)
	r := gtx.Dp(8)
	rrect(gtx, pillSz, r, w.pal.accent)
	if pillSz.X > 4 && pillSz.Y > 4 {
		in := op.Offset(image.Pt(2, 2)).Push(gtx.Ops)
		rrect(gtx, pillSz.Sub(image.Pt(4, 4)), max(1, r-2), withAlpha(w.pal.head, 0xf8))
		in.Pop()
	}
	cl := clip.Rect{Max: pillSz}.Push(gtx.Ops)
	call.Add(gtx.Ops)
	cl.Pop()
	st.Pop()
	if !ws.actionUntil.IsZero() {
		gtx.Execute(op.InvalidateCmd{At: ws.actionUntil})
	}
}

func docRectToViewport(box [4]float64, scrollX, scrollY, scale float64, size image.Point) image.Rectangle {
	x0 := int(math.Floor((box[0] - scrollX) * scale))
	y0 := int(math.Floor((box[1] - scrollY) * scale))
	x1 := int(math.Ceil((box[0] + box[2] - scrollX) * scale))
	y1 := int(math.Ceil((box[1] + box[3] - scrollY) * scale))
	return image.Rect(x0, y0, x1, y1).Intersect(image.Rectangle{Max: size})
}

// ClickWeb performs hit-testing at document CSS coordinates (docX, docY) via
// content.Page.Click, updating focus, form state, scroll position, and
// navigating links or submitting forms. It returns the resolved target URL if a
// navigation or form submission occurred.
func (w *Tab) ClickWeb(docX, docY float64, mods key.Modifiers) string {
	to := ""
	w.takeBack(-1)
	w.click(docX, docY, mods, func(url string) { to = url }, (*content.Page).Click)
	w.takeBack(-1)
	return to
}

// click gives the page a click, or only the press that begins one, by do, and
// tells went, if there is one, where that led.
func (w *Tab) click(docX, docY float64, mods key.Modifiers, went func(url string), do func(p *content.Page, docX, docY float64, focused *dom.Node) content.ClickResult) {
	ws := &w.web
	if went == nil {
		went = func(string) {}
	}
	if ws.page == nil {
		return
	}
	if ws.box == nil {
		w.EnsureWebLayout(ws.viewW, ws.viewH)
	}
	ws.inner.keys = ws.page.HitTest(docX, docY)
	w.poke()
	ws.used = true
	ws.pressed = true
	w.script(func(p *content.Page, focused *dom.Node) content.ClickResult {
		return do(p, docX, docY, focused)
	}, func(res content.ClickResult) { went(w.applyWebResult(res, mods)) })
}

func (w *Tab) applyWebResult(res content.ClickResult, mods key.Modifiers) string {
	ws := &w.web
	if res.Blur {
		if ws.focused != nil {
			ws.focused = nil
			ws.dirtyLayout = true
			ws.dirtyPaint = true
		}
	} else if res.Focus != nil {
		if ws.focused != res.Focus {
			ws.focused = res.Focus
			ws.caretAt = time.Now()
			ws.dirtyLayout = true
			ws.dirtyPaint = true
		}
	}
	if res.Navigate == "" && res.Post == nil {
		w.syncWebFocus()
	}
	if res.Changed {
		ws.dirtyLayout = true
		ws.dirtyPaint = true
	}
	if res.ScrollTo != nil {
		w.scrollWebBy(*res.ScrollTo - ws.scrollY)
	}
	if res.Post != nil {
		w.navigateFormPost(*res.Post)
		return res.Post.URL
	}
	if res.Navigate != "" {
		resolved := strings.TrimSpace(res.Navigate)
		if !ws.page.Leads(resolved) {
			return ""
		}
		switch {
		case mods.Contain(key.ModShortcut | key.ModShift):
			w.win.openTabFrom(res.From, resolved, true)
		case mods.Contain(key.ModShortcut):
			w.win.openTabFrom(res.From, resolved, false)
		case mods.Contain(key.ModShift):
			w.win.openWindowFrom(res.From, resolved)
		default:
			w.navigateFrom(res.From, resolved, true)
		}
		return resolved
	}
	return ""
}

// TypeWebText appends text to the currently focused text input or textarea and
// notifies QuickJS via content.Page.KeyInput.
func (w *Tab) TypeWebText(text string) {
	w.takeBack(-1)
	w.typeText(text)
	w.takeBack(-1)
}

func (w *Tab) typeText(text string) {
	ws := &w.web
	if ws.page == nil || ws.focused == nil || text == "" {
		return
	}
	w.webKeyInput(content.KeyInputEvent{Text: text})
}

// BackspaceWebText deletes the last rune from the currently focused text input
// via content.Page.KeyInput.
func (w *Tab) BackspaceWebText() {
	ws := &w.web
	if ws.page == nil || ws.focused == nil {
		return
	}
	w.webKeyInput(content.KeyInputEvent{Key: "Backspace"})
}

// webKeyInput sends one keystroke to the focused element and acknowledges
// it: the viewport repaints this frame and the caret shows solid.
func (w *Tab) webKeyInput(ev content.KeyInputEvent) {
	ws := &w.web
	ws.used = true
	w.script(func(p *content.Page, focused *dom.Node) content.ClickResult {
		res := p.KeyInput(focused, ev)
		res.Changed = true
		return res
	}, func(res content.ClickResult) {
		ws.caretAt = time.Now()
		w.applyWebResult(res, 0)
		w.poke()
	})
}

func (w *Tab) setWebFocused(n *dom.Node) {
	ws := &w.web
	if ws.focused == n {
		return
	}
	ws.focused = n
	ws.dirtyLayout = true
	ws.dirtyPaint = true
	if ws.page != nil && ws.page.Runtime != nil && ws.page.JSDOM != nil && n != nil {
		id := ws.page.JSDOM.ID(n)
		_, _ = ws.page.Runtime.Call("__focusByID", id)
	}
}

// SubmitWebForm dispatches a cancelable JS submit event and, if not prevented,
// serializes the form's inputs and navigates (GET) or submits (POST via
// content.LoadFormPost).
func (w *Tab) SubmitWebForm(form, submitter *dom.Node) string {
	ws := &w.web
	if form == nil || ws.page == nil {
		return ""
	}
	if ws.page.Runtime != nil && ws.page.JSDOM != nil {
		fid := ws.page.JSDOM.ID(form)
		sid := 0
		if submitter != nil {
			sid = ws.page.JSDOM.ID(submitter)
		}
		val, err := ws.page.Runtime.Call("__submitForm", fid, sid)
		if ws.page.ConsumeDOMChanged() {
			ws.dirtyLayout, ws.dirtyPaint = true, true
		}
		if ws.page.PendingPost != nil {
			sub := *ws.page.PendingPost
			ws.page.PendingPost = nil
			w.navigateFormPost(sub)
			return sub.URL
		}
		if next := strings.TrimSpace(ws.page.PendingNav); next != "" {
			ws.page.PendingNav = ""
			resolved := strings.TrimSpace(next)
			w.navigateFrom(ws.page.Referral(resolved, nil), resolved, true)
			return resolved
		}
		if err == nil && fmt.Sprint(val) == "0" {
			return ""
		}
	}

	to, post := ws.page.FormRequest(form, submitter)
	if post != nil {
		w.navigateFormPost(*post)
		return post.URL
	}
	if to != "" {
		w.navigateFrom(ws.page.Referral(to, form), to, true)
	}
	return to
}

func (w *Tab) webFetcher(ctx context.Context) *fetch.Fetcher {
	f := w.win.ensureFetcher()
	if st := w.opt.Store; st != nil {
		if f.Cookies == nil {
			if jar, err := cookies.OpenCookieJarStore(ctx, st); err == nil {
				f.SetCookieJar(jar)
			}
		} else if !f.Cookies.HasStore() {
			_ = f.Cookies.AttachStore(ctx, st)
		}
	}
	return f
}

func (w *Tab) navigateFormPost(sub content.FormSubmission) {
	if !w.mayGo(false, func() { w.navigateFormPost(sub) }) {
		return
	}
	prevBar := w.addressNow()
	if sub.InPlace && w.at < len(w.history) {
		w.mark()
		was := w.history[w.at]
		w.history[w.at] = sub.URL
		w.places.forget(w.at)
		w.setStep(w.at, w.newDocHere(was, sub.URL))
	} else {
		w.passBy()
		w.mark()
		w.push(sub.URL, w.newDoc())
	}
	past := w.past()
	ctx, load := w.begin()
	w.seq++
	seq := w.seq
	w.blocked.clear()
	delete(w.froms, w.at) // sub says what led here
	w.ledBy(&sub.From)
	w.loading, w.started = true, time.Now()
	w.answered.Store(false)
	w.sentOn()
	w.setAddress(sub.URL)
	w.opt.Go("gomium-post", func() {
		view := w.awaitView(ctx)
		view.past = past
		page, dl, rawSize, finalURL, err := w.loadWeb(ctx, load, sub.Request(), sub.From, view, seq, true)
		l := loaded{seq: seq, target: finalURL, webPage: page, download: dl, rawSize: rawSize, pushedHistory: true, prevBar: prevBar,
			stopped: page == nil && dl == nil && (load.Err() != nil || err == errStays || aborted(err)), err: err}
		if page == nil && dl == nil && !l.stopped {
			l.webPage = w.errorPage(ctx, load, view, finalURL, err, true)
		}
		select {
		case w.pages <- l:
		case <-ctx.Done():
			if l.webPage != nil && !l.webPage.Live() { // or the window has it
				w.toolsLose(l.webPage)
				_ = l.webPage.Close()
			}
			return
		}
		w.poke()
	})
}

func findBoxForNode(root *weblayout.Box, target *dom.Node) *weblayout.Box {
	return weblayout.FindBox(root, target)
}

// resolveWebHref resolves href against page.
func resolveWebHref(page *content.Page, href string) string {
	href = strings.TrimSpace(href)
	if href == "" {
		return ""
	}
	if isBuiltInURL(href) || strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") || strings.HasPrefix(href, "file://") {
		return href
	}
	if page != nil {
		if resolved, err := page.Resolve(href); err == nil && resolved != "" {
			return strings.TrimSpace(resolved)
		}
		return ""
	}
	return href
}

func ancestorTag(n *dom.Node, tag string) *dom.Node {
	for cur := n; cur != nil; cur = cur.Up() {
		if cur.Type == dom.TypeElement && cur.Tag == tag {
			return cur
		}
	}
	return nil
}

func isTextInput(n *dom.Node) bool {
	if n == nil || n.Type != dom.TypeElement {
		return false
	}
	if n.Tag == "textarea" {
		return true
	}
	if n.Tag != "input" {
		return false
	}
	t := strings.ToLower(strings.TrimSpace(n.Get("type")))
	switch t {
	case "", "text", "search", "url", "email", "password", "tel", "number":
		return true
	}
	return false
}

// takesText reports whether what is typed goes to n: a text field, or the one
// that has the focus in a frame.
func (ws *webState) takesText(n *dom.Node) bool {
	return isTextInput(n) || ws.page.Typing(n)
}

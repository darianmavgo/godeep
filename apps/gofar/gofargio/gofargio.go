// Package gofargio is GoFar in a Gio window: a browser laid out like
// sqlswift. A Banquet bar across the top (the address: a URL, a path or a
// Banquet URL into a SQLite file), a 255 dp navigator on the left (the
// page's outline, links and images, or the dataset's tables), the page or
// the grid in the middle, and a status bar with a timing badge.
//
// HTML and web pages are rendered by pkg/web/content (Blink DOM/CSS +
// QuickJS) via Page.RenderViewport into a Gio image widget; a SQLite file
// is a grid of one Banquet query, and non-HTML files fall back to gofar.
// One goroutine, the window's, owns all of it: loads run on goroutines
// Options.Go starts and hand their results back over channels, waking the
// window.
package gofargio

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/image/draw"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/apps/gofar"
	house "godeep/kernel/style"
	"godeep/pkg/settings"
	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
	"godeep/pkg/web/webrtc"
)

// Options are what the window needs from its host.
type Options struct {
	// Open reads a target as typed in the bar (a URL, a path, a domain,
	// a Banquet URL) without its images.
	Open func(ctx context.Context, target string) (*gofar.Document, error)
	// Images loads doc's inline images (gofar.LoadImages), calling put
	// for each from its own goroutine.
	Images func(ctx context.Context, doc *gofar.Document, put func(src string, img image.Image))
	// ReadFile reads a local/VFS path (used for local .html files).
	ReadFile func(ctx context.Context, path string) ([]byte, error)
	// SaveDownload, when set, persists a downloaded response body (e.g.
	// Content-Disposition: attachment or binary MIME type) and returns the
	// saved path.
	SaveDownload func(ctx context.Context, filename string, data []byte) (savedPath string, err error)
	// Fetcher performs HTTP(S) requests with uTLS impersonation and cookies
	// for pkg/web/content. When nil, Window creates a default Chrome Fetcher.
	Fetcher *fetch.Fetcher
	// Store is the optional persistent godeep.db store for origin storage.
	Store *settings.Store
	// OnYouTube, when set, is invoked when navigating to a YouTube video URL
	// (youtube.com/watch?v=..., youtu.be/..., youtube.com/shorts/...) so the
	// host can open it directly in godeep's hardware AVD video player.
	OnYouTube func(url string)
	// BindWebRTC, when set, is invoked whenever JS creates an RTCPeerConnection
	// so the host can attach a live hardware MediaBridge to it.
	BindWebRTC func(ctx context.Context, mgr *webrtc.Manager, pcID string) error
	// Sound plays the sound of <video> and <audio>; nil leaves them silent.
	Sound content.SoundFunc
	// SoundDelay is how long after Sound takes a sample it is heard.
	SoundDelay time.Duration
	// VideoDecoder decodes H.264 in hardware; nil leaves pages with AV1.
	VideoDecoder content.VideoDecoderFunc
	// Fullscreen gives the window the whole screen for a page that asks; nil
	// leaves such a page with the whole window.
	Fullscreen *Fullscreen
	// OnCustomize, when set, opens godeep's appearance settings.
	OnCustomize func()
	// Go starts fn on a goroutine accounted to the window's process.
	Go func(name string, fn func())
	// Close closes the window.
	Close func()
}

// Fullscreen is how the window gets the whole screen: Set asks for it, On
// reports whether it has it.
type Fullscreen struct {
	Set func(on bool)
	On  func() bool
}

// Sizes, from sqlswift's design tokens (config/seed.sql).
const (
	statusH   = unit.Dp(22)
	sideW     = unit.Dp(255)
	rowH      = unit.Dp(28)
	cellPadX  = unit.Dp(10)
	gutterW   = unit.Dp(64)
	colMinW   = unit.Dp(56)
	colMaxW   = unit.Dp(460)
	pageMaxW  = unit.Dp(760) // a page's text column
	indentW   = unit.Dp(22)
	maxImageW = 1600 // pixels an image keeps after loading
)

// palette is what the window is painted in (pick, in chrome.go).
type palette struct {
	light                                        bool
	page, bar, strip, field, chip                color.NRGBA
	ink, icon, dim, off                          color.NRGBA // text, buttons, details, a button that does nothing now
	rule, ruleStrong, head, chosen, accent, link color.NRGBA
	code                                         color.NRGBA
	body                                         color.NRGBA // a page's running text
}

func rgb(c uint32) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 0xff}
}

// Tables and tools are in the theme's face; the window, as Chromium's, and a
// page's running text are in a proportional one.
var (
	sans  = font.Font{}
	mono  = font.Font{}
	prose = font.Font{Typeface: "Go"}
)

// Tab is one tab's state: its page, history and loads.
type Tab struct {
	win  *Window
	seat *content.Window // the tab as scripts of others know it
	th   *material.Theme
	opt  Options
	pal  palette
	wake chan struct{}

	ctx      context.Context // ends when the window closes
	stop     context.CancelFunc
	cancel   context.CancelFunc // the running load
	seq      int
	pages    chan loaded
	previews chan loadedPreview
	imgs     chan loadedImage
	loading  bool
	started  time.Time
	took     time.Duration

	bar                         widget.Editor
	address                     string // what the bar shows, unless something is typed in it
	typed                       bool   // the person has changed the bar and pressed neither Enter nor Escape
	byPage                      bool   // the page sends the tab on, and not the person
	omni                        omniboxPointer
	backBtn, fwdBtn             widget.Clickable
	accountBtn, menuBtn         widget.Clickable
	reloadBtn, prevBtn, nextBtn widget.Clickable
	starBtn, zoomBtn            widget.Clickable
	history                     []string
	at                          int // history[at] is shown
	places                      places

	web           webState
	find          findState
	devtools      devToolsState
	ac            autocompleteState
	downloadToast downloadToastState
	popups        popupBar
	behind        atomic.Bool // another tab is shown
	shownAt       time.Time   // when it was last the one shown
	unseenAt      time.Time   // when its scripts last ran behind another tab

	doc    *gofar.Document
	err    error
	rows   []row
	images map[string]paint.ImageOp
	sizes  map[string]image.Point

	pageList, sideList widget.List
	gridList           layout.List
	links              map[linkKey]*widget.Clickable
	sideClicks         map[string]*widget.Clickable
	colClicks          []widget.Clickable
	colW               []int // grid column widths, dp
	showSide           bool
	hover              string
}

type loaded struct {
	seq           int
	target        string
	doc           *gofar.Document
	webPage       *content.Page
	download      *downloadResult
	pushedHistory bool
	prevBar       string
	rawSize       int
	err           error
	took          time.Duration
}

type loadedPreview struct {
	seq   int
	img   *image.NRGBA
	title string
}

type loadedImage struct {
	seq int
	src string
	img image.Image
}

type linkKey struct {
	b      *gofar.Block
	span   int
	word   int
	row    int
	inCell bool
}

// newTab makes a tab of win and starts loading target.
// newTab makes a tab of the window seat, or of a new one.
func newTab(win *Window, seat *content.Window) *Tab {
	if seat == nil {
		seat = win.windows.New()
	}
	ctx, stop := context.WithCancel(context.Background())
	w := &Tab{
		win: win, seat: seat, th: win.th, opt: win.opt, pal: win.pal,
		wake: win.wake,
		ctx:  ctx, stop: stop,
		pages:    make(chan loaded, 4),
		previews: make(chan loadedPreview, 4),
		imgs:     make(chan loadedImage, 64),
		links:    map[linkKey]*widget.Clickable{}, sideClicks: map[string]*widget.Clickable{},
		images: map[string]paint.ImageOp{}, sizes: map[string]image.Point{},
		showSide: win.showSide,
	}
	w.bar.SingleLine, w.bar.Submit = true, true
	w.pageList.Axis = layout.Vertical
	w.sideList.Axis = layout.Vertical
	w.gridList.Axis = layout.Vertical
	w.find.init()
	w.devtools.init()
	w.ac.init()
	w.web.zoom = 1.0
	return w
}

// close stops the tab's loads and releases any live JS runtime.
func (w *Tab) close() {
	w.seat.Closed()
	w.stop()
	w.web.reset()
	w.find.reset()
}

// WebPage returns the tab's active page, or nil for non-HTML targets. It waits
// for the page's tasks to end.
func (w *Tab) WebPage() *content.Page {
	w.takeBack(-1)
	return w.web.page
}

// title is what the tab strip shows.
func (w *Tab) title() string {
	switch {
	case w.loading && strings.TrimSpace(w.web.previewTitle) != "":
		return strings.TrimSpace(w.web.previewTitle)
	case strings.TrimSpace(w.web.title()) != "":
		return strings.TrimSpace(w.web.title())
	case w.web.url() != "":
		return w.web.url()
	case w.doc != nil && w.doc.Grid != nil:
		return w.doc.Grid.Banquet.Table + " · " + base(w.doc.Grid.Banquet.Dataset)
	case w.doc != nil && strings.TrimSpace(w.doc.Title) != "":
		return strings.TrimSpace(w.doc.Title)
	case w.err != nil:
		return "Could not open it"
	case w.loading && w.addressNow() != "":
		return w.addressNow()
	}
	return "New Tab"
}

func (w *Tab) poke() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// navigate loads target; push adds it to the history.
func (w *Tab) navigate(target string, push bool) {
	target = strings.TrimSpace(target)
	if target == "" {
		return
	}
	w.sentOn()
	if to, done := w.startPageAction(target); done {
		return
	} else if to != target {
		target, push = to, push && to != HomeURL
	}
	if isYouTubeCardURL(target) {
		if w.opt.OnYouTube != nil {
			w.setAddress(target)
			w.opt.OnYouTube(target)
			return
		}
	}
	prevBar := w.addressNow()
	if push {
		w.history = append(w.history[:min(w.at+1, len(w.history))], target)
		w.at = len(w.history) - 1
		w.places.drop(w.at)
	}
	if w.cancel != nil {
		w.cancel()
	}
	ctx, cancel := context.WithCancel(w.ctx)
	w.cancel = cancel
	w.seq++
	seq := w.seq
	w.popups.asks = nil // before the next page asks
	w.ac.dismiss()
	w.web.previewImg = nil
	w.web.previewTitle = ""
	w.loading, w.started = true, time.Now()
	w.setAddress(addressText(target))
	bms, hist := w.win.snapshotBrowserData()
	onPreview := w.previewCallback(ctx, seq)
	if !push && w.placeOf(w.at) > 0 { // it shows the top
		onPreview = nil
	}
	w.opt.Go("gofar-load", func() {
		start := time.Now()
		doc, page, dl, rawSize, finalTarget, err := w.loadTarget(ctx, target, w.awaitView(ctx), bms, hist, onPreview)
		l := loaded{
			seq:           seq,
			target:        finalTarget,
			doc:           doc,
			webPage:       page,
			download:      dl,
			pushedHistory: push,
			prevBar:       prevBar,
			rawSize:       rawSize,
			err:           err,
			took:          time.Since(start),
		}
		select {
		case w.pages <- l:
		case <-ctx.Done():
			if page != nil {
				_ = page.Close()
			}
			return
		}
		w.poke()
		if err != nil || doc == nil || doc.Kind != gofar.KindHTML || w.opt.Images == nil {
			return
		}
		w.opt.Images(ctx, doc, func(src string, img image.Image) {
			img = shrink(img)
			select {
			case w.imgs <- loadedImage{seq: seq, src: src, img: img}:
				w.poke()
			case <-ctx.Done():
			}
		})
	})
}

// shrink scales an image wider than maxImageW down once, so frames don't
// scale the whole of it every time.
func shrink(img image.Image) image.Image {
	b := img.Bounds()
	if b.Dx() <= maxImageW {
		return img
	}
	h := max(1, b.Dy()*maxImageW/b.Dx())
	dst := image.NewRGBA(image.Rect(0, 0, maxImageW, h))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}

// receive takes the finished loads: pages first, then first-paint previews,
// then a page's images.
func (w *Tab) receive() {
	for {
		select {
		case l := <-w.pages:
			w.showPage(l)
			continue
		default:
		}
		select {
		case pv := <-w.previews:
			if pv.seq == w.seq && w.loading && pv.img != nil {
				w.web.previewImg = pv.img
				w.web.held = nil // those were for the page before
				w.web.previewOp = paint.NewImageOp(pv.img)
				w.web.previewTitle = pv.title
			}
			continue
		default:
		}
		select {
		case li := <-w.imgs:
			if li.seq == w.seq {
				w.images[li.src] = paint.NewImageOp(li.img)
				w.sizes[li.src] = li.img.Bounds().Size()
			}
		default:
			return
		}
	}
}

// showPage shows a loaded page.
func (w *Tab) showPage(l loaded) {
	if l.seq != w.seq {
		if l.webPage != nil {
			_ = l.webPage.Close()
		}
		return
	}
	w.loading, w.took = false, l.took
	if l.download != nil {
		if l.pushedHistory && len(w.history) > 0 && w.at == len(w.history)-1 {
			w.history = w.history[:len(w.history)-1]
			if w.at > 0 {
				w.at--
			}
		}
		if w.at >= 0 && w.at < len(w.history) {
			w.setAddress(addressText(w.history[w.at]))
		} else {
			w.setAddress(l.prevBar)
		}
		w.showDownloadToast(l.download)
		w.onlyDownloaded()
		return
	}
	var held []heldEvent
	if w.web.previewImg != nil {
		held = w.web.held
	}
	w.keepPlace()
	w.web.reset()
	w.web.held = held
	w.find.reset()
	w.web.page = l.webPage
	w.web.rawBytes = l.rawSize
	w.web.dirtyLayout = l.webPage != nil
	w.web.dirtyPaint = l.webPage != nil
	w.doc, w.err = l.doc, l.err
	w.rows, w.colW = nil, nil
	w.links = map[linkKey]*widget.Clickable{}
	w.images = map[string]paint.ImageOp{}
	w.sizes = map[string]image.Point{}
	w.pageList.Position = layout.Position{}
	w.gridList.Position = layout.Position{}
	w.hover = ""
	if l.webPage != nil {
		if y, been := w.places.y[w.at]; been {
			w.web.goal.y = y
		} else {
			w.web.goal.frag = l.webPage.Fragment()
		}
		w.places.shown = w.at + 1
		w.web.opened = true
		w.syncWebFocus()
		shown := l.target
		if shown == "" {
			shown = l.webPage.URL
		}
		if w.at >= 0 && w.at < len(w.history) {
			w.history[w.at] = shown
		}
		w.setAddress(addressText(shown))
		if l.err == nil {
			w.win.recordHistory(shown, w.title())
		}
		return
	}
	if l.doc == nil {
		return
	}
	shown := l.doc.Target
	if g := l.doc.Grid; g != nil {
		shown = g.Banquet.String()
	}
	if w.at < len(w.history) {
		w.history[w.at] = shown
	}
	w.setAddress(shown)
	if l.err == nil {
		w.win.recordHistory(shown, w.title())
	}
	if l.doc.Blocks != nil {
		w.rows = flatten(l.doc.Blocks)
	}
}

// frame lays out the tab under the tab strip.
func (w *Tab) frame(gtx layout.Context) {
	w.shownAt = gtx.Now
	w.takeBack(0)
	w.keys(gtx)
	w.buttons(gtx)
	paint.Fill(gtx.Ops, w.pal.page)
	if w.web.full {
		w.content(gtx)
		return
	}
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(w.topBar),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !w.showSide {
						return layout.Dimensions{}
					}
					return w.navigator(gtx)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(w.findBar),
						layout.Flexed(1, w.content),
						layout.Rigid(w.devToolsDrawer),
					)
				}),
			)
		}),
		layout.Rigid(w.downloadToastBar),
		layout.Rigid(w.popupsBar),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if w.grid() == nil { // Chromium has no status bar; a table has its pager
				return layout.Dimensions{}
			}
			return w.statusBar(gtx)
		}),
	)
	w.autocompleteOverlay(gtx)
}

func (w *Tab) keys(gtx layout.Context) {
	event.Op(gtx.Ops, w)
	filters := []event.Filter{
		key.Filter{Name: "L", Required: key.ModShortcut},
		key.Filter{Name: "D", Required: key.ModShortcut},
		key.Filter{Name: "B", Required: key.ModShortcut | key.ModShift},
		key.Filter{Name: "F", Required: key.ModShortcut},
		key.Filter{Name: "R", Required: key.ModShortcut},
		key.Filter{Name: "[", Required: key.ModShortcut},
		key.Filter{Name: "]", Required: key.ModShortcut},
		key.Filter{Name: "=", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "+", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "-", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "0", Required: key.ModShortcut},
		key.Filter{Name: "I", Required: key.ModShortcut | key.ModShift},
		key.Filter{Name: key.NameF12},
		key.Filter{Name: "\\", Required: key.ModShortcut},
	}
	// These are a field's own where they redo and go by words.
	inField := gtx.Focused(&w.web.viewTag) && w.web.typing()
	if !inField || key.ModShortcut != key.ModCtrl {
		filters = append(filters, key.Filter{Name: "Y", Required: key.ModShortcut})
	}
	if !inField || key.ModShortcutAlt != key.ModAlt {
		filters = append(filters, key.Filter{Name: key.NameLeftArrow, Required: key.ModAlt}, key.Filter{Name: key.NameRightArrow, Required: key.ModAlt})
	}
	// Escape in a focused page text field is the field's (it blurs it).
	if !inField {
		filters = append(filters, key.Filter{Name: key.NameEscape})
	}
	// Allow keyboard scrolling immediately when a web page is shown and no
	// text field is focused.
	if w.web.has() && !w.web.hasFocus() && !gtx.Focused(&w.bar) && !gtx.Focused(&w.find.input) && !gtx.Focused(&w.devtools.input) {
		filters = append(filters,
			key.Filter{Name: key.NamePageUp},
			key.Filter{Name: key.NamePageDown},
			key.Filter{Name: key.NameSpace, Optional: key.ModShift},
			key.Filter{Name: key.NameHome},
			key.Filter{Name: key.NameEnd},
			key.Filter{Name: key.NameUpArrow, Optional: key.ModShortcut},
			key.Filter{Name: key.NameDownArrow, Optional: key.ModShortcut},
		)
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case "L":
			gtx.Execute(key.FocusCmd{Tag: &w.bar})
			w.bar.SetCaret(w.bar.Len(), 0)
		case "D":
			w.ToggleBookmark()
		case "Y":
			w.navigate(HistoryURL, true)
		case "B":
			w.navigate(BookmarksURL, true)
		case "F":
			w.OpenFind(gtx)
		case "R":
			w.reload()
		case "I", key.NameF12:
			w.ToggleDevTools(gtx)
		case "[", key.NameLeftArrow:
			w.goBack(-1)
		case "]", key.NameRightArrow:
			w.goBack(1)
		case "=", "+":
			w.ZoomIn()
		case "-":
			w.ZoomOut()
		case "0":
			w.ResetZoom()
		case "\\":
			w.toggleSide()
		case key.NamePageUp:
			w.keyScroll(gtx, -max(120.0, w.web.viewH*0.85))
		case key.NamePageDown:
			w.keyScroll(gtx, max(120.0, w.web.viewH*0.85))
		case key.NameSpace:
			if e.Modifiers.Contain(key.ModShift) {
				w.keyScroll(gtx, -max(120.0, w.web.viewH*0.85))
			} else {
				w.keyScroll(gtx, max(120.0, w.web.viewH*0.85))
			}
		case key.NameHome:
			w.keyScroll(gtx, math.Inf(-1))
		case key.NameEnd:
			w.keyScroll(gtx, math.Inf(1))
		case key.NameUpArrow:
			if e.Modifiers.Contain(key.ModShortcut) {
				w.keyScroll(gtx, math.Inf(-1))
			} else {
				w.keyScroll(gtx, -56)
			}
		case key.NameDownArrow:
			if e.Modifiers.Contain(key.ModShortcut) {
				w.keyScroll(gtx, math.Inf(1))
			} else {
				w.keyScroll(gtx, 56)
			}
		case key.NameEscape:
			if w.web.away != nil { // only the page knows if it takes the key
				w.takeBack(50 * time.Millisecond)
			}
			suggesting := w.ac.open && (gtx.Focused(&w.bar) || !gtx.Focused(&w.web.viewTag) && !w.web.page.TakesEscape())
			w.ac.dismiss()
			if suggesting {
				// That was all.
			} else if w.typed && gtx.Focused(&w.bar) {
				w.typed = false
				w.setAddress(w.address)
				w.bar.SetCaret(w.bar.Len(), 0)
			} else if w.web.page.TakesEscape() {
				w.webKeyInput(content.KeyInputEvent{Key: "Escape"})
			} else if w.find.open {
				w.CloseFind()
				gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
			} else if w.devtools.open {
				w.devtools.open = false
				gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
			} else if w.loading && w.cancel != nil {
				w.cancel()
				w.loading = false
			} else if w.downloadToast.visible {
				w.DismissDownloadToast()
			} else if w.web.has() && !gtx.Focused(&w.bar) {
				w.webKeyInput(content.KeyInputEvent{Key: "Escape"})
			}
		}
	}
	w.handleAutocompleteKeys(gtx)
	for {
		ev, ok := w.bar.Update(gtx)
		if !ok {
			break
		}
		switch s := ev.(type) {
		case widget.ChangeEvent:
			w.typed = true
			w.updateAutocomplete()
		case widget.SubmitEvent:
			dest := s.Text
			if w.ac.open && w.ac.selected >= 0 && w.ac.selected < len(w.ac.items) {
				dest = w.ac.items[w.ac.selected].URL
			}
			w.ac.dismiss()
			w.navigate(dest, true)
			gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
		}
	}
}

func (w *Tab) buttons(gtx layout.Context) {
	w.handleAutocompleteClicks(gtx)
	if w.backBtn.Clicked(gtx) {
		w.goBack(-1)
	}
	if w.fwdBtn.Clicked(gtx) {
		w.goBack(1)
	}
	if w.reloadBtn.Clicked(gtx) {
		if w.loading && w.cancel != nil { // the button is a stop button then
			w.cancel()
			w.loading = false
		} else {
			w.reload()
		}
	}
	if w.starBtn.Clicked(gtx) {
		w.ToggleBookmark()
	}
	if w.zoomBtn.Clicked(gtx) {
		w.ResetZoom()
	}
	if w.downloadToast.visible && w.downloadToast.closeBtn.Clicked(gtx) {
		w.DismissDownloadToast()
	}
	if g := w.grid(); g != nil {
		b := g.Banquet
		n := b.Limit() - b.Start
		if w.prevBtn.Clicked(gtx) && b.Start > 0 {
			b.Start, b.End, b.HasSlice = max(0, b.Start-n), max(0, b.Start-n)+n, true
			w.navigate(b.String(), true)
		}
		if w.nextBtn.Clicked(gtx) && int64(b.Limit()) < g.Total {
			b.Start, b.End, b.HasSlice = b.Limit(), b.Limit()+n, true
			w.navigate(b.String(), true)
		}
	}
}

func (w *Tab) goBack(d int) {
	if i := w.at + d; i >= 0 && i < len(w.history) {
		w.at = i
		w.navigate(w.history[i], false)
	}
}

func (w *Tab) reload() {
	if w.at < len(w.history) {
		w.navigate(w.history[w.at], false)
	}
}

func (w *Tab) grid() *gofar.Grid {
	if w.doc == nil {
		return nil
	}
	return w.doc.Grid
}

// ---- the Banquet bar

func gap(dp unit.Dp) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(gtx.Dp(dp), 0)}
	}
}

func (w *Tab) pill(gtx layout.Context, s string, col color.NRGBA) layout.Dimensions {
	m := op.Record(gtx.Ops)
	d := layout.Inset{Left: 7, Right: 7, Top: 2, Bottom: 2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return w.text(gtx, s, mono, 11, col, font.Normal)
	})
	call := m.Stop()
	w.rounded(gtx, d.Size, w.pal.head)
	call.Add(gtx.Ops)
	return d
}

// progressCyan is the load progress bar's color.
var progressCyan = color.NRGBA{R: 0x22, G: 0xd3, B: 0xee, A: 0xff}

// loadProgress is how far the tab's load is, in [0, 1], and whether to show
// it: 0.15..0.50 while the document, stylesheets and scripts load, 0.55 at
// first paint, 0.60..0.95 while images stream in, hidden when complete.
func (w *Tab) loadProgress(now time.Time) (float64, bool) {
	if w.loading {
		if w.web.previewImg != nil {
			return 0.55, true
		}
		// Creeps towards 0.50 the longer the fetch takes.
		t := now.Sub(w.started).Seconds()
		return 0.15 + 0.35*(1-1/(1+t)), true
	}
	if !w.web.has() {
		return 0, false
	}
	done, total, finished := w.web.shown().AsyncImageProgress()
	if finished || total == 0 {
		return 0, false
	}
	if done == 0 {
		return 0.55, true
	}
	return 0.60 + 0.35*float64(done)/float64(total), true
}

// progress paints a thin cyan load bar along the top of the content area,
// over the page (so showing and hiding it never moves the layout).
func (w *Tab) progress(gtx layout.Context) {
	f, ok := w.loadProgress(gtx.Now)
	if !ok {
		return
	}
	h := gtx.Dp(3)
	width := gtx.Constraints.Max.X
	fill(gtx, withAlpha(progressCyan, 0x40), image.Pt(width, h))
	fill(gtx, progressCyan, image.Pt(int(float64(width)*f), h))
	// Keep animating while the fetch creeps; image arrivals wake the
	// window themselves (content.Options.OnUpdate).
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(100 * time.Millisecond)})
}

// ---- the navigator

type sideItem struct {
	section string // a section header when set
	label   string
	count   string
	active  bool
	key     string
	act     func()
}

func (w *Tab) sideItems() []sideItem {
	var items []sideItem
	add := func(it sideItem) { items = append(items, it) }
	d := w.doc
	switch {
	case w.web.has():
		heads, links := w.webSideItems()
		for _, part := range []struct {
			name  string
			items []sideItem
		}{{"OUTLINE", heads}, {"LINKS", links}} {
			if len(part.items) == 0 {
				continue
			}
			add(sideItem{section: part.name, count: fmt.Sprint(len(part.items))})
			items = append(items, part.items...)
		}
	case d == nil:
	case d.Grid != nil:
		g := d.Grid
		var tables, views []gofar.TableInfo
		for _, t := range g.Tables {
			if t.View {
				views = append(views, t)
			} else {
				tables = append(tables, t)
			}
		}
		add(sideItem{section: strings.ToUpper(base(g.Banquet.Dataset))})
		for _, part := range []struct {
			name string
			ts   []gofar.TableInfo
		}{{"TABLES", tables}, {"VIEWS", views}} {
			if len(part.ts) == 0 {
				continue
			}
			add(sideItem{section: part.name, count: fmt.Sprint(len(part.ts))})
			for _, t := range part.ts {
				next := gofar.Banquet{Dataset: g.Banquet.Dataset, Table: t.Name}
				count := ""
				if t.Rows >= 0 {
					count = short(t.Rows)
				}
				add(sideItem{label: t.Name, count: count, active: t.Name == g.Banquet.Table,
					key: "t:" + t.Name, act: func() { w.navigate(next.String(), true) }})
			}
		}
	case d.Blocks != nil:
		var heads, links, imgs []sideItem
		seen := map[string]bool{}
		for i, r := range w.rows {
			switch {
			case r.kind == gofar.BlockHeading && len(heads) < 60:
				t := spansText(r.spans)
				if t == "" {
					continue
				}
				i := i
				heads = append(heads, sideItem{label: strings.Repeat("  ", max(0, r.level-1)) + t,
					key: fmt.Sprintf("h:%d", i), act: func() { w.pageList.Position = layout.Position{First: i} }})
			case r.kind == gofar.BlockImage:
				i := i
				imgs = append(imgs, sideItem{label: imageName(r.b), key: fmt.Sprintf("i:%d", i),
					act: func() { w.pageList.Position = layout.Position{First: i} }})
			}
			for _, s := range r.spans {
				if s.Href == "" || seen[s.Href] || len(links) >= 80 || strings.HasPrefix(s.Href, "#") {
					continue
				}
				seen[s.Href] = true
				href := gofar.ResolveHref(d.Target, s.Href)
				label := strings.TrimSpace(s.Text)
				if label == "" {
					label = s.Href
				}
				links = append(links, sideItem{label: label, key: "l:" + s.Href, act: func() { w.navigate(href, true) }})
			}
		}
		for _, part := range []struct {
			name  string
			items []sideItem
		}{{"OUTLINE", heads}, {"IMAGES", imgs}, {"LINKS", links}} {
			if len(part.items) == 0 {
				continue
			}
			add(sideItem{section: part.name, count: fmt.Sprint(len(part.items))})
			items = append(items, part.items...)
		}
	}
	if len(w.history) > 1 {
		add(sideItem{section: "HISTORY", count: fmt.Sprint(len(w.history))})
		for i := len(w.history) - 1; i >= 0 && i >= len(w.history)-12; i-- {
			i := i
			add(sideItem{label: w.history[i], active: i == w.at, key: fmt.Sprintf("hist:%d", i),
				act: func() { w.at = i; w.navigate(w.history[i], false) }})
		}
	}
	return items
}

func imageName(b *gofar.Block) string {
	if b.Alt != "" {
		return b.Alt
	}
	return base(b.Src)
}

func base(s string) string {
	s = strings.TrimRight(s, "/")
	if i := strings.LastIndexAny(s, "/:"); i >= 0 && i < len(s)-1 {
		return s[i+1:]
	}
	return s
}

func (w *Tab) navigator(gtx layout.Context) layout.Dimensions {
	width := gtx.Dp(sideW)
	gtx.Constraints = layout.Exact(image.Pt(width, gtx.Constraints.Max.Y))
	fill(gtx, w.pal.head, gtx.Constraints.Max)
	vline(gtx, w.pal.rule, width-1, gtx.Constraints.Max.Y)
	items := w.sideItems()
	if len(items) == 0 {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	for _, it := range items {
		if it.act != nil && w.side(it.key).Clicked(gtx) {
			it.act()
		}
	}
	gtx.Constraints.Max.X -= 1
	layout.UniformInset(8).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(w.th, &w.sideList).Layout(gtx, len(items), func(gtx layout.Context, i int) layout.Dimensions {
			it := items[i]
			if it.section != "" {
				return w.sectionHeader(gtx, it.section, it.count, i > 0)
			}
			return w.sideRow(gtx, it)
		})
	})
	return layout.Dimensions{Size: image.Pt(width, gtx.Constraints.Max.Y)}
}

func (w *Tab) side(key string) *widget.Clickable {
	c := w.sideClicks[key]
	if c == nil {
		c = new(widget.Clickable)
		w.sideClicks[key] = c
	}
	return c
}

// sectionHeader is an uppercase section title with its count on the right.
func (w *Tab) sectionHeader(gtx layout.Context, name, count string, gapAbove bool) layout.Dimensions {
	top := unit.Dp(4)
	if gapAbove {
		top = 14
	}
	return layout.Inset{Top: top, Bottom: 4, Left: 4, Right: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				d := w.text(gtx, name, sans, 11, w.pal.dim, font.Bold)
				d.Size.X = gtx.Constraints.Max.X
				return d
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return w.text(gtx, count, mono, 11, w.pal.dim, font.Normal)
			}),
		)
	})
}

func (w *Tab) sideRow(gtx layout.Context, it sideItem) layout.Dimensions {
	c := w.side(it.key)
	return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(25))
		switch {
		case it.active:
			w.rounded(gtx, sz, w.pal.chosen)
		case c.Hovered():
			w.rounded(gtx, sz, withAlpha(w.pal.ink, 0x14))
		}
		ink, dim := w.pal.ink, w.pal.dim
		gtx.Constraints = layout.Exact(sz)
		layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = sz.Y
					return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return w.text(gtx, it.label, mono, 12.5, ink, font.Normal)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if it.count == "" {
						return layout.Dimensions{}
					}
					return w.text(gtx, it.count, mono, 11, dim, font.Normal)
				}),
			)
		})
		return layout.Dimensions{Size: sz}
	})
}

// ---- the content

func (w *Tab) content(gtx layout.Context) layout.Dimensions {
	size := gtx.Constraints.Max
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	w.measured(gtx)
	switch {
	case w.err != nil:
		w.message(gtx, "Could not open it", w.err.Error())
	case w.loading && w.web.previewImg != nil:
		w.previewView(gtx)
	case !w.web.has() && w.doc == nil && w.loading:
		w.message(gtx, "Loading…", w.addressNow())
	case w.web.has():
		w.webView(gtx)
	case w.doc == nil:
		w.message(gtx, "GoFar", "Type a URL, a path or a Banquet URL in the bar (⌘L).")
	case w.doc.Grid != nil:
		w.gridView(gtx, w.doc.Grid)
	case w.doc.Kind == gofar.KindImage && w.doc.Image != nil:
		w.imageView(gtx)
	case len(w.rows) > 0:
		w.pageView(gtx)
	default:
		w.linesView(gtx)
	}
	w.progress(gtx)
	return layout.Dimensions{Size: size}
}

func (w *Tab) message(gtx layout.Context, title, detail string) {
	layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(560))
		gtx.Constraints.Min = image.Point{}
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return w.text(gtx, title, sans, 20, w.pal.ink, font.Bold)
			}),
			layout.Rigid(gap(8)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Label(w.th, 13, detail)
				l.Font, l.Color, l.Alignment = mono, w.pal.dim, 1 // text.Middle
				return l.Layout(gtx)
			}),
		)
	})
}

// imageView shows an image file, scaled down to fit.
func (w *Tab) imageView(gtx layout.Context) {
	img := w.doc.Image
	src := w.doc.Target
	if _, ok := w.images[src]; !ok {
		img = shrink(img)
		w.images[src] = paint.NewImageOp(img)
		w.sizes[src] = img.Bounds().Size()
	}
	sz := w.sizes[src]
	maxSz := gtx.Constraints.Max.Sub(image.Pt(gtx.Dp(48), gtx.Dp(48)))
	fit := fitIn(image.Pt(gtx.Dp(unit.Dp(sz.X)), gtx.Dp(unit.Dp(sz.Y))), maxSz)
	layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(fit)
		return widget.Image{Src: w.images[src], Fit: widget.Fill}.Layout(gtx)
	})
}

func fitIn(sz, max image.Point) image.Point {
	if sz.X <= 0 || sz.Y <= 0 {
		return image.Point{}
	}
	if sz.X > max.X {
		sz = image.Pt(max.X, sz.Y*max.X/sz.X)
	}
	if sz.Y > max.Y && max.Y > 0 {
		sz = image.Pt(sz.X*max.Y/sz.Y, max.Y)
	}
	return sz
}

// linesView is a text, Markdown, PDF or unreadable SQLite document: its lines.
func (w *Tab) linesView(gtx layout.Context) {
	lines := w.doc.Lines
	material.List(w.th, &w.pageList).Layout(gtx, len(lines), func(gtx layout.Context, i int) layout.Dimensions {
		l := lines[i]
		return layout.Inset{Left: 24, Right: 24, Top: 1}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if l.Text == "" {
				return layout.Dimensions{Size: image.Pt(0, gtx.Dp(10))}
			}
			f, size, col, wt := mono, unit.Sp(13), w.pal.ink, font.Normal
			if l.Heading {
				f, size, wt = sans, 18, font.Bold
			}
			if len(l.Cells) > 0 {
				return w.text(gtx, strings.Join(l.Cells, "  │  "), mono, 13, col, wt)
			}
			lb := material.Label(w.th, size, l.Text)
			lb.Font, lb.Color = f, col
			lb.Font.Weight = wt
			return lb.Layout(gtx)
		})
	})
}

// ---- text helpers

func (w *Tab) text(gtx layout.Context, s string, f font.Font, size unit.Sp, col color.NRGBA, wt font.Weight) layout.Dimensions {
	l := material.Label(w.th, size, s)
	l.Font = f
	l.Font.Weight = wt
	l.Color = col
	l.MaxLines = 1
	gtx.Constraints.Min = image.Point{}
	return l.Layout(gtx)
}

func fill(gtx layout.Context, c color.NRGBA, sz image.Point) {
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

func fillAt(gtx layout.Context, c color.NRGBA, r image.Rectangle) {
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

func hline(gtx layout.Context, c color.NRGBA, y, w int) {
	fillAt(gtx, c, image.Rect(0, y, w, y+1))
}

func vline(gtx layout.Context, c color.NRGBA, x, h int) {
	fillAt(gtx, c, image.Rect(x, 0, x+1, h))
}

func (w *Tab) rounded(gtx layout.Context, sz image.Point, c color.NRGBA) {
	r := gtx.Dp(house.ButtonRadius)
	defer clip.UniformRRect(image.Rectangle{Max: sz}, r).Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

func withAlpha(c color.NRGBA, a uint8) color.NRGBA {
	c.A = a
	return c
}

func thousands(n int64) string {
	s := fmt.Sprint(n)
	var out []byte
	for i := range s {
		if i > 0 && (len(s)-i)%3 == 0 && s[i-1] != '-' {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	return string(out)
}

func short(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 10_000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	}
	return thousands(n)
}

func ms(d time.Duration) string {
	return fmt.Sprintf("%.1f ms", float64(d.Microseconds())/1000)
}

func bytesize(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

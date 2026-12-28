// Package gomiumgio is Gomium in a Gio window, laid out like Chromium: tabs, a
// toolbar with the address field, and the page.
//
// HTML and web pages are rendered by pkg/web/content (Blink DOM/CSS +
// QuickJS) via Page.RenderViewport into a Gio image widget;
// files of other kinds fall back to gomium.
// One goroutine, the window's, owns all of it: loads run on goroutines
// Options.Go starts and hand their results back over channels, waking the
// window.
package gomiumgio

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"strings"
	"sync/atomic"
	"time"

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

	house "godeep/kernel/style"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/devtools"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/webrtc"
)

// Options are what the window needs from its host.
type Options struct {
	// OpenFile is offered every address that isn't on the web, before the tab
	// goes there. It reports whether another app opens it, as Chromium hands
	// files it doesn't show to the system; the tab then stays as it is.
	OpenFile func(target string) bool
	// ReadFile reads a local/VFS path (used for local .html files).
	ReadFile func(ctx context.Context, path string) ([]byte, error)
	// SaveDownload, when set, persists a downloaded response body (e.g.
	// Content-Disposition: attachment or binary MIME type) and returns the
	// saved path.
	SaveDownload func(ctx context.Context, filename string, data []byte) (savedPath string, err error)
	// CreateDownload begins to save a file with nearly that name, for one that
	// comes in parts. nil: it is kept in memory until SaveDownload has it.
	CreateDownload func(ctx context.Context, filename string) (DownloadFile, error)
	// DownloadTo does so in a folder that a client of the developer tools has named. The
	// file takes the place of one with that name.
	DownloadTo func(ctx context.Context, folder, filename string) (DownloadFile, error)
	// SaveAs has the person say where a file goes and under which name, beginning with
	// path, which may be only a name. It is "" if they changed their mind. nil: the files
	// go where SaveDownload has them. WriteFile, which belongs to it, writes a new file,
	// or more at the end of one.
	SaveAs    func(ctx context.Context, path string) (string, error)
	WriteFile func(ctx context.Context, path string, data []byte, more bool) error
	// ChooseFolder has the person choose a folder for the developer tools, "" if they
	// changed their mind, and OpenFolder opens one of the computer. nil: there are none.
	ChooseFolder func(ctx context.Context) (string, error)
	OpenFolder   func(path string) (devtools.Folder, error)
	// ChooseFiles has the person choose files for a page's form; nil: nothing opens.
	ChooseFiles content.ChooseFilesFunc
	// Fetcher performs HTTP(S) requests with uTLS impersonation and cookies
	// for pkg/web/content. When nil, Window creates a default Chrome Fetcher.
	Fetcher *fetch.Fetcher
	// Profile, if not nil, is shared with other windows and has the fetcher
	// (Profiles.Use).
	Profile *Profile
	// Store is the optional persistent godeep.db store for origin storage.
	Store *settings.Store
	// BindWebRTC, when set, is invoked whenever JS creates an RTCPeerConnection
	// so the host can attach a live hardware MediaBridge to it.
	BindWebRTC func(ctx context.Context, mgr *webrtc.Manager, pcID string) error
	// Media is the machine's cameras and microphones, which pages may use once the
	// person allows it; nil: there are none.
	Media content.MediaProvider
	// Sound plays the sound of <video> and <audio>; nil leaves them silent.
	Sound content.SoundFunc
	// SoundDelay is how long after Sound takes a sample it is heard.
	SoundDelay time.Duration
	// SoundClock says the same by the speakers' own clock, if they have one.
	SoundClock func() time.Duration
	// VideoDecoder decodes H.264 in hardware; nil leaves pages with AV1.
	VideoDecoder content.VideoDecoderFunc
	NoVP9        bool               // see content.Options
	MediaKeys    *content.MediaKeys // see content.Options
	// WriteClipboard has what is copied at once, on any goroutine. If nil, Gio has
	// it with the next frame.
	WriteClipboard func(text string)
	// FreeSound lets every page play sound before a click, for tests: Chromium's
	// --autoplay-policy=no-user-gesture-required.
	FreeSound bool
	// Fullscreen gives the window the whole screen for a page that asks; nil
	// leaves such a page with the whole window.
	Fullscreen *Fullscreen
	// Place tells pages where the window is on which screen; it reports false if it
	// can't. Any goroutine may ask. Nil: the screen is as large as the page.
	Place func() (Place, bool)
	// Shape is for clients from outside that move the window; nil: they can't.
	Shape *Shape
	// Frame makes the tab strip the window's title bar; nil when it has another.
	Frame *Frame
	// MediaLog is told the steps of the pages' playback: no names or addresses.
	MediaLog func(string)
	// OnClosed, when set, is called when the window has closed, until ctx ends.
	OnClosed func(ctx context.Context)
	// OnCustomize, when set, opens godeep's appearance settings.
	OnCustomize func()
	// AllowPopups lets scripts open windows without a click, for tests.
	AllowPopups bool
	// Unseen is for a window that isn't on the screen (Headless): nobody can answer there but
	// the clients of the developer tools.
	Unseen bool
	// Go starts fn on a goroutine accounted to the window's process.
	Go func(name string, fn func())
	// Close closes the window.
	Close func()
	// NewWindow opens one more window of this browser on target, an incognito one
	// if it says so (Profiles.UseIncognito). made, if it is set, is called with it
	// before its first frame.
	NewWindow func(target string, incognito bool, made func(*Window))
	// CopiesPictures says that a clipboard.WriteCmd of the type image/png puts
	// a picture in the clipboard. Not every system's window can do that.
	CopiesPictures bool
	// AltGr reports whether the key types a character with AltGr, for systems where that
	// is Ctrl+Alt; nil: it is another key.
	AltGr func(n key.Name, shift bool) bool
	// OpenFloat opens the small window of a video, over all others; nil: pages have
	// no picture in picture.
	OpenFloat func(*Floating)
	// OpenTools opens a window for developer tools that aren't docked; nil: they stay
	// in the tab, below its page.
	OpenTools func(*ToolsWindow)
	// Raise brings this window to the front.
	Raise func()
	// Files is for the files that are saved; nil: they are only named.
	Files *FileManager
	// Notify shows a desktop notification for a site that has permission.
	Notify func(title, body string)
}

// Fullscreen is how the window gets the whole screen: Set asks for it, On
// reports whether it has it.
type Fullscreen struct {
	Set func(on bool)
	On  func() bool
}

// palette is what the window is painted in (pick, in chrome.go).
type palette struct {
	light                                        bool
	page, bar, strip, stripIdle, field, chip     color.NRGBA
	ink, icon, dim, off                          color.NRGBA // text, buttons, details, a button that does nothing now
	rule, ruleStrong, head, chosen, accent, link color.NRGBA
	code                                         color.NRGBA
	body                                         color.NRGBA // a page's running text
}

func rgb(c uint32) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 0xff}
}

// Tables and tools are in the theme's face; the window is in Roboto, which is
// Chromium's own where the system has no typeface for windows.
var (
	sans   = font.Font{}
	mono   = font.Font{}
	prose  = font.Font{Typeface: "Roboto"}
	medium = font.Font{Typeface: "Roboto", Weight: font.Medium}
)

// Tab is one tab's state: its page, history and loads.
type Tab struct {
	watch    fetch.Watch               // the requests of its pages, for the developer tools
	clearing bool                      // clearData runs
	cleared  atomic.Pointer[clearDone] // it has ended

	icon  tabIcon
	other tabOther

	copiedPicture atomic.Pointer[bytes.Buffer] // a PNG for the clipboard
	clips         clipReads

	viewX    int // where in the window the page begins
	viewY    int
	viewSize image.Point
	device   atomic.Pointer[content.Emulation] // that the developer tools have the tab be; nil: itself
	shown    int                               // when it was shown last, by Window.shows
	came     time.Time                         // when it became the one shown

	win  *Window
	seat *content.Window // the tab as scripts of others know it
	th   *material.Theme
	opt  Options
	pal  palette
	wake chan struct{}

	ctx      context.Context // ends when the tab closes
	owes     bool            // it goes to an empty page once the clients let it: blankComes
	blank    atomic.Bool     // that page, its first, is on its way
	renderer atomic.Pointer[renderer]
	ops      op.Ops // of its last frame
	stop     context.CancelFunc
	cancel   context.CancelFunc // ends the running load, or the page shown
	leave    context.CancelFunc // ends the page shown while the next one loads
	anew     bool               // the page is asked for past what is kept
	stopLoad context.CancelFunc // the stop button's: ends the load, not the page
	hung     hungPage
	seq      int
	pages    chan loaded
	comes    string // what navigate is for: Options.Visit
	turns    chan *turn
	loading  bool
	live     bool // what is loading is shown already
	started  time.Time
	answered atomic.Bool // the site has answered the load
	next     []heldEvent // typed since then, for its page
	nextBy   time.Time   // when that is given to it at the latest; zero: it hasn't come

	bar                 widget.Editor
	address             string                   // what the bar shows, unless something is typed in it
	typed               bool                     // the person has changed the bar and pressed neither Enter nor Escape
	typedAt             time.Time                // when that began
	byPage              bool                     // the page sends the tab on, and not the person
	from                *content.Referral        // the page that leads to where navigate goes next
	froms               map[int]content.Referral // of the places in history
	omni                omniboxPointer
	backBtn, fwdBtn     widget.Clickable
	backHold, fwdHold   holdButton
	accountBtn, menuBtn widget.Clickable
	reloadBtn           widget.Clickable
	homeBtn             widget.Clickable
	starBtn, zoomBtn    widget.Clickable
	status              statusBubble
	history             []string
	at                  int // history[at] is shown
	places              places
	steps               map[int]step                // by index in history
	docs                int                         // the last document's number
	barWas              string                      // the text of the bar before it changed
	before              *trail                      // the history as it was before the load that goes on
	noted               struct{ url, title string } // the last one put in the browser's history
	visit               visiting
	departs             *departure        // waits for what the page says to it
	agreed              bool              // the page has let the tab go
	parted              bool              // and the window too, which waits for other tabs
	keeps               bool              // and the page it leaves can be kept
	whyNot              string            // or else why it can't
	kept                map[int]*keptPage // by index in history

	web        webState
	signIn     signInWatch
	find       findState
	tools      *toolsView         // its developer tools, if they are open
	worker     *content.Inspected // that its tools are for, see inspectWorker
	inspecting inspecting
	certs      []*certBox                   // certificates shown over it, the first one now
	boxed      *certBox                     // this is the page of that one
	toolsOf    *Tab                         // this is the page of that one's developer tools,
	toolsIn    *toolsView                   // these
	parting    []*toolsView                 // closed, and the page may have something of theirs yet
	apart      atomic.Pointer[content.Page] // its scripts run in a goroutine of their own now
	inspects   atomic.Pointer[toolsView]    // tools, once they are there
	guests     *toolsView                   // for the tools of other tabs, see guests; may be nil
	guestsNow  atomic.Pointer[toolsView]    // guests, for any goroutine
	ac         autocompleteState
	sug        suggesting
	asked      questions
	signs      signIns
	pk         passkeyUI
	autos      autoSigns
	signedAs   string                 // who the bubble names
	savedAs    atomic.Pointer[string] // what came of saving a password
	dialogs    pageDialogs
	servers    serverAsks
	info       siteInfo  // what its site may use
	stale      bool      // its page is to be loaded again if the load ends without one
	goingAt    time.Time // when chrome://downloads shows again how far files are
	downloads  downloadLimits
	blocked    blockedSigns
	behind     atomic.Bool // another tab is shown
	toolsKeys  atomic.Bool // the person works in the developer tools, see toolsTook
	heardOf    tabSound
	pinned     bool
	shownAt    time.Time // when it was last the one shown
	unseenAt   time.Time // when its scripts last ran behind another tab

	err error

	hover string
}

type loaded struct {
	seq           int
	target        string
	webPage       *content.Page
	download      *downloadResult
	pushedHistory bool
	prevBar       string
	rawSize       int
	stopped       bool      // before there was a page
	live          bool      // the load goes on
	kept          *keptPage // that is shown again
	err           error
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
		pages: make(chan loaded, 4),
		turns: make(chan *turn, 4),
	}
	w.watch.Of = seat.ID()
	w.renderer.Store(win.newRenderer())
	w.opt.Go = w.starts(win.opt.Go)
	w.bar.SingleLine, w.bar.Submit = true, true
	w.find.init()
	w.ac.init()
	return w
}

// close stops the tab's loads and releases any live JS runtime.
func (w *Tab) close() {
	w.closeTools(false)
	w.closeDialog(false, "")
	for len(w.certs) > 0 {
		w.certs[0].close()
	}
	w.clearPasskeyPrompt(true)
	w.tellGone(false)
	w.seat.Closed()
	w.arrives(nil)
	w.stop()
	w.sweepKept(0)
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
	case strings.TrimSpace(w.web.title()) != "":
		return strings.TrimSpace(w.web.title())
	case w.web.url() != "":
		return w.web.url()
	case w.err != nil:
		return "Could not open it"
	case w.loading && w.addressNow() != "":
		return w.addressNow()
	}
	if w.win.incognito() {
		return "New Incognito Tab"
	}
	return "New Tab"
}

func (w *Tab) poke() {
	if w.boxed != nil {
		w.boxed.over.poke()
		return
	}
	if w.toolsOf != nil {
		if out := w.toolsIn.out.Load(); out != nil {
			out.poke()
			return
		}
	}
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// viewSource opens the source of the page in a tab of its own.
func (w *Tab) viewSource() {
	if at := w.web.url(); at != "" && !isBuiltInURL(at) && fetch.SchemeOf(at) != "view-source" {
		w.win.openTab("view-source:"+at, true)
	}
}

// handed reports whether another app opened target (Options.OpenFile).
func (w *Tab) handed(target string) bool {
	if s := fetch.SchemeOf(target); s != "" && s != "file" {
		return false
	}
	return w.opt.OpenFile != nil && !w.byPage && w.opt.OpenFile(target)
}

// navigateFrom is navigate for what a page leads to.
func (w *Tab) navigateFrom(from content.Referral, target string, push bool) {
	w.from = &from
	w.navigate(target, push)
	w.from = nil
}

// referral is what led to the place in history that is about to be loaded: a
// page, or as it was before, when the user goes back there.
func (w *Tab) referral(push bool) (from content.Referral) {
	w.ledBy(w.from)
	if w.from != nil {
		from = *w.from
	} else if !push {
		from = w.froms[w.at]
	}
	if w.froms == nil {
		w.froms = map[int]content.Referral{}
	}
	again := from
	again.Alone = false // reload and Back are the user's
	w.froms[w.at] = again
	return from
}

// navigate loads target; push adds it to the history.
func (w *Tab) navigate(target string, push bool) {
	if w.boxed != nil {
		w.boxed.asks(target)
		return
	}
	target = builtInURL(strings.TrimSpace(target))
	if from, byPage := w.from, w.byPage; target != "" && w.heldBack(func() {
		w.from, w.byPage = from, byPage
		w.navigate(target, push)
		w.from, w.byPage = nil, false
	}) {
		w.seat.Goes(target)
		w.owes = target == "about:blank"
		return
	}
	w.owes = false
	if target == "" || !w.byPage && w.from == nil && w.debugAddress(target) {
		return
	}
	if (!w.byPage || !onlyInNormal(target)) && w.win.elsewhere(target) || w.handed(target) {
		w.typed = false
		w.setAddress(w.address)
		return
	}
	if w.noPage(target) || push && w.toFragment(target) || !w.mayGo(w.comes == "reload", func() { w.navigate(target, push) }) {
		return
	}
	by, engine := w.searchFrom(target), w.win.engine()
	w.mark()
	w.sentOn()
	if to, done := w.startPageAction(target); done {
		return
	} else if to != target {
		target, push = to, push && to != HomeURL
	}
	cache := map[string]string{"reload": "no-cache", "back_forward": "force-cache"}[w.comes] // content.Options.Cache
	if w.anew {
		cache = "reload"
	}
	if push && w.showsAt() && w.err == nil && w.web.url() == target {
		push = false // the same page again takes its own place
		again := w.steps[w.at]
		again.nav = w.newDocHere(target, target).nav
		w.setStep(w.at, again)
		if w.from == nil {
			cache = "no-cache" // the user wants it again
		}
	}
	prevBar := w.addressNow()
	if push {
		w.push(target, w.newDoc())
	}
	if w.from == nil && push {
		w.downloads.clear()
	}
	past, visit := w.past(), w.comes
	sentBy := w.referral(push)
	ctx, load := w.begin()
	w.seq++
	seq := w.seq
	w.blocked.clear() // before the next page asks
	w.sug.end()
	w.sug.rows, w.sug.before = nil, false
	w.ac.dismiss()
	w.loading, w.started = true, time.Now()
	w.blank.Store(target == "about:blank" && !w.web.has())
	w.answered.Store(false)
	w.setAddress(addressText(target))
	bms, hist := w.win.snapshotBrowserData()
	w.opt.Go("gomium-load", func() {
		view := w.awaitView(ctx)
		view.past, view.visit, view.cache = past, visit, cache
		page, dl, rawSize, finalTarget, err := w.loadTarget(ctx, load, target, sentBy, by, engine, view, bms, hist, seq, push)
		l := loaded{
			seq:           seq,
			target:        finalTarget,
			webPage:       page,
			download:      dl,
			pushedHistory: push,
			prevBar:       prevBar,
			rawSize:       rawSize,
			stopped:       page == nil && dl == nil && (load.Err() != nil || err == errStays || aborted(err)),
			err:           err,
		}
		if page == nil && dl == nil && !l.stopped {
			l.webPage = w.errorPage(ctx, load, view, finalTarget, err, false)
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

// receive takes the pages that have come and the ends of their loads, and gives
// the page to its load when that waits for it.
func (w *Tab) receive() {
	w.tellSaved()
	w.showCleared()
	for {
		select {
		case l := <-w.pages:
			w.showPage(l)
			if l.live { // its first picture comes before its scripts
				w.poke()
				return
			}
			continue
		default:
		}
		w.takeTurns()
		return
	}
}

// begin starts a load: ctx is the context of the next page, and load that of
// its loading, which the stop button ends. The page shown lives on until
// there is another to show.
func (w *Tab) begin() (ctx, load context.Context) {
	if w.loading && !w.live {
		w.cancel()
	} else {
		w.leave = w.cancel
	}
	w.live, w.next, w.nextBy = false, nil, time.Time{}
	ctx, w.cancel = context.WithCancel(w.pageContext())
	load, w.stopLoad = context.WithCancel(ctx)
	return ctx, load
}

// leavePage ends the page that was shown before the running load.
func (w *Tab) leavePage() {
	if w.leave != nil {
		w.leave()
		w.leave = nil
	}
}

// stay keeps the page shown after a load that has brought none: the answer
// was a download, or the load was stopped before one came.
func (w *Tab) stay(l loaded) {
	w.web.held, w.next = append(w.web.held, w.next...), nil
	w.cancel()
	w.cancel, w.leave = w.leave, nil
	w.restore()
	if w.at >= 0 && w.at < len(w.history) {
		w.setAddress(addressText(w.history[w.at]))
	} else {
		w.setAddress(l.prevBar)
	}
	if w.stale {
		w.stale = false
		w.reload()
	}
}

// focusWait is how long what is typed waits for a new page to focus a field.
const focusWait = 250 * time.Millisecond

// aborted reports whether the developer tools had the request fail like one that is
// stopped: the page stays then.
func aborted(err error) bool { return err != nil && fetch.ErrorCode(err) == "ERR_ABORTED" }

// showPage shows a loaded page.
func (w *Tab) showPage(l loaded) {
	if l.seq != w.seq {
		if l.webPage != nil && (l.live || !l.webPage.Live()) { // else it was shown once
			w.toolsLose(l.webPage)
			_ = l.webPage.Close()
		}
		return
	}
	w.loading = l.live
	if w.live { // this is the end of its load
		w.live = false
		w.web.rawBytes = l.rawSize
		if l.err == nil {
			w.noteTitle()
		}
		return
	}
	w.live = l.live
	if l.stopped {
		w.stay(l)
		return
	}
	if l.download != nil {
		w.stay(l)
		if l.download.on == nil { // else tellSaved tells of it
			w.downloaded(l.download)
		}
		w.onlyDownloaded()
		return
	}
	w.before, w.stale = nil, false
	w.tellGone(w.mayKeep())
	w.downloads.left()
	w.usedPage()
	w.keepPlace()
	if !w.keep() {
		w.leavePage()
	}
	w.web.reset()
	w.find.reset()
	w.nextBy = time.Now().Add(focusWait)
	w.web.page = l.webPage
	w.web.rawBytes = l.rawSize
	w.web.dirtyLayout = l.webPage != nil
	w.web.dirtyPaint = l.webPage != nil
	w.err = l.err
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
			w.visited(shown)
			w.ahead(shown)
		}
		if k := l.kept; k != nil {
			w.web.focused, w.web.used, w.web.goal = k.focused, k.used, scrollGoal{y: k.y}
			w.script(func(p *content.Page, _ *dom.Node) content.ClickResult {
				p.Return(k.past)
				return content.ClickResult{}
			}, func(content.ClickResult) { w.poke() })
		}
	}
}

// frame lays out the tab under the tab strip.
func (w *Tab) frame(gtx layout.Context) {
	w.shownAt = gtx.Now
	w.takeBack(0)
	w.serveTools(gtx)
	w.keys(gtx)
	w.buttons(gtx)
	paint.Fill(gtx.Ops, w.pal.page)
	w.viewX, w.viewY = 0, 0
	if w.modal() {
		w.web.full = false // the page has left it already
	}
	if w.web.full {
		w.questionShown(gtx) // which ends the full screen
		w.content(gtx)
		return
	}
	bare := !w.win.full.told.IsZero() // F11 hides the bars
	above := func(bar layout.Widget) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if bare {
				return layout.Dimensions{}
			}
			d := bar(gtx)
			w.viewY += d.Size.Y
			return d
		})
	}
	if !bare {
		w.viewY = gtx.Dp(stripH)
	}
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		above(w.topBar),
		above(w.bookmarkBar),
		layout.Flexed(1, w.content),
	)
	w.findBubble(gtx)
	w.questionOverlay(gtx)
	w.saveOverlay(gtx)
	w.autoOverlay(gtx)
	w.infoOverlay(gtx)
	if !bare {
		w.blockedOverlay(gtx)
		w.loadsOverlay(gtx)
		w.starOverlay(gtx)
		w.zoomOverlay(gtx)
		w.accountOverlay(gtx)
	}
	w.signInOverlay(gtx)
	w.passkeyOverlay(gtx)
	w.certOverlay(gtx)
	w.dialogOverlay(gtx)
	if t := w.tools; t != nil && t.out.Load() == nil { // those of the tools are the window's too
		t.tab.dialogOverlay(gtx)
	}
	w.autocompleteOverlay(gtx)
}

func (w *Tab) keys(gtx layout.Context) {
	event.Op(gtx.Ops, w)
	w.toolsTook(gtx)
	inField := gtx.Focused(&w.web.viewTag) && w.web.typing()
	var filters []event.Filter
	if !w.toolsHaveKeys(gtx) { // what they have no use for comes back, see command
		filters = w.commandFilters(gtx)
	}
	// Escape in a focused page text field is the field's (it blurs it).
	// That of a dialog is the dialog's, like every key but those of the window.
	dialog := w.modal()
	if (!inField || w.asked.shown != nil || w.info.open || w.win.finder.open || w.win.account.tab == w) && (!dialog || gtx.Focused(&w.bar)) && !w.toolsHaveKeys(gtx) {
		filters = append(filters, key.Filter{Name: key.NameEscape})
	}
	// Allow keyboard scrolling immediately when a web page is shown and no
	// text field is focused.
	free := !dialog && w.web.has() && !gtx.Focused(&w.web.viewTag) && !w.web.typing() && !w.editing(gtx)
	if free {
		if w.web.freeKeys == nil {
			w.web.freeKeys = append(chordFilters(nil), key.Filter{Optional: key.ModShift})
		}
		filters = append(filters, w.web.freeKeys...)
	}
	pageFirst := !dialog && w.web.has() && (free || gtx.Focused(&w.web.viewTag))
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok {
			continue
		}
		// What the window has no use for is the page's, though nobody has
		// clicked in it yet.
		if pageFirst && e.Name != key.NameEscape && commandIn(shortcuts(), e) != cmdAddress && (!w.hangs() || w.paused() != nil) {
			switch {
			case w.pausedEvent(gtx, e, 1):
			case w.web.away != nil:
				w.holdEvent(gtx, e)
			case e.State == key.Press:
				w.handleWebKey(gtx, e, w.web.viewH)
			default:
				w.webKeyUp(e)
			}
			continue
		}
		if e.State != key.Press {
			w.webKeyUp(e)
			continue
		}
		if e.Name != key.NameEscape {
			w.commandOf(gtx, e)
			continue
		}
		switch e.Name {
		case key.NameEscape:
			if w.asked.shown != nil {
				if !w.win.driven() {
					w.answer("")
				}
				continue
			}
			if w.win.finder.open {
				w.win.finder.open = false
				gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
				continue
			}
			if w.shutAccount(gtx) {
				continue
			}
			if w.info.open {
				w.info.open = false
				continue
			}
			if w.win.zoomed.tab == w && !w.win.zoomed.auto {
				w.win.shutZoom()
				gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
				continue
			}
			if w.win.starred.tab == w {
				w.win.shutStar(true)
				gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
				continue
			}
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
			} else if w.find.open && gtx.Focused(&w.find.input) {
				w.CloseFind()
				gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
			} else if w.web.page.TakesEscape() {
				w.pageEscape()
			} else if w.loading {
				w.stopLoad()
			} else if w.win.loads.open {
				w.win.loads.shut()
			} else if w.web.away != nil && !gtx.Focused(&w.bar) {
				w.holdEvent(gtx, e)
			} else if w.web.has() && !gtx.Focused(&w.bar) {
				w.pageEscape()
			}
		}
	}
	w.takeSuggestions()
	w.handleAutocompleteKeys(gtx)
	changed := false
	for {
		ev, ok := w.bar.Update(gtx)
		if !ok {
			break
		}
		switch s := ev.(type) {
		case widget.ChangeEvent:
			if w.bar.Text() == w.barWas {
				break // setAddress, which the editor tells of as well
			}
			if !w.typed {
				w.typedAt = time.Now()
			}
			w.typed = true
			w.pasted()
			w.updateAutocomplete()
			changed = true
		case widget.SubmitEvent:
			dest := s.Text
			if w.ac.open && w.ac.selected >= 0 && w.ac.selected < len(w.ac.items) {
				dest = w.destination(w.ac.selected)
			}
			w.navigate(dest, true)
			w.ac.dismiss()
			gtx.Execute(key.FocusCmd{Tag: &w.web.viewTag})
			changed = false
		}
	}
	if changed { // the caret is where it belongs by now
		w.askEngine()
	}
}

func (w *Tab) buttons(gtx layout.Context) {
	w.handleAutocompleteClicks(gtx)
	w.stepButton(gtx, &w.backBtn, &w.backHold, -1)
	w.stepButton(gtx, &w.fwdBtn, &w.fwdHold, 1)
	if w.homeBtn.Clicked(gtx) {
		w.navigate(w.win.home(), true)
	}
	if w.reloadBtn.Clicked(gtx) {
		if w.loading { // the button is a stop button then
			w.stopLoad()
		} else {
			w.reload()
		}
	}
	if w.starBtn.Clicked(gtx) {
		if w.win.starred.tab == w {
			w.win.shutStar(true)
		} else {
			w.star()
		}
	}
	if w.zoomBtn.Clicked(gtx) {
		if w.win.zoomed.tab == w {
			w.win.shutZoom()
		} else {
			w.showZoom(false)
		}
	}
	w.serveClipboard(gtx)
	w.loadsEvents(gtx)
	w.accountEvents(gtx)
	w.downloadsNow(gtx)
	w.inspectNow(gtx)
	w.blockedEvents(gtx)
}

func (w *Tab) reload() {
	w.downloads.clear()
	if w.at < len(w.history) {
		w.comes = "reload"
		w.navigate(w.history[w.at], false)
		w.comes = ""
	}
}

// ---- the bar

func gap(dp unit.Dp) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(gtx.Dp(dp), 0)}
	}
}

// ---- the content

func (w *Tab) content(gtx layout.Context) layout.Dimensions {
	size := gtx.Constraints.Max
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	w.withTools(gtx, w.pageContent)
	return layout.Dimensions{Size: size}
}

// pageContent shows the page, or why there is none.
func (w *Tab) pageContent(gtx layout.Context) {
	w.measured(gtx)
	defer w.hungDialog(gtx)
	switch code, ok := lost(w.err); {
	case ok:
		w.awSnap(gtx, code)
	case w.err != nil && !w.web.has():
		w.message(gtx, "Could not open it", w.err.Error())
	case w.web.has():
		w.webView(gtx)
	}
	w.viewSize = gtx.Constraints.Max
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

func bytesize(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

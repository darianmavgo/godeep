package gomiumgio

import (
	"context"
	"image"
	"image/color"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/engagement"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
	"github.com/darianmavgo/gomium/web/share"
)

// maxTabs is how many tabs a window opens.
const maxTabs = 64

// Window is Gomium's window: a strip of tabs over the tab shown. Every tab
// keeps its own page, history and loads; one in the back goes on loading.
// One goroutine, the window's, owns them all.
type Window struct {
	minimized bool // this frame is one that nobody sees
	aside      []*Tab                      // see inspectWorker
	toolsFront atomic.Pointer[ToolsWindow] // of the developer tools that the person was in last, nil after this window

	th         *material.Theme
	opt        Options
	pal        palette
	wake       chan struct{}
	profile    *Profile
	lastFind   string            // what was looked for last in a page
	windows    *content.Windows  // the tabs as scripts know them
	scores     *engagement.Index // of the sites where the user plays media
	tabs       []*Tab
	cur        int
	opened     int // tabs opened from the shown one since it was shown
	pace       pace
	leaves     bool // nothing is against it any more
	icons      *content.Icons
	searching  *searchPrefs // see engine; nil until something is searched for
	token      string       // see suggestToken
	tokenEnds  time.Time
	early      fetch.Ahead        // results of searches
	zooms      map[string]float64 // by host, see Zoom
	zoomOf     *mode.Mode         // whose steps zoomLevels are
	zoomLevels []float64
	memoryAt   time.Time // when tidyKept last looked
	// ScreenTimes, if it is set, is how often the screen was drawn, and how long
	// drawing and showing that took, all together: for Options.MediaLog.
	ScreenTimes func() (frames int, drawing, showing time.Duration)

	newBtn     widget.Clickable
	searchBtn  widget.Clickable // lists the open tabs
	frameBtns  frameButtons
	menu       menuState
	started    bool                       // the first frame is done
	toolsAt    atomic.Pointer[ToolsPlace] // where a window of developer tools opens; nil: it isn't read yet
	frames     sync.Mutex                 // one window draws at a time: this one, or that of a tab's developer tools
	kept       tabKeeper
	marks      markBar
	card       tabCard
	tips       tooltips
	finder     tabFinder
	account    accountCard
	searchAt   image.Rectangle // the button's place
	loads      loadList
	toldMu     sync.Mutex
	told       []*downloadResult // for the list of downloads
	starred    starBubble
	zoomed     zoomBubble
	shows      int // how often a tab was shown, see Tab.shown
	full       fullState
	view       atomic.Pointer[viewSize]
	wanted     atomic.Pointer[Tab] // askShow
	plusRect   image.Rectangle     // the + button in the strip, from the last frame
	dropper    eyeDropper
	stripOther stripOther
	soonMu     sync.Mutex
	soon       []func() // see Tab.soon
	picks      map[*Tab]*widget.Clickable
	closes     map[*Tab]*widget.Clickable

	saved          *settings.Store // the person's; opt.Store is it too, but in an incognito window
	bookmarks      []settings.WebBookmark
	markRoot       *settings.WebBookmarkNode // nil without a store
	quits          int                       // of the profile, that it has heeded
	born           int                       // its number among the browser's windows
	marksSeen      int64                     // of profile.marks.changes
	bookmarkSet    map[string]bool
	historyEntries []settings.WebHistoryEntry
	historyKept    atomic.Pointer[chan struct{}] // closed once the last visit is in the store
	answers        siteAnswers

	memory  *share.Memory
	rounds  uint32 // of memory, when kept pages were last closed for it
	unwatch context.CancelFunc
}

// New makes the window with one tab and starts loading target in it.
func New(th *material.Theme, opt Options, target string) *Window {
	if opt.Go == nil {
		opt.Go = func(_ string, fn func()) { go fn() }
	}
	prof := opt.Profile
	if prof == nil {
		prof = (*Profiles)(nil).Use("", func() *fetch.Fetcher { return opt.Fetcher })
	}
	prof.start(opt)
	saved := opt.Store
	if prof.incognito {
		opt.Store = prof.store
	}
	w := &Window{
		th: th, opt: opt, pal: pick(th), wake: make(chan struct{}, 1), profile: prof, saved: saved,
		picks: map[*Tab]*widget.Clickable{}, closes: map[*Tab]*widget.Clickable{},
		bookmarkSet: map[string]bool{},
	}
	w.windows = content.NewWindows(func() {
		select {
		case w.wake <- struct{}{}:
		default:
		}
	})
	prof.add(w)
	w.windows.AllowPopups = opt.AllowPopups
	w.windows.Shares(prof.shared)
	w.icons = content.NewIcons(w.opt.Store)
	if prof.incognito {
		w.pal = darkPalette()
		w.icons.ReadsToo(saved)
	}
	w.scores = engagement.New(opt.Store)
	w.loadBrowserData()
	w.watchMemory()
	w.tabs = []*Tab{newTab(w, nil)}
	if first, cur := w.firstTabs(); len(first) > 0 && !prof.incognito && prof.users <= 1 && isHomeURL(target) {
		w.tab().navigate(first[0], true)
		for _, at := range first[1:] {
			w.openTab(at, false)
		}
		w.setCur(max(0, min(cur, len(w.tabs)-1)))
	} else if target != "" {
		w.tab().navigate(target, true)
	}
	return w
}

func (w *Window) ensureFetcher() *fetch.Fetcher { return w.profile.fetcher }

// Page is the shown tab's active Blink/QuickJS page, nil for non-HTML targets.
func (w *Window) Page() *content.Page { return w.tab().WebPage() }

// Tab is one of the tabs, from the left.
func (w *Window) Tab(i int) *Tab { return w.tabs[i] }

// Wake is sent to when a load in any tab finishes: the host redraws then.
func (w *Window) Wake() <-chan struct{} { return w.wake }

// Loading reports whether the tab shown is loading a page.
func (w *Window) Loading() bool { return w.tab().loading }

// Title is the shown tab's title.
func (w *Window) Title() string { return w.tab().title() }

// Err is why the shown tab's page could not be opened, or nil.
func (w *Window) Err() error { return w.tab().err }

// Tabs is how many tabs are open.
func (w *Window) Tabs() int { return len(w.tabs) }

// closeWait is the longest that closing a window waits for its last visits and
// files to be stored.
const closeWait = 3 * time.Second

// Closed stops every tab's loads and closes the window's connections. The program
// may end after it, so what the window stores is stored then.
func (w *Window) Closed() {
	ctx, cancel := context.WithTimeout(context.Background(), closeWait)
	defer cancel()
	w.closeTabs(ctx)
	if !w.sit() {
		w.closingAll()
	}
	w.frames.Lock()
	for _, t := range w.tabs {
		t.do(t.close)
	}
	for _, t := range w.aside {
		t.do(t.close)
	}
	w.frames.Unlock()
	if w.unwatch != nil {
		w.unwatch()
	}
	w.awaitHistory(ctx)
	w.profile.gone(w)
	w.profile.leave(ctx)
	if w.opt.OnClosed != nil {
		w.opt.OnClosed(ctx)
	}
	w.startAgain()
}

func (w *Window) tab() *Tab { return w.tabs[w.cur] }

// OpenTab opens target in a new tab; show: switch to it. Call it on the
// window's goroutine.
func (w *Window) OpenTab(target string, show bool) { w.openTab(target, show) }

// openTab opens target in a new tab right of the shown one; show: switch
// to it.
func (w *Window) openTab(target string, show bool) {
	w.openTabFrom(content.Referral{}, target, show)
}

// openTabFrom is openTab for what a page leads to.
func (w *Window) openTabFrom(from content.Referral, target string, show bool) {
	if w.tab().handed(target) {
		return
	}
	if len(w.tabs) >= maxTabs {
		w.tab().navigateFrom(from, target, true)
		return
	}
	t := newTab(w, nil)
	if from.Origin != "" {
		t.openedBy(w.tab())
	}
	w.place(t, show)
	if target != "" {
		t.navigateFrom(from, target, true)
	}
}

// openWindowFrom opens target in a new window, for the page of from.
func (w *Window) openWindowFrom(from content.Referral, target string) {
	if w.opt.NewWindow == nil {
		w.openTabFrom(from, target, true)
		return
	}
	if !w.tab().handed(target) {
		w.opt.NewWindow("", w.incognito(), func(to *Window) { to.tab().navigateFrom(from, target, true) })
	}
}

// place puts the new tab t right of the shown one.
func (w *Window) place(t *Tab, show bool) {
	// Chromium's order: tabs opened from a page go after it in the order
	// they were opened, until another tab is shown.
	at := max(min(w.cur+1+w.opened, len(w.tabs)), w.pinned())
	t.behind.Store(!show)
	w.tabs = append(w.tabs[:at], append([]*Tab{t}, w.tabs[at:]...)...)
	if show {
		w.setCur(at)
	} else {
		w.opened++
	}
}

// closeTab closes tab i; the last one closes the window.
func (w *Window) closeTab(i int) {
	if i < 0 || i >= len(w.tabs) {
		return
	}
	t := w.tabs[i]
	if !t.mayGo(false, func() { w.closeTab(w.tabOf(t.seat)) }) {
		return
	}
	w.removeTab(i, true)
}

// removeTab closes and removes tab i from the window, recording it in
// recentlyClosed when recordClosed is true and other tabs remain.
func (w *Window) removeTab(i int, recordClosed bool) {
	if i < 0 || i >= len(w.tabs) {
		return
	}
	t := w.tabs[i]
	opener, shown := t.seat.Opener(), i == w.cur
	if recordClosed && len(w.tabs) > 1 { // else the window closes, with its last tab
		w.closing(t)
	} else {
		t.do(t.keepPlace)
	}
	t.do(t.close)
	delete(w.picks, t)
	delete(w.closes, t)
	if len(w.tabs) == 1 {
		if w.leaves = true; w.opt.Close != nil {
			w.opt.Close()
		}
		return
	}
	w.tabs = append(w.tabs[:i], w.tabs[i+1:]...)
	w.opened = 0
	if w.cur > i || w.cur == len(w.tabs) {
		w.cur--
	}
	if j := w.tabOf(opener); shown && j >= 0 { // as in Chromium, back to who opened it
		w.setCur(j)
	}
}

// moveTab moves tab from by delta (-1 or +1) within its pinned or unpinned
// section (TabStripModel::MoveTabRelative).
func (w *Window) moveTab(from, delta int) {
	if from < 0 || from >= len(w.tabs) || delta == 0 {
		return
	}
	pins := w.pinned()
	lo, hi := pins, len(w.tabs)-1
	if w.tabs[from].pinned {
		lo, hi = 0, pins-1
	}
	to := max(lo, min(hi, from+delta))
	if to == from {
		return
	}
	cur := w.tab()
	t := w.tabs[from]
	w.tabs = slices.Delete(w.tabs, from, from+1)
	w.tabs = slices.Insert(w.tabs, to, t)
	w.cur, w.opened = w.tabOf(cur.seat), 0
}

func (w *Window) selectTab(i int) {
	if i >= 0 && i < len(w.tabs) {
		w.setCur(i)
	}
}

func (w *Window) setCur(i int) {
	if i != w.cur {
		w.opened = 0
		for j, t := range w.tabs {
			if j != i {
				t.web.margin = margin{} // only for the tab shown
			}
		}
	}
	w.cur = i
	w.shows++
	w.tabs[i].shown = w.shows
	w.tabs[i].came = time.Now()
}

// lastTab is the tab that was shown before the one shown.
func (w *Window) lastTab() int {
	last := w.cur
	for i, t := range w.tabs {
		if i != w.cur && (last == w.cur || t.shown > w.tabs[last].shown) {
			last = i
		}
	}
	return last
}

// Frame lays out one frame.
func (w *Window) Frame(gtx layout.Context) {
	w.frames.Lock()
	defer w.frames.Unlock()
	// The desktop's text size is not for this window: its bars have fixed
	// heights, and Chromium's text keeps its size in them too. Pages have zoom.
	gtx.Metric.PxPerSp = gtx.Metric.PxPerDp
	for i, t := range w.tabs {
		t.behind.Store(i != w.cur)
		t.heardOf.at(t.currentURL())
		t.do(t.receive) // tabs in the back load too
	}
	w.syncMarks()
	w.renderers()
	w.sweep(gtx.Now)
	w.serveSoon()
	w.serveScripts()
	w.showWanted()
	w.tidyKept()
	for i, t := range w.tabs {
		if i != w.cur {
			t.dialogBehind()
			t.do(func() { t.unseenTools(gtx) })
			t.do(func() { t.runUnseen(gtx) })
		}
	}
	w.serveAside(gtx)
	if at := w.keepTabs(gtx.Now); !at.IsZero() {
		gtx.Execute(op.InvalidateCmd{At: at})
	}
	w.mayQuit()
	w.showHanded()
	w.departures(gtx)
	w.menuEvents(gtx)
	w.keys(gtx)
	w.clicks(gtx)
	if !w.started {
		w.started = true
		// As Chromium: a window that opens on the new tab page is ready to
		// type an address in.
		if isHomeURL(w.tab().currentURL()) {
			gtx.Execute(key.FocusCmd{Tag: &w.tab().bar})
		}
	}
	paint.Fill(gtx.Ops, w.pal.page)
	if w.fullscreen(gtx) {
		w.tabFrame(gtx)
		w.fullHint(gtx)
		w.layoutMenu(gtx)
		w.layoutTip(gtx)
		w.layoutDropper(gtx)
		return
	}
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(w.strip),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop() // the tab paints only its rectangle
			w.tabFrame(gtx)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
	)
	w.layoutCard(gtx)
	w.layoutFinder(gtx)
	w.layoutMenu(gtx)
	w.layoutDeparture(gtx)
	w.layoutTip(gtx)
	w.layoutDropper(gtx)
}

func (w *Window) keys(gtx layout.Context) {
	event.Op(gtx.Ops, w)
	filters := commandKeys(cmdNewTab, cmdCloseWindow)
	for _, d := range "123456789" {
		filters = append(filters, key.Filter{Name: key.Name(string(d)), Required: key.ModShortcut})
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
		w.card.close()
		w.tips.close()
		w.tabKey(gtx, e)
	}
}

// tabKey does what a key says of windows and tabs.
func (w *Window) tabKey(gtx layout.Context, e key.Event) {
	n := len(w.tabs)
	do := commandIn(shortcuts(), e)
	switch {
	case do == cmdNewTab:
		w.newTab(gtx)
	case do == cmdNewWindow:
		w.newWindow()
	case do == cmdNewIncognito:
		w.newIncognito()
	case do == cmdReopen:
		w.reopen()
	case do == cmdFullScreen:
		w.toggleFull()
	case do == cmdCloseTab:
		w.closeTab(w.cur)
	case do == cmdCloseWindow:
		if w.opt.Close != nil {
			w.opt.Close()
		}
	case e.Name == key.NameTab && w.ensureFetcher().Mode().Bool(ctrlTabMRU): // with Shift too, as Chromium
		w.setCur(w.lastTab())
	case do == cmdNextTab:
		w.setCur((w.cur + 1) % n)
	case do == cmdPreviousTab:
		w.setCur((w.cur + n - 1) % n)
	case do == cmdMoveTabNext:
		w.moveTab(w.cur, 1)
	case do == cmdMoveTabPrevious:
		w.moveTab(w.cur, -1)
	case e.Name == "9": // the last tab, as Chromium
		w.setCur(n - 1)
	default:
		w.selectTab(int(e.Name[0] - '1'))
	}
}

func (w *Window) clicks(gtx layout.Context) {
	if w.newBtn.Clicked(gtx) {
		w.newTab(gtx)
	}
	w.stripEvents(gtx)
	for i := len(w.tabs) - 1; i >= 0; i-- {
		t := w.tabs[i]
		if c := w.closes[t]; c != nil && c.Clicked(gtx) {
			w.card.close()
			w.closeTab(i)
			continue
		}
		if c := w.picks[t]; c != nil && c.Clicked(gtx) {
			w.card.close()
			w.selectTab(i)
		}
		w.otherOnTab(gtx, t)
	}
}

func clickable(m map[*Tab]*widget.Clickable, t *Tab) *widget.Clickable {
	c := m[t]
	if c == nil {
		c = new(widget.Clickable)
		m[t] = c
	}
	return c
}

// visibleTabs is the range [first, last) of n tabs to show when fit of
// them fit, keeping cur in it and showing as many left of it as fit.
func visibleTabs(n, cur, fit int) (first, last int) {
	if fit >= n {
		return 0, n
	}
	first = max(0, cur-fit+1)
	return first, first + fit
}

func rrect(gtx layout.Context, sz image.Point, r int, c color.NRGBA) {
	defer clip.UniformRRect(image.Rectangle{Max: sz}, r).Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

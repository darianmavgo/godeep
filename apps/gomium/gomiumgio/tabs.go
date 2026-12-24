package gomiumgio

import (
	"context"
	"image"
	"image/color"
	"sync/atomic"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/apps/gomium"
	"godeep/pkg/settings"
	"godeep/pkg/web/content"
	"godeep/pkg/web/engagement"
	"godeep/pkg/web/fetch"
	"godeep/pkg/web/mode"
)

// maxTabs is how many tabs a window opens.
const maxTabs = 64

// Window is Gomium's window: a strip of tabs over the tab shown. Every tab
// keeps its own page, history and loads; one in the back goes on loading.
// One goroutine, the window's, owns them all.
type Window struct {
	th         *material.Theme
	opt        Options
	pal        palette
	wake       chan struct{}
	fetcher    *fetch.Fetcher
	searching  *searchPrefs       // see engine; nil until something is searched for
	zooms      map[string]float64 // by host, see Zoom
	zoomOf     *mode.Mode         // whose steps zoomLevels are
	zoomLevels []float64
	stopCache  func() <-chan struct{} // nil: nothing is kept on disk
	signIns    *gomium.SignInLog      // nil: none is kept
	windows    *content.Windows       // the tabs as scripts know them
	shared     *content.BroadcastBus  // what the pages of all tabs have together
	icons      *content.Icons
	scores     *engagement.Index // of the sites where the user plays media
	tabs       []*Tab
	cur        int
	opened     int // tabs opened from the shown one since it was shown
	pace       pace
	// ScreenTimes, if it is set, is how often the screen was drawn, and how long
	// drawing and showing that took, all together: for Options.MediaLog.
	ScreenTimes func() (frames int, drawing, showing time.Duration)

	newBtn    widget.Clickable
	searchBtn widget.Clickable // lists the open tabs
	menu      menuState
	started   bool // the first frame is done
	full      fullState
	view      atomic.Pointer[viewSize]
	plusRect  image.Rectangle // the + button in the strip, from the last frame
	picks     map[*Tab]*widget.Clickable
	closes    map[*Tab]*widget.Clickable

	bookmarks      []settings.WebBookmark
	bookmarkSet    map[string]bool
	historyEntries []settings.WebHistoryEntry
	historyKept    atomic.Pointer[chan struct{}] // closed once the last visit is in the store
	answers        siteAnswers
}

// New makes the window with one tab and starts loading target in it.
func New(th *material.Theme, opt Options, target string) *Window {
	if opt.Go == nil {
		opt.Go = func(_ string, fn func()) { go fn() }
	}
	f := opt.Fetcher
	if f == nil {
		f = fetch.New()
	}
	w := &Window{
		th: th, opt: opt, pal: pick(th), wake: make(chan struct{}, 1), fetcher: f,
		picks: map[*Tab]*widget.Clickable{}, closes: map[*Tab]*widget.Clickable{},
		bookmarkSet: map[string]bool{},
	}
	if opt.Store != nil && f.Keeper == nil {
		w.stopCache = gomium.KeepOnDisk(f, opt.Store, func(name string, fn func(context.Context)) {
			opt.Go(name, func() { fn(context.Background()) })
		})
	}
	if opt.Store != nil && f.Observe == nil {
		w.signIns = gomium.KeepSignInLog(opt.Store, func(name string, fn func(context.Context)) {
			opt.Go(name, func() { fn(context.Background()) })
		})
		f.Observe = w.signIns.Request
	}
	w.windows = content.NewWindows(func() {
		select {
		case w.wake <- struct{}{}:
		default:
		}
	})
	w.windows.AllowPopups = opt.AllowPopups
	w.shared = content.NewBroadcastBus()
	w.icons = content.NewIcons(w.opt.Store)
	w.shared.ClearsFor(w.ensureFetcher(), opt.Store)
	w.shared.Outlive(context.Background(), func(fn func(context.Context)) {
		opt.Go("gomium-service-worker", func() { fn(context.Background()) })
	})
	w.scores = engagement.New(opt.Store)
	w.loadBrowserData()
	w.tabs = []*Tab{newTab(w, nil)}
	if target != "" {
		w.tab().navigate(target, true)
	}
	return w
}

func (w *Window) ensureFetcher() *fetch.Fetcher {
	if w.fetcher == nil {
		w.fetcher = fetch.New()
	}
	return w.fetcher
}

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
	for _, t := range w.tabs {
		t.close()
	}
	w.shared.Close()
	ctx, cancel := context.WithTimeout(context.Background(), closeWait)
	defer cancel()
	w.awaitHistory(ctx)
	if w.stopCache != nil {
		select {
		case <-w.stopCache():
		case <-ctx.Done(): // the files are fetched again
		}
	}
	if w.signIns != nil {
		select {
		case <-w.signIns.Close():
		case <-ctx.Done():
		}
	}
	if w.opt.OnClosed != nil {
		w.opt.OnClosed(ctx)
	}
	if w.opt.Fetcher == nil && w.fetcher != nil {
		w.opt.Go("gomium-close", w.fetcher.Close)
	}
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

// place puts the new tab t right of the shown one.
func (w *Window) place(t *Tab, show bool) {
	// Chromium's order: tabs opened from a page go after it in the order
	// they were opened, until another tab is shown.
	at := min(w.cur+1+w.opened, len(w.tabs))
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
	opener, shown := t.seat.Opener(), i == w.cur
	t.close()
	delete(w.picks, t)
	delete(w.closes, t)
	if len(w.tabs) == 1 {
		if w.opt.Close != nil {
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
}

// Frame lays out one frame.
func (w *Window) Frame(gtx layout.Context) {
	// The desktop's text size is not for this window: its bars have fixed
	// heights, and Chromium's text keeps its size in them too. Pages have zoom.
	gtx.Metric.PxPerSp = gtx.Metric.PxPerDp
	for i, t := range w.tabs {
		t.behind.Store(i != w.cur)
		t.receive() // tabs in the back load too
	}
	w.sweep(gtx.Now)
	w.serveScripts()
	for i, t := range w.tabs {
		if i != w.cur {
			t.runUnseen(gtx)
		}
	}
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
		w.tab().frame(gtx)
		w.fullHint(gtx)
		return
	}
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(w.strip),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop() // the tab paints only its rectangle
			w.tab().frame(gtx)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
	)
	w.layoutMenu(gtx)
}

func (w *Window) keys(gtx layout.Context) {
	event.Op(gtx.Ops, w)
	filters := []event.Filter{
		key.Filter{Name: "T", Required: key.ModShortcut},
		key.Filter{Name: "W", Required: key.ModShortcut},
		key.Filter{Name: key.NameTab, Required: key.ModCtrl, Optional: key.ModShift},
	}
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
		switch e.Name {
		case "T":
			w.newTab(gtx)
		case "W":
			w.closeTab(w.cur)
		case key.NameTab:
			n := len(w.tabs)
			if e.Modifiers.Contain(key.ModShift) {
				w.setCur((w.cur + n - 1) % n)
			} else {
				w.setCur((w.cur + 1) % n)
			}
		case "9":
			w.setCur(len(w.tabs) - 1) // ⌘9: the last tab, as Chromium
		default:
			w.selectTab(int(e.Name[0] - '1'))
		}
	}
}

func (w *Window) clicks(gtx layout.Context) {
	if w.newBtn.Clicked(gtx) {
		w.newTab(gtx)
	}
	for i := len(w.tabs) - 1; i >= 0; i-- {
		t := w.tabs[i]
		if c := w.closes[t]; c != nil && c.Clicked(gtx) {
			w.closeTab(i)
			continue
		}
		if c := w.picks[t]; c != nil && c.Clicked(gtx) {
			w.selectTab(i)
		}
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

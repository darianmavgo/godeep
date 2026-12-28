package gomiumgio

import (
	"image"
	"log"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/devtools"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/fetch"
)

// toolsView is a tab's developer tools (package devtools): their page is that of a
// tab of its own, which isn't in the strip. As in Chromium that page has all of the
// room under the bars, and says what part of it is for the page that is inspected.
type toolsView struct {
	of        *Tab
	tab       *Tab
	front     *devtools.Frontend         // nil: there is no page of theirs yet
	live      chan *devtools.Frontend    // while its page still loads
	opened    chan openedTools           // the end of that
	shows     bool                       // the person sees them: once they know where they are docked, as in Chromium
	then      []func(*devtools.Frontend) // once ready
	ready     bool                       // the frontend hears what it is told to do
	loaded    bool                       // its page has settled
	seen      *content.Page              // of the tab, that the session knows
	failed    error                      // of the tab, that the session knows
	docked    bool
	at        atomic.Value                // the address that they inspect
	out       atomic.Pointer[ToolsWindow] // theirs, when they aren't docked
	bounds    devtools.Bounds
	beside    toolsRoom  // when they aren't docked
	list      [4]float64 // an open list of theirs, which may reach over the page
	shutList  bool
	zoom      atomic.Value // how large they are, a float64
	focus     bool         // the tools want the keyboard
	deaf      bool         // the page doesn't hear the person
	acts      []toolsAct   // that wait for the page
	acting    func()       // is told when the one that goes on is done
	held      pausedView
	files     toolsFiles
	overStale atomic.Bool // what they draw over the page is to be drawn again
	steps     toolsSteps  // see History
	ended     bool
	quiet     atomic.Bool // ended, and its session asks nothing more

	mu     sync.Mutex
	visits []*devtools.Session    // see guests
	asks   []func(*content.Page)  // of Do
	told   []func(layout.Context) // for the window
	over   bool                   // ended, for Emulate
	// The session is with this page although the window doesn't show it yet; see toolsBegin.
	with   *content.Page
	loads  atomic.Pointer[content.Page] // that page, while its load has it
	missed *content.Page                // whose load didn't get the session in time
}

// handOver is how long the load of a page waits at most for the page before it to let go
// of the developer tools.
const handOver = 2 * time.Second

// begins is toolsBegin for one of them.
func (t *toolsView) begins(p *content.Page) func(bool) {
	l := t.sessions()
	if len(l) == 0 {
		return nil
	}
	goes := func(p *content.Page) {
		for _, s := range l {
			s.Goes(p)
		}
	}
	if p.Live() { // this is the goroutine of the tab's page
		goes(p)
		return nil
	}
	// The page before it may still run, so its own goroutine takes the tools from it.
	for _, s := range l {
		s.Leaves(nil)
	}
	left := make(chan struct{})
	var once atomic.Bool
	give := t.Do
	if t.of.blank.Load() { // nobody has the tools: see blankComes
		give = func(fn func(*content.Page)) { fn(nil) }
	}
	give(func(*content.Page) {
		if once.Swap(true) {
			return
		}
		goes(nil)
		t.mu.Lock()
		t.with = p
		t.mu.Unlock()
		close(left)
	})
	late := time.NewTimer(handOver)
	defer late.Stop()
	again := time.NewTicker(5 * time.Millisecond)
	defer again.Stop()
	for waits := true; waits; {
		select {
		case <-left:
			waits = false
		case <-again.C:
			// That may be the page of a load that was given up, which nobody has any more.
			t.mu.Lock()
			if t.loads.Load() == nil && t.with != p { // p itself may just have come
				t.with = nil
			}
			t.mu.Unlock()
			t.of.poke()
		case <-late.C:
			if !once.Swap(true) { // they come when the window shows it
				t.mu.Lock()
				t.missed = p
				t.mu.Unlock()
				return func(live bool) {
					if !live {
						t.stays(p)
					}
				}
			}
			<-left
			waits = false
		}
	}
	t.loads.Store(p)
	goes(p)
	t.answer(p)
	return func(live bool) {
		t.loads.CompareAndSwap(p, nil)
		t.mu.Lock()
		if t.with == p && (!live || t.over) {
			t.with = nil
		}
		t.mu.Unlock()
		if !live {
			for _, s := range l {
				s.Shows()
			}
		}
		t.of.poke()
	}
}

// stays gives the page shown the session back, which has left it for missed, if that is p: it
// won't be shown.
func (t *toolsView) stays(p *content.Page) {
	t.mu.Lock()
	lost := t.missed == p
	if lost {
		t.missed = nil
	}
	t.mu.Unlock()
	if !lost {
		return
	}
	for _, s := range t.sessions() {
		t.Do(func(p *content.Page) {
			s.Goes(nil)
			s.Goes(p)
		})
	}
}

// follows has the session go to the page that the window shows now.
func (t *toolsView) follows(p *content.Page) {
	t.mu.Lock()
	with := t.with
	loading := with != nil && t.loads.Load() == with
	if !loading && (with == p || p != t.seen) {
		t.with = nil
	}
	t.mu.Unlock()
	was := t.seen
	if p == was {
		return
	}
	if t.seen = p; loading || with != nil && with == p {
		return
	}
	for _, s := range t.sessions() {
		if was != nil {
			s.Leaves(was)
		}
		s.Shows()
	}
}

// toolsAct is an event of the tools' own for the page.
type toolsAct struct {
	held content.Held
	fn   func(*content.Page, *dom.Node) content.ClickResult
	done func()
}

type openedTools struct {
	front *devtools.Frontend
	err   error
}

// Do is devtools.Target's.
func (t *toolsView) Do(fn func(*content.Page)) {
	t.mu.Lock()
	t.asks = append(t.asks, fn)
	t.mu.Unlock()
	if p := t.loads.Load(); p != nil {
		p.Runtime.PostAll(func() { t.answer(p) })
	}
	t.of.poke()
}

// CanPause is devtools.Pauser's: a script that runs in the window's own goroutine must not stop.
func (t *toolsView) CanPause(p *content.Page) bool {
	return t.of.apart.Load() == p || t.loads.Load() == p
}

// Watch is devtools.Target's.
func (t *toolsView) Watch() *fetch.Watch { return &t.of.watch }

// Navigate and Reload are devtools.Target's: they come from the goroutine of the page.
func (t *toolsView) Navigate(address string) {
	t.tell(func(layout.Context) { t.of.navigate(address, true) })
}

// NavigateFrom is devtools.Referred's.
func (t *toolsView) NavigateFrom(address, referrer string) {
	t.tell(func(layout.Context) { t.of.navigateFrom(content.Referral{Referrer: referrer}, address, true) })
}

func (t *toolsView) Reload(anew bool) {
	t.tell(func(layout.Context) {
		t.of.anew = anew
		t.of.reload()
		t.of.anew = false
	})
}

// StopLoading is devtools.Stopper's.
func (t *toolsView) StopLoading() {
	t.tell(func(layout.Context) {
		if t.of.loading {
			t.of.stopLoad()
		}
	})
}

// Close is devtools.Closer's: the page may still ask to stay.
func (t *toolsView) Close() {
	t.tell(func(layout.Context) { t.of.win.closeTab(t.of.win.tabOf(t.of.seat)) })
}

// ID names the tab for the tools, as those of other tabs know it.
func (t *toolsView) ID() string { return t.of.seat.ID() }

// Front is devtools.Fronter's.
func (t *toolsView) Front() { t.toFront(false, nil) }

// Focus is devtools.Focuser's.
func (t *toolsView) Focus() { t.toFront(true, nil) }

// FocusThen is devtools.ShownFocuser's.
func (t *toolsView) FocusThen(done func()) { t.toFront(true, done) }

func (t *toolsView) toFront(focus bool, done func()) {
	t.tell(func(gtx layout.Context) {
		w := t.of.win
		w.selectTab(slices.Index(w.tabs, t.of))
		if w.opt.Raise != nil {
			w.opt.Raise()
		}
		if focus {
			gtx.Execute(key.FocusCmd{Tag: &t.of.web.viewTag})
		}
		if done != nil {
			seen := !w.minimized && w.tab() == t.of
			t.of.behind.Store(!seen)
			t.Do(func(p *content.Page) {
				if p != nil && seen {
					p.SetHidden(false)
				}
				done()
			})
		}
	})
}

// Emulate has the tab be another device for the pages to come; the one that it shows is told
// by the session, from any goroutine.
func (t *toolsView) Emulate(e *content.Emulation) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.over {
		t.of.device.Store(e)
		t.of.poke()
	}
}

// Act and IgnoreInput are devtools.Hands's.
func (t *toolsView) Act(held content.Held, fn func(*content.Page, *dom.Node) content.ClickResult, done func()) {
	t.tell(func(layout.Context) { t.acts = append(t.acts, toolsAct{held, fn, done}) })
}

func (t *toolsView) IgnoreInput(ignore bool) { t.tell(func(layout.Context) { t.deaf = ignore }) }

// act gives the page the events that wait for it, one after the other.
func (t *toolsView) act() {
	w := t.of
	if t.acting != nil && w.web.shown() != t.seen { // it went with its page
		t.acting()
		t.acting = nil
	}
	for len(t.acts) > 0 && t.acting == nil && w.web.away == nil && !t.ended {
		a := t.acts[0]
		t.acts = t.acts[1:]
		if w.web.page == nil {
			a.done()
			continue
		}
		t.seen = w.web.page
		t.acting = a.done
		w.script(a.fn, func(res content.ClickResult) {
			if t.acting = nil; w.web.page != nil {
				w.applyWebResult(res, modifiersOf(a.held))
			}
			a.done()
			w.poke()
		})
	}
}

func modifiersOf(h content.Held) (m key.Modifiers) {
	for _, k := range []struct {
		on  bool
		mod key.Modifiers
	}{{h.Shift, key.ModShift}, {h.Ctrl, key.ModCtrl}, {h.Alt, key.ModAlt}, {h.Meta, key.ModCommand}} {
		if k.on {
			m |= k.mod
		}
	}
	return m
}

// deaf reports whether the developer tools keep the person's input from the page.
func (w *Tab) deaf() bool {
	return w.tools != nil && w.tools.deaf || w.guests != nil && w.guests.deaf
}

// tell has the window do fn in its next frame.
func (t *toolsView) tell(fn func(layout.Context)) {
	t.mu.Lock()
	t.told = append(t.told, fn)
	t.mu.Unlock()
	t.of.poke()
}

// answer does what the tools have asked of the tab's page, on its goroutine, and
// reports whether there was something.
func (t *toolsView) answer(p *content.Page) (did bool) {
	for {
		t.mu.Lock()
		if len(t.asks) == 0 || t.with != nil && t.with != p {
			t.mu.Unlock()
			return did
		}
		fn := t.asks[0]
		t.asks[0] = nil
		t.asks = t.asks[1:]
		t.mu.Unlock()
		did = true
		fn(p)
	}
}

func (t *toolsView) asked() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.asks) > 0
}

// openTools shows the developer tools with a panel of theirs, "" for the last one,
// and then does then with them.
func (w *Tab) openTools(panel string, then func(*devtools.Frontend)) {
	if t := w.tools; t != nil {
		t.focus = true
		t.raise()
		if then != nil {
			t.when(then)
		}
		w.poke()
		return
	}
	t := &toolsView{of: w, tab: newTab(w.win, nil), live: make(chan *devtools.Frontend, 1), opened: make(chan openedTools, 1), docked: true, focus: true}
	if then != nil {
		t.then = append(t.then, then)
	}
	w.tools, t.files.of = t, w
	tab := t.tab
	tab.toolsOf, tab.toolsIn = w, t
	ctx := tab.pageContext()
	view := viewSize{w: 1200, h: 700, scale: 1}
	if v := w.win.view.Load(); v != nil {
		view = viewSize{w: v.w * v.scale / v.dp, h: v.h * v.scale / v.dp, scale: v.dp}
	}
	opt := tab.pageOptions(ctx, ctx, view, w.win.ensureFetcher(), nil)
	opt.Icons, opt.Passwords, opt.Permissions, opt.DarkMode = nil, nil, content.Permissions{PickColor: tab.pickColor}, !w.pal.light
	t.zoom.Store(tab.Zoom())
	win := devtools.Window{
		ZoomFactor: func() float64 { return t.zoom.Load().(float64) },
		Zoom: func(step int) {
			t.tell(func(layout.Context) {
				switch step {
				case 1:
					tab.ZoomIn()
				case -1:
					tab.ZoomOut()
				default:
					tab.ResetZoom()
				}
				t.zoom.Store(tab.Zoom())
			})
		},
		OffRecord:    w.win.incognito(),
		Restart:      func() { t.tell(func(layout.Context) { w.win.restart() }) },
		SetDocked:    func(on bool) { t.tell(func(layout.Context) { t.dock(on) }) },
		SetBounds:    func(b devtools.Bounds) { t.tell(func(layout.Context) { t.setBounds(b) }) },
		Close:        func() { t.tell(func(layout.Context) { w.closeTools(true) }) },
		BringToFront: func() { t.tell(func(layout.Context) { t.focus = true; t.raise() }) },
		Open:         func(address string) { t.tell(func(layout.Context) { w.win.openTab(address, true) }) },
		Copy:         tab.toClipboard,
		Certificates: func(chain [][]byte) {
			t.tell(func(layout.Context) {
				if t.out.Load() != nil {
					tab.showCerts(chain)
				} else {
					w.showCerts(chain)
				}
			})
		},
		Menu: func(x, y float64, items []devtools.MenuItem) {
			t.tell(func(layout.Context) { t.menu(x, y, items) })
		},
		Live: func(f *devtools.Frontend) func(func()) bool {
			if ctx.Err() != nil {
				return nil
			}
			t.live <- f
			w.poke()
			return tab.turnsOf(ctx, f.Page)
		},
		Loaded:   func() { t.tell(func(layout.Context) { t.hears() }) },
		Inspects: func(address string) { t.tell(func(layout.Context) { t.at.Store(address); t.tab.poke() }) },
		Save:     t.files.save,
		Append:   t.files.add,
		SaveEnd:  t.files.end,
		Folders:  t.folders(),
	}
	target := devtools.Target(t)
	if w.worker != nil {
		target, win.SetDocked, t.docked = devtools.OfWorker(w.worker), nil, false
	}
	tab.opt.Go("gomium-devtools", func() {
		w.win.readToolsPlace(ctx)
		f, err := devtools.Open(ctx, opt, target, win, panel)
		t.opened <- openedTools{f, err}
		w.poke()
	})
	w.poke()
}

// when does fn with the tools once they are there.
func (t *toolsView) when(fn func(*devtools.Frontend)) {
	if !t.ready {
		t.then = append(t.then, fn)
		return
	}
	fn(t.front)
}

// closeTools ends them; focus gives the keyboard back to the page.
func (w *Tab) closeTools(focus bool) {
	t := w.tools
	if t == nil {
		return
	}
	w.tools, t.ended = nil, true
	w.inspects.Store(nil)
	t.mu.Lock()
	t.over = true
	if t.loads.Load() == nil {
		t.with = nil
	}
	w.device.Store(nil)
	t.mu.Unlock()
	t.shutWindow()
	t.files.close()
	if focus {
		w.web.wantKeys = true
	}
	if t.held.over != nil {
		t.held.over.Close()
	}
	w.parting = append(w.parting, t)
	if t.front != nil {
		t.front.Session.Close()
		t.quiet.Store(true)
		t.tab.close()
	} else {
		t.tab.stop() // its load must not wait for the window
		w.opt.Go("gomium-devtools", func() {
			o := <-t.opened
			select {
			case f := <-t.live:
				o.front = f
			default:
			}
			if o.front != nil {
				_ = o.front.Close()
			}
			t.quiet.Store(true)
			w.poke()
		})
	}
}

// again loads the tools anew, as their own page has asked for: they do so after a change of
// some settings.
func (t *toolsView) again() {
	t.tell(func(layout.Context) {
		if w := t.of; w.tools == t {
			w.closeTools(true)
			w.openTools("", nil)
		}
	})
}

// toolsError is how long the window says that the tools don't open.
const toolsError = 6 * time.Second

// toggleTools is F12.
func (w *Tab) toggleTools() {
	if w.tools != nil && w.tools.out.Load() == nil {
		w.closeTools(true)
	} else {
		w.openTools("", nil)
	}
}

// serveTools does what the tools have told the window. A frame begins with it.
func (w *Tab) serveTools(gtx layout.Context) {
	if !w.web.has() && len(w.parting) > 0 {
		answerTools(w.parting, nil)
		w.parting = stillParting(w.parting)
	}
	w.serveGuests(gtx)
	t := w.tools
	if t == nil {
		return
	}
	for _, fn := range t.takeTold() {
		if fn(gtx); t.ended {
			return
		}
	}
	select {
	case f := <-t.live:
		t.take(f)
	default:
	}
	select {
	case o := <-t.opened:
		if o.err != nil {
			log.Printf("gomium: developer tools: %v", o.err)
			t.opened <- openedTools{} // for closeTools
			w.showActionToast("Couldn't open the developer tools: "+o.err.Error(), toolsError)
			w.closeTools(true)
			return
		}
		t.shows = true
		t.take(o.front)
		if w.worker != nil {
			t.dock(false)
		}
		t.loaded = true
		t.hears()
	default:
	}
	t.tab.do(t.tab.takeTurns)
	if err := t.tab.renderer.Load().group.Failed(); err != nil {
		log.Printf("gomium: the developer tools have crashed: %v", err)
		t.tab.crashed(err)
		w.closeTools(true)
		return
	}
	t.tellCrash()
	t.serve()
}

// tellCrash tells the sessions with the tab once that its page has crashed.
func (t *toolsView) tellCrash() {
	if t.of.err == t.failed {
		return
	}
	t.failed = t.of.err
	if _, bad := lost(t.failed); bad {
		for _, s := range t.sessions() {
			s.Crashed()
		}
	}
}

// serve is what a frame does for the sessions with the tab.
func (t *toolsView) serve() {
	if t.of.worker != nil { // their session is with that
		return
	}
	if t == t.of.guests {
		t.tellCrash()
	}
	if t.front != nil || t == t.of.guests {
		t.follows(t.of.web.shown())
	}
	t.act()
	if !t.of.web.has() && !t.of.blankComes() { // else its page's own goroutine does it
		t.answer(nil)
	}
}

// take gives the tools their page, unless they have it.
func (t *toolsView) take(f *devtools.Frontend) {
	if t.front != nil {
		return
	}
	t.front = f
	t.of.inspects.Store(t)
	ws := &t.tab.web
	ws.page = f.Page
	ws.dirtyLayout, ws.dirtyPaint = true, true
	t.tab.poke()
}

// hears has the tools do what waited for them.
func (t *toolsView) hears() {
	t.ready = true
	for _, fn := range t.then {
		fn(t.front)
	}
	t.then = nil
}

// answerTools does what the developer tools ask of page p, and those that are
// closed: what they have of the page ends then. It runs where p may be used.
func answerTools(l []*toolsView, p *content.Page) (did bool) {
	for _, t := range l {
		if t != nil {
			did = t.answer(p) || did
		}
	}
	return did
}

// stillParting leaves out those that have asked their last.
func stillParting(l []*toolsView) (out []*toolsView) {
	for _, t := range l {
		if !t.quiet.Load() || t.asked() {
			out = append(out, t)
		}
	}
	return out
}

// toolsHaveKeys reports whether the keyboard is with the developer tools.
func (w *Tab) toolsHaveKeys(gtx layout.Context) bool {
	return w.tools != nil && (gtx.Focused(&w.tools.tab.web.viewTag) || gtx.Focused(&w.tools.beside.tag))
}

// toolsTook has the page lose the focus to the developer tools, and get it back, as in
// Chromium: what is :focus there is gone while the person works in them.
func (w *Tab) toolsTook(gtx layout.Context) {
	t, took := w.tools, false
	if t != nil && t.shows {
		if out := t.out.Load(); out != nil {
			took = w.win.toolsFront.Load() == out
		} else {
			took = w.toolsHaveKeys(gtx)
		}
	}
	if w.toolsKeys.Swap(took) != took {
		w.poke()
	}
}

// workIn notes that the person works in the tools t now, or in the window itself.
func (w *Window) workIn(t *toolsView) {
	var out *ToolsWindow
	if t != nil {
		out = t.out.Load()
	}
	w.toolsFront.Store(out)
}

// withTools draws the developer tools, and page in the room that they leave for it.
func (w *Tab) withTools(gtx layout.Context, page func(layout.Context)) {
	t, size := w.tools, gtx.Constraints.Max
	if t == nil || t.front == nil || w.web.full {
		page(gtx)
		return
	}
	if t.out.Load() != nil {
		t.around(gtx, page)
		return
	}
	if !t.shows { // they get ready behind the page
		page(gtx)
		hidden := op.Record(gtx.Ops)
		t.show(gtx, w.viewY)
		hidden.Stop()
		return
	}
	top := 0
	if !t.docked { // and the host has no window for them: the lower half
		top = size.Y / 2
	}
	below := gtx
	below.Constraints = layout.Exact(image.Pt(size.X, size.Y-top))
	at := op.Offset(image.Pt(0, top)).Push(gtx.Ops)
	t.show(below, w.viewY+top)
	at.Pop()
	r := t.room(float64(gtx.Metric.PxPerDp), size)
	if r.Empty() {
		return
	}
	offset := op.Offset(r.Min).Push(gtx.Ops)
	clipped := clip.Rect{Max: r.Size()}.Push(gtx.Ops)
	inner := gtx
	inner.Constraints = layout.Exact(r.Size())
	was := w.viewY
	w.viewX, w.viewY = r.Min.X, was+r.Min.Y
	page(inner)
	w.touchCursor(inner)
	clipped.Pop()
	offset.Pop()
	if ws := &t.tab.web; ws.cacheValid {
		at := op.Offset(image.Pt(0, top)).Push(gtx.Ops)
		t.overPage(gtx, ws.scrollY, ws.cacheScale, &ws.viewTag, ws.cursor, func() { t.tab.lastOp().Add(gtx.Ops); paint.PaintOp{}.Add(gtx.Ops) })
		at.Pop()
	}
}

// room is where the page goes in size: all of it until the tools have said so.
func (t *toolsView) room(scale float64, size image.Point) image.Rectangle {
	all := image.Rectangle{Max: size}
	if !t.docked {
		return image.Rect(0, 0, size.X, size.Y/2)
	}
	if t.bounds == (devtools.Bounds{}) {
		return all
	}
	px := func(v float64) int { return int(math.Round(v * scale)) }
	b := t.bounds
	return image.Rect(px(b.X), px(b.Y), px(b.X+b.Width), px(b.Y+b.Height)).Intersect(all)
}

// unseenTools runs the tools of a tab that isn't shown, and answers them.
func (w *Tab) unseenTools(gtx layout.Context) {
	w.serveTools(gtx)
	t, g := w.tools, w.guests
	if (t != nil && t.asked() || g != nil && g.asked() || len(w.parting) > 0) && w.web.has() && w.takeBack(0) && w.web.page != nil {
		w.runAway(0, func(p *content.Page, focused *dom.Node) (tickResult, *dom.Node) {
			return tickResult{dirty: p.ConsumeDOMChanged()}, focused
		}, nil)
		w.web.away.miss()
	}
	if t != nil && !t.ended && t.front != nil && t.out.Load() == nil {
		t.tab.do(func() { t.tab.runUnseen(gtx) })
	}
}

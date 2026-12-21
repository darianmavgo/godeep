package gofargio

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/apps/gofar"
	"godeep/pkg/settings"
	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// Tab strip sizes.
const (
	stripH   = unit.Dp(34)
	tabMaxW  = unit.Dp(220)
	tabMinW  = unit.Dp(72)
	tabGap   = unit.Dp(2)
	maxTabs  = 64
	closeBox = unit.Dp(16)
)

// Window is GoFar's window: a strip of tabs over the tab shown. Every tab
// keeps its own page, history and loads; one in the back goes on loading.
// One goroutine, the window's, owns them all.
type Window struct {
	th       *material.Theme
	opt      Options
	pal      palette
	wake     chan struct{}
	fetcher  *fetch.Fetcher
	tabs     []*Tab
	cur      int
	opened   int // tabs opened from the shown one since it was shown
	showSide bool

	newBtn widget.Clickable
	picks  map[*Tab]*widget.Clickable
	closes map[*Tab]*widget.Clickable

	bookmarks      []settings.WebBookmark
	bookmarkSet    map[string]bool
	historyEntries []settings.WebHistoryEntry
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
		th: th, opt: opt, pal: pick(th), wake: make(chan struct{}, 1), fetcher: f, showSide: true,
		picks: map[*Tab]*widget.Clickable{}, closes: map[*Tab]*widget.Clickable{},
		bookmarkSet: map[string]bool{},
	}
	w.loadBrowserData()
	w.tabs = []*Tab{newTab(w, target)}
	return w
}

func (w *Window) ensureFetcher() *fetch.Fetcher {
	if w.fetcher == nil {
		w.fetcher = fetch.New()
	}
	return w.fetcher
}

// Page is the shown tab's active Blink/QuickJS page, nil for non-HTML targets.
func (w *Window) Page() *content.Page { return w.tab().web.page }

// Wake is sent to when a load in any tab finishes: the host redraws then.
func (w *Window) Wake() <-chan struct{} { return w.wake }

// Loading reports whether the tab shown is loading a page.
func (w *Window) Loading() bool { return w.tab().loading }

// Doc is the shown tab's page, nil before its first one loads.
func (w *Window) Doc() (*gofar.Document, error) { return w.tab().doc, w.tab().err }

// Tabs is how many tabs are open.
func (w *Window) Tabs() int { return len(w.tabs) }

// Closed stops every tab's loads.
func (w *Window) Closed() {
	for _, t := range w.tabs {
		t.close()
	}
}

func (w *Window) tab() *Tab { return w.tabs[w.cur] }

// OpenTab opens target in a new tab; show: switch to it. Call it on the
// window's goroutine.
func (w *Window) OpenTab(target string, show bool) { w.openTab(target, show) }

// openTab opens target in a new tab right of the shown one; show: switch
// to it.
func (w *Window) openTab(target string, show bool) {
	if len(w.tabs) >= maxTabs {
		w.tab().navigate(target, true)
		return
	}
	// Chromium's order: tabs opened from a page go after it in the order
	// they were opened, until another tab is shown.
	t := newTab(w, target)
	at := min(w.cur+1+w.opened, len(w.tabs))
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
}

func (w *Window) selectTab(i int) {
	if i >= 0 && i < len(w.tabs) {
		w.setCur(i)
	}
}

func (w *Window) setCur(i int) {
	if i != w.cur {
		w.opened = 0
	}
	w.cur = i
}

// Frame lays out one frame.
func (w *Window) Frame(gtx layout.Context) {
	for _, t := range w.tabs {
		t.receive() // tabs in the back load too
	}
	w.keys(gtx)
	w.clicks(gtx)
	paint.Fill(gtx.Ops, w.pal.page)
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(w.strip),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop() // the tab paints only its rectangle
			w.tab().frame(gtx)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
	)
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
			w.openTab(HomeURL, true)
			gtx.Execute(key.FocusCmd{Tag: &w.tab().bar})
			w.tab().bar.SetCaret(w.tab().bar.Len(), 0)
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
		w.openTab(HomeURL, true)
		gtx.Execute(key.FocusCmd{Tag: &w.tab().bar})
		w.tab().bar.SetCaret(w.tab().bar.Len(), 0)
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

// strip is the tab strip: Chromium's shape on sqlswift's colours. Tabs
// share the width, between tabMinW and tabMaxW; the shown one joins the
// bar below it.
func (w *Window) strip(gtx layout.Context) layout.Dimensions {
	h := gtx.Dp(stripH)
	width := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(width, h))
	fill(gtx, w.pal.strip, image.Pt(width, h))
	pad := gtx.Dp(8)
	plusW := gtx.Dp(30)
	room := width - 2*pad - plusW
	n := len(w.tabs)
	tw := min(gtx.Dp(tabMaxW), max(gtx.Dp(tabMinW), (room-(n-1)*gtx.Dp(tabGap))/n))
	x := pad
	top := gtx.Dp(6)
	for i, t := range w.tabs {
		if x+tw > pad+room && i > w.cur {
			break // no room: the tabs right of the shown one are hidden
		}
		st := op.Offset(image.Pt(x, top)).Push(gtx.Ops)
		w.tabButton(gtx, t, i == w.cur, image.Pt(tw, h-top))
		st.Pop()
		x += tw + gtx.Dp(tabGap)
	}
	st := op.Offset(image.Pt(x+gtx.Dp(2), top+gtx.Dp(2))).Push(gtx.Ops)
	w.newBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		sz := image.Pt(gtx.Dp(24), gtx.Dp(24))
		if w.newBtn.Hovered() {
			rrect(gtx, sz, gtx.Dp(4), w.pal.head)
		}
		gtx.Constraints = layout.Exact(sz)
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return w.label(gtx, "+", sans, 17, w.pal.dim, font.Normal)
		})
	})
	st.Pop()
	return layout.Dimensions{Size: image.Pt(width, h)}
}

func (w *Window) tabButton(gtx layout.Context, t *Tab, active bool, sz image.Point) {
	pickC := clickable(w.picks, t)
	closeC := clickable(w.closes, t)
	pickC.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		r := gtx.Dp(7)
		switch {
		case active:
			// Rounded on top, square where it meets the bar.
			defer clip.RRect{Rect: image.Rectangle{Max: sz}, NW: r, NE: r}.Push(gtx.Ops).Pop()
			paint.ColorOp{Color: w.pal.bar}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
		case pickC.Hovered():
			rrect(gtx, image.Pt(sz.X, sz.Y-gtx.Dp(4)), r, withAlpha(w.pal.ink, 0x12))
		}
		pointer.CursorPointer.Add(gtx.Ops)
		return layout.Dimensions{Size: sz}
	})
	// The title, clipped before the close box.
	box := gtx.Dp(closeBox)
	textW := sz.X - gtx.Dp(12) - box - gtx.Dp(8)
	col := w.pal.dim
	if active {
		col = w.pal.ink
	}
	title := t.title()
	if t.loading {
		title = "◌ " + title
	}
	cl := clip.Rect{Min: image.Pt(gtx.Dp(12), 0), Max: image.Pt(gtx.Dp(12)+textW, sz.Y)}.Push(gtx.Ops)
	st := op.Offset(image.Pt(gtx.Dp(12), (sz.Y-gtx.Sp(12.5))/2-gtx.Dp(2))).Push(gtx.Ops)
	lgtx := gtx
	lgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, sz.Y)}
	w.label(lgtx, title, sans, 12.5, col, font.Normal)
	st.Pop()
	cl.Pop()
	// The close box.
	st = op.Offset(image.Pt(sz.X-box-gtx.Dp(8), (sz.Y-box)/2)).Push(gtx.Ops)
	closeC.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bs := image.Pt(box, box)
		if closeC.Hovered() {
			rrect(gtx, bs, box/2, withAlpha(w.pal.ink, 0x22))
		}
		gtx.Constraints = layout.Exact(bs)
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return w.label(gtx, "×", sans, 13, w.pal.dim, font.Normal)
		})
	})
	st.Pop()
}

func (w *Window) label(gtx layout.Context, s string, f font.Font, size unit.Sp, c color.NRGBA, wt font.Weight) layout.Dimensions {
	l := material.Label(w.th, size, s)
	l.Font = f
	l.Font.Weight = wt
	l.Color = c
	l.MaxLines = 1
	gtx.Constraints.Min = image.Point{}
	return l.Layout(gtx)
}

func rrect(gtx layout.Context, sz image.Point, r int, c color.NRGBA) {
	defer clip.UniformRRect(image.Rectangle{Max: sz}, r).Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

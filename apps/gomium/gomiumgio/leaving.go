package gomiumgio

import (
	"image"
	"image/color"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// Before a tab leaves its page, the page hears of it (beforeunload) and can have
// the user asked: it may hold something that isn't saved. When the next page is
// there, or the tab closes, it hears that it is no longer shown (pagehide), and
// sends or keeps what it has to.

const (
	// askWait is how long a page may take to say whether it lets the tab go, and
	// goneWait how long the window waits for what it does when it is left. A page
	// that hangs doesn't keep the user. Chromium's kUnloadTimeout is 500 ms.
	askWait  = 500 * time.Millisecond
	goneWait = 200 * time.Millisecond
)

// departure is a step away from the page that waits for its answer.
type departure struct {
	step   func()
	by     time.Time // when it is taken without an answer
	told   bool      // the page has been asked
	asks   bool      // the page wants the user asked
	reload bool
	closes bool // the window

	// what the step goes by
	byPage bool
	from   *content.Referral
	comes  string

	yes, no widget.Clickable
	scrim   int
}

// mayGo reports whether the tab can leave its page now. If the page has a say in
// it, step runs when that has let it go, and never if the user stays.
func (w *Tab) mayGo(reload bool, step func()) bool {
	w.closeDialog(false, "") // so the page can go on, and is asked
	w.clearPasskeyPrompt(true)
	p := w.web.shown()
	if w.agreed || w.err != nil || p == nil || !p.HearsLeave() {
		return true
	}
	if d := w.departs; d != nil && d.asks {
		return false // the user is being asked
	}
	w.departs = &departure{step: step, by: time.Now().Add(askWait), reload: reload, byPage: w.byPage, from: w.from, comes: w.comes}
	w.depart()
	return false
}

// MayClose reports whether the window can close now. If pages have a say in it,
// they are asked one after another, and the window closes by itself when all have
// let it go; if the user stays with one, it doesn't.
func (w *Window) MayClose() bool {
	if w.leaves {
		return true
	}
	for _, t := range append([]*Tab(nil), w.tabs...) {
		if t.parted {
			continue
		}
		if t.departs != nil && !t.departs.asks && t.departs.closes {
			return false // it is being asked
		}
		if !t.mayGo(false, func() {
			if t.parted = true; w.MayClose() && w.opt.Close != nil {
				w.opt.Close()
			}
		}) {
			if t.departs != nil {
				t.departs.closes = true
			}
			if i := w.tabOf(t.seat); i >= 0 && t.departs != nil && t.departs.asks {
				w.setCur(i)
			}
			return false
		}
		t.parted = true
	}
	w.leaves = true
	return true
}

// depart asks the page as soon as its scripts have time, and takes the step when
// it has answered or its time is over.
func (w *Tab) depart() {
	d := w.departs
	if d == nil || d.asks {
		return
	}
	if !w.web.has() || !time.Now().Before(d.by) {
		w.takeStep(d)
		return
	}
	if d.told || !w.takeBack(0) || w.web.page == nil {
		return
	}
	d.told = true
	ask := false
	w.script(func(p *content.Page, _ *dom.Node) content.ClickResult {
		ask = p.AskLeave()
		return content.ClickResult{}
	}, func(res content.ClickResult) {
		if w.departs != d { // it took too long
			return
		}
		if ask {
			w.dialogs.mu.Lock()
			w.dialogs.leaves = true
			w.dialogs.mu.Unlock()
			ask = w.asks("beforeunload", "", "") || !w.opt.Unseen
		}
		if d.asks = ask; !ask {
			w.takeStep(d)
			return
		}
		if i := w.win.tabOf(w.seat); i >= 0 {
			w.win.setCur(i)
		}
		w.poke()
	})
}

// takeStep takes the step.
func (w *Tab) takeStep(d *departure) {
	w.departs = nil
	byPage, from, comes, agreed := w.byPage, w.from, w.comes, w.agreed
	w.byPage, w.from, w.comes, w.agreed = d.byPage, d.from, d.comes, true
	defer func() { w.byPage, w.from, w.comes, w.agreed = byPage, from, comes, agreed }()
	d.step()
	w.poke()
}

// tellGone tells the page that it is no longer shown, and that it is kept if the
// tab may keep it and nothing else is against that.
func (w *Tab) tellGone(mayKeep bool) {
	ws := &w.web
	w.keeps, w.whyNot = false, "Unknown"
	if ws.away != nil {
		ws.away.then = func() {} // too late for that
	}
	if !ws.has() || !w.takeBack(goneWait) || ws.page == nil {
		return
	}
	if ws.page.Runtime == nil { // no script to tell
		w.whyNot = w.mayNotKeep(mayKeep, ws.page)
		w.keeps = w.whyNot == ""
		return
	}
	var why string
	w.runAway(0, func(p *content.Page, focused *dom.Node) (tickResult, *dom.Node) {
		why = w.mayNotKeep(mayKeep, p)
		p.Leave(why == "")
		return tickResult{}, focused
	}, func() { w.keeps, w.whyNot = why == "", why })
	w.takeBack(goneWait)
}

// mayNotKeep is why p isn't kept, or "".
func (w *Tab) mayNotKeep(may bool, p *content.Page) string {
	if !may {
		return "BackForwardCacheDisabled"
	}
	return p.WhyNotKept()
}

// departures goes on with the steps that wait, and asks the user.
func (w *Window) departures(gtx layout.Context) {
	for _, t := range append([]*Tab(nil), w.tabs...) {
		d := t.departs
		t.dialogs.mu.Lock()
		t.dialogs.other = d != nil && d.asks
		t.dialogs.mu.Unlock()
		if d == nil {
			continue
		}
		if !d.asks {
			if t.depart(); t.departs == d && !d.asks {
				gtx.Execute(op.InvalidateCmd{At: d.by})
			}
			continue
		}
		if t != w.tab() {
			continue
		}
		stay, leave := d.no.Clicked(gtx), d.yes.Clicked(gtx)
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: &d.scrim, Kinds: pointer.Press}, key.FocusFilter{Target: &d.scrim},
				key.Filter{Focus: &d.scrim, Name: key.NameEscape}, key.Filter{Focus: &d.scrim, Name: key.NameReturn}, key.Filter{Focus: &d.scrim, Name: key.NameEnter})
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); ok && e.State == key.Press {
				stay, leave = stay || e.Name == key.NameEscape, leave || e.Name != key.NameEscape
			}
		}
		switch {
		case stay:
			t.leaves(d, false)
		case leave:
			t.leaves(d, true)
		}
	}
}

// layoutDeparture draws the question over the page, with Chromium's words.
func (w *Window) layoutDeparture(gtx layout.Context) {
	d := w.tab().departs
	if d == nil || !d.asks {
		return
	}
	title, yes := "Leave site?", "Leave"
	if d.reload {
		title, yes = "Reload site?", "Reload"
	}
	all := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	event.Op(gtx.Ops, &d.scrim)
	all.Pop()
	gtx.Execute(key.FocusCmd{Tag: &d.scrim})
	sz := image.Pt(min(gtx.Dp(448), gtx.Constraints.Max.X), gtx.Dp(152))
	defer op.Offset(image.Pt((gtx.Constraints.Max.X-sz.X)/2, gtx.Dp(stripH+barH))).Push(gtx.Ops).Pop()
	rrect(gtx, sz, gtx.Dp(12), w.pal.ruleStrong)
	in := op.Offset(image.Pt(1, 1)).Push(gtx.Ops)
	bg := w.pal.strip
	if w.pal.light {
		bg = w.pal.page
	}
	rrect(gtx, sz.Sub(image.Pt(2, 2)), gtx.Dp(11), bg)
	in.Pop()
	left, right := gtx.Dp(20), sz.X-gtx.Dp(20)
	w.labelMid(gtx, title, 15, w.pal.ink, image.Rect(left, gtx.Dp(16), right, gtx.Dp(44)))
	w.labelMid(gtx, "Changes you made may not be saved.", 13, w.pal.dim, image.Rect(left, gtx.Dp(48), right, gtx.Dp(76)))
	button := func(c *widget.Clickable, text string, right int, bg, ink color.NRGBA) int {
		b := image.Pt(max(gtx.Dp(72), w.labelWidth(gtx, text, 13)+gtx.Dp(32)), gtx.Dp(36))
		at := image.Pt(right-b.X, sz.Y-gtx.Dp(16)-b.Y)
		defer op.Offset(at).Push(gtx.Ops).Pop()
		bgtx := gtx
		bgtx.Constraints = layout.Exact(b)
		c.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
			rrect(gtx, b, b.Y/2, bg)
			x := (b.X - w.labelWidth(gtx, text, 13)) / 2
			w.labelMid(gtx, text, 13, ink, image.Rect(x, 0, b.X, b.Y))
			return layout.Dimensions{Size: b}
		})
		return at.X - gtx.Dp(8)
	}
	next := button(&d.no, "Cancel", right, w.pal.chip, w.pal.ink)
	button(&d.yes, yes, next, w.pal.accent, w.pal.onAccent())
}

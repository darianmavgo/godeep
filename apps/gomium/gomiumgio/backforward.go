package gomiumgio

import (
	"image"
	"net/url"
	"strings"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"
	"golang.org/x/net/publicsuffix"
)

// The pages of a tab, which the Back and the Forward button list when they are
// held down, pulled down or clicked with the right button (BackForwardMenuModel
// and ToolbarButton).
const (
	maxSteps    = 12  // kMaxHistoryItems
	maxChapters = 5   // kMaxChapterStops
	stepsWidth  = 700 // kMaxBackForwardMenuWidth, in dp

	holdTime = 500 * time.Millisecond
	pullDown = 4 // dp
)

// holdButton is a button of the toolbar that also has a menu.
type holdButton struct {
	area   image.Rectangle // in the toolbar
	down   pointer.Buttons
	since  time.Time // when the left button went down; zero once that is over
	y      float32
	opened bool // the menu, by the press that lasts or was the last
	at     image.Point
}

// holdEvents opens the menu of h, of the entries in the direction d. Events of
// the buttons come before the click that a release makes.
func (w *Tab) holdEvents(gtx layout.Context, h *holdButton, d int) {
	m := &w.win.menu
	row := func(p image.Point) int { // of the menu, under the mouse that is still held
		if h.opened && m.child == nil {
			for i, r := range m.rows {
				if p.Add(image.Pt(0, gtx.Dp(stripH))).In(r) && i < len(m.items) && !m.items[i].dead() {
					return i
				}
			}
		}
		return -1
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: h, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch e.Kind {
		case pointer.Press:
			h.down, h.opened, h.since = e.Buttons, false, time.Time{}
			if e.Buttons == pointer.ButtonPrimary && w.can(d) {
				h.since, h.y = gtx.Now, e.Position.Y
			}
		case pointer.Drag:
			if !h.since.IsZero() && e.Position.Y > h.y+float32(gtx.Dp(pullDown)) {
				w.showSteps(gtx, h, d)
			}
			if i := row(e.Position.Round()); h.opened {
				m.hot = i
			}
		case pointer.Release:
			in := e.Position.Round().In(h.area)
			switch {
			case h.opened:
				if i := row(e.Position.Round()); i >= 0 {
					m.chosen = i + 1
					gtx.Execute(op.InvalidateCmd{})
				}
			case h.down == pointer.ButtonSecondary && in && w.can(d):
				w.showSteps(gtx, h, d)
			case h.down == pointer.ButtonTertiary && in:
				if i, ok := w.stepTo(d); ok {
					w.stepIn(i, key.ModShortcut)
				}
			}
			h.down, h.since = 0, time.Time{}
		case pointer.Cancel:
			h.down, h.since = 0, time.Time{}
		}
	}
	if h.since.IsZero() {
		return
	}
	if due := h.since.Add(holdTime); gtx.Now.Before(due) {
		gtx.Execute(op.InvalidateCmd{At: due})
	} else {
		w.showSteps(gtx, h, d)
	}
}

// stepButton is what a click on c does. One that has opened the menu of h does
// nothing else.
func (w *Tab) stepButton(gtx layout.Context, c *widget.Clickable, h *holdButton, d int) {
	w.holdEvents(gtx, h, d)
	for {
		e, ok := c.Update(gtx)
		if !ok {
			return
		}
		if i, ok := w.stepTo(d); ok && !h.opened {
			w.stepIn(i, e.Modifiers)
		}
	}
}

// layout takes the presses on area too.
func (h *holdButton) layout(gtx layout.Context, area image.Rectangle) {
	h.area, h.at = area, image.Pt(area.Min.X, gtx.Dp(stripH)+area.Max.Y)
	defer clip.Rect(area).Push(gtx.Ops).Pop()
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, h)
}

func (w *Tab) showSteps(gtx layout.Context, h *holdButton, d int) {
	h.since = time.Time{}
	items := w.stepItems(gtx, d)
	if len(items) == 0 {
		return
	}
	h.opened = true
	m, at, n := &w.win.menu, w.at, len(w.history)
	m.show(h.at, 0, items)
	m.still = func() bool { return w.win.tab() == w && w.at == at && len(w.history) == n }
	m.of = h
}

// stepItems are the nearest entries in the direction d, then the last ones of
// other sites beyond them.
func (w *Tab) stepItems(gtx layout.Context, d int) (items []menuItem) {
	add := func(i int, line bool) {
		label := w.stepName(i)
		if room := gtx.Dp(stepsWidth); w.win.labelWidth(gtx, label, 12) > room {
			r := []rune(label)
			for len(r) > 0 && w.win.labelWidth(gtx, string(r)+"…", 12) > room {
				r = r[:len(r)-1-len(r)/50]
			}
			label = string(r) + "…"
		}
		it := menuItem{label: strings.ReplaceAll(label, "&", "&&"), own: true, line: line, act: func(layout.Context) { w.stepIn(i, w.win.menu.mods) }}
		if it.icon = w.win.pageIcon(w.history[i]); it.icon == "" {
			it.site = w.history[i]
		}
		items = append(items, it)
	}
	i := w.at + d
	for ; i >= 0 && i < len(w.history) && len(items) < maxSteps; i += d {
		add(i, false)
	}
	if len(items) == maxSteps {
		for n, at := 0, i-d; n < maxChapters; n++ {
			if at = chapter(w.history, at, d); at < 0 {
				break
			}
			add(at, n == 0)
		}
	}
	if len(items) > 0 && !w.win.incognito() {
		items = append(items, menuItem{label: "Show full history", icon: "history", line: true, act: func(layout.Context) { w.win.showOwn(HistoryURL) }})
	}
	return items
}

// chapter is the next entry from from on where one leaves a site, or -1: going
// back the last one of the site before, going forward the last one of the site
// of the next entry (GetIndexOfNextChapterStop).
func chapter(history []string, from, d int) int {
	if d < 0 {
		for i := from; i > 0; i-- {
			if !sameDomain(history[from], history[i-1]) {
				return i - 1
			}
		}
		return -1
	}
	if from++; from >= len(history) {
		return -1
	}
	for i := from + 1; i < len(history); i++ {
		if !sameDomain(history[from], history[i]) {
			return i - 1
		}
	}
	return len(history) - 1
}

// sameDomain is SameDomainOrHost, without private registries.
func sameDomain(a, b string) bool {
	of := func(at string) (host, domain string) {
		u, err := url.Parse(at)
		if err != nil {
			return "", ""
		}
		host = strings.ToLower(u.Hostname())
		suffix, icann := publicsuffix.PublicSuffix(host)
		for !icann {
			_, rest, ok := strings.Cut(suffix, ".")
			if !ok {
				return host, ""
			}
			suffix, icann = publicsuffix.PublicSuffix(rest)
		}
		name, ok := strings.CutSuffix(host, "."+suffix)
		if !ok {
			return host, ""
		}
		return host, name[strings.LastIndex(name, ".")+1:] + "." + suffix
	}
	h, d := of(a)
	h2, d2 := of(b)
	return h == h2 || d != "" && d == d2
}

// stepName is the title of the i-th entry, or its address.
func (w *Tab) stepName(i int) string {
	at := w.history[i]
	switch t := w.steps[i].title; {
	case t != "":
		return t
	case isHomeURL(at) && w.win.incognito():
		return "New Incognito Tab"
	case isHomeURL(at):
		return "New Tab"
	}
	at = strings.TrimPrefix(at, "http://")
	if host, ok := strings.CutSuffix(at, "/"); ok && !strings.Contains(strings.TrimPrefix(host, "https://"), "/") {
		return host
	}
	return at
}

// titled notes the title of the entry shown.
func (w *Tab) titled(title string) {
	if s := w.steps[w.at]; s.title != title && w.at >= 0 && w.at < len(w.history) {
		s.title = title
		w.setStep(w.at, s)
	}
}

// stepIn goes to the i-th entry, as DispositionFromEventFlags has it: in this
// tab, in a copy of it or in a window of its own.
func (w *Tab) stepIn(i int, mods key.Modifiers) {
	shift := mods.Contain(key.ModShift)
	if !shift && !mods.Contain(key.ModShortcut) {
		w.traverse(i)
		return
	}
	k, ok := w.asClosed()
	if !ok || i < 0 || i >= len(k.history) {
		return
	}
	k.at, k.title = i, w.stepName(i)
	if win := w.win; mods.Contain(key.ModShortcut) {
		if len(win.tabs) >= maxTabs {
			return
		}
		win.restore(k, win.tabOf(w.seat)+1)
		if !shift {
			win.setCur(win.tabOf(w.seat))
		}
	} else if win.opt.NewWindow != nil {
		win.opt.NewWindow(HomeURL, win.incognito(), func(to *Window) { to.fill(closedEntry{tabs: []keptTab{k}}) })
	}
}

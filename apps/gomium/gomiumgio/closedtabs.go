package gomiumgio

import (
	"image"
	"maps"
	"slices"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
)

// maxClosed is how many closed tabs and windows can be opened again
// (TabRestoreServiceHelper::kMaxEntries).
const maxClosed = 25

// keptTab is a closed tab: its history, with how far down the pages were.
type keptTab struct {
	trail
	docs  int
	seat  int // its place in the strip
	title string
}

// name is what a menu calls it.
func (k keptTab) name() string {
	if k.title != "" {
		return k.title
	}
	return k.history[k.at]
}

// closedEntry is what one Ctrl+Shift+T opens again: a tab, or a window's tabs.
type closedEntry struct {
	tabs   []keptTab
	cur    int
	window bool
	gone   time.Time
	id     int // for menus, which stay open while others close and reopen tabs
}

// asClosed is what is needed to open the tab again, or a copy of it. A tab that has
// shown only the new tab page is not worth it, as in Chromium.
func (w *Tab) asClosed() (keptTab, bool) {
	w.do(w.keepPlace)
	now := trail{w.history, w.at, w.places, w.steps, w.froms}
	if w.before != nil && w.loading && !w.live && len(w.before.history) > 0 {
		now = *w.before // the page that was still loading had not been shown
	}
	if len(now.history) == 0 || len(now.history) == 1 && isHomeURL(now.history[0]) {
		return keptTab{}, false
	}
	return keptTab{trail: now.clone(), docs: w.docs, seat: w.win.tabOf(w.seat), title: w.title()}, true
}

// clone is a copy that shares nothing with t, and shows no page.
func (t trail) clone() trail {
	return trail{slices.Clone(t.history), t.at, places{y: maps.Clone(t.places.y)}, maps.Clone(t.steps), maps.Clone(t.froms)}
}

// closing notes a tab that is about to close.
func (w *Window) closing(t *Tab) {
	if k, ok := t.asClosed(); ok {
		w.profile.close(closedEntry{tabs: []keptTab{k}})
	}
}

// closingAll notes the tabs of a window that closes: as one window if there are
// more than one.
func (w *Window) closingAll() {
	e := closedEntry{window: true}
	for i, t := range w.tabs {
		if k, ok := t.asClosed(); ok {
			if i <= w.cur {
				e.cur = len(e.tabs)
			}
			e.tabs = append(e.tabs, k)
		}
	}
	if len(e.tabs) == 0 {
		return
	}
	if len(e.tabs) == 1 {
		e.window = false
	}
	w.profile.close(e)
}

func (p *Profile) close(e closedEntry) {
	if p.incognito {
		return
	}
	p.closedMu.Lock()
	defer p.closedMu.Unlock()
	p.closedID++
	e.id, e.gone = p.closedID, time.Now()
	p.closed = append(p.closed, e)
	if n := len(p.closed) - maxClosed; n > 0 {
		p.closed = slices.Delete(p.closed, 0, n)
	}
}

// recentlyClosed are all of them, the last one at the end.
func (p *Profile) recentlyClosed() []closedEntry {
	p.closedMu.Lock()
	defer p.closedMu.Unlock()
	return slices.Clone(p.closed)
}

// takeClosed takes the entry with that id out, or only its k-th tab if k >= 0.
func (p *Profile) takeClosed(id, k int) (closedEntry, bool) {
	p.closedMu.Lock()
	defer p.closedMu.Unlock()
	i := slices.IndexFunc(p.closed, func(e closedEntry) bool { return e.id == id })
	if i < 0 || k >= len(p.closed[i].tabs) {
		return closedEntry{}, false
	}
	e := p.closed[i]
	if k < 0 || len(e.tabs) == 1 {
		p.closed = slices.Delete(p.closed, i, i+1)
		return e, true
	}
	one := closedEntry{tabs: []keptTab{e.tabs[k]}}
	one.tabs[0].seat = -1 // at the end: it is another window's place
	left := e
	left.tabs = slices.Delete(slices.Clone(e.tabs), k, k+1)
	if left.cur >= k {
		left.cur = max(0, left.cur-1)
	}
	p.closed[i] = left
	return one, true
}

// lastClosed is what was closed last, or false if there is nothing.
func (p *Profile) lastClosed(take bool) (closedEntry, bool) {
	p.closedMu.Lock()
	defer p.closedMu.Unlock()
	n := len(p.closed) - 1
	if n < 0 {
		return closedEntry{}, false
	}
	e := p.closed[n]
	if take {
		p.closed = slices.Delete(p.closed, n, n+1)
	}
	return e, true
}

// reopen is Ctrl+Shift+T.
func (w *Window) reopen() {
	if e, ok := w.profile.lastClosed(false); ok {
		w.reopenEntry(e.id, -1)
	}
}

// reopenEntry opens what was closed with that id, or its k-th tab if k >= 0.
func (w *Window) reopenEntry(id, k int) {
	all := w.profile.recentlyClosed()
	i := slices.IndexFunc(all, func(e closedEntry) bool { return e.id == id })
	if i < 0 {
		return // another window was faster
	}
	n := 1
	if e := all[i]; k < 0 && !(e.window && w.opt.NewWindow != nil) {
		n = len(e.tabs)
	}
	if len(w.tabs)+n > maxTabs && (k >= 0 || !all[i].window || w.opt.NewWindow == nil) {
		return
	}
	e, ok := w.profile.takeClosed(id, k)
	if !ok {
		return
	}
	if e.window && w.opt.NewWindow != nil {
		w.opt.NewWindow(HomeURL, false, func(to *Window) { to.fill(e) })
		return
	}
	for _, k := range e.tabs {
		at := k.seat
		if e.window || at < 0 {
			at = len(w.tabs)
		}
		w.restore(k, min(at, len(w.tabs)))
	}
}

// fill gives a new window the tabs of e, and no others.
func (w *Window) fill(e closedEntry) {
	empty := w.tabs[0]
	for _, k := range e.tabs {
		w.restore(k, len(w.tabs))
	}
	w.closeTab(w.tabOf(empty.seat))
	w.setCur(max(0, min(e.cur, len(w.tabs)-1)))
}

// restore opens k as the i-th tab and shows it.
func (w *Window) restore(k keptTab, i int) {
	t := newTab(w, nil)
	c := k.trail.clone()
	i = max(i, w.pinned())
	t.history, t.at, t.places, t.steps, t.froms, t.docs = c.history, c.at, c.places, c.steps, c.froms, k.docs
	w.tabs = slices.Insert(w.tabs, i, t)
	if w.cur >= i {
		w.cur++
	}
	w.setCur(i)
	t.comes = "back_forward"
	t.navigate(t.history[t.at], false)
	t.comes = ""
}

// newWindow is Ctrl+N.
func (w *Window) newWindow() {
	if w.opt.NewWindow != nil {
		w.opt.NewWindow(HomeURL, false, nil)
	}
}

// tabMenu is what the right button opens on the i-th tab: of
// TabMenuModel::Build what Gomium has, plus Reopen closed tab when the strip is full.
func (w *Window) tabMenu(t *Tab, at image.Point) {
	on := func(do func(i int)) func(layout.Context) {
		return func(layout.Context) {
			if i := w.tabOf(t.seat); i >= 0 {
				do(i)
			}
		}
	}
	shutAll := func(which func(i, of int) bool) func(layout.Context) {
		return on(func(of int) {
			for _, o := range slices.Clone(w.tabs) {
				if i := w.tabOf(o.seat); !o.pinned && which(i, w.tabOf(t.seat)) {
					w.closeTab(i)
				}
			}
		})
	}
	i := w.tabOf(t.seat)
	items := []menuItem{
		{label: "New tab to the right", off: len(w.tabs) >= maxTabs, act: func(gtx layout.Context) {
			i := w.tabOf(t.seat)
			if i < 0 {
				return
			}
			w.setCur(i)
			w.newTab(gtx)
		}},
	}
	if w.opt.NewWindow != nil {
		items = append(items, menuItem{label: "Move tab to new window", icon: "openinnew", off: len(w.tabs) <= 1, act: on(w.moveTabToNewWindow)})
	}
	reopen := w.reopenItem()
	reopen.line = true
	items = append(items,
		menuItem{label: "Reload", keys: "Ctrl+R", line: true, act: on(func(int) { t.reload() })},
		menuItem{label: "Duplicate", keys: keysFor(cmdDuplicate), off: len(w.tabs) >= maxTabs, act: on(w.duplicate)},
		w.pinItem(t),
		t.muteItem(),
		menuItem{label: "Copy link", icon: "copy", line: true, off: t.currentURL() == "", act: func(gtx layout.Context) { copyText(gtx, t.currentURL()) }},
		menuItem{label: "Close", keys: keysFor(cmdCloseTab), line: true, act: on(w.closeTab)},
		menuItem{label: "Close other tabs", off: !slices.ContainsFunc(w.tabs, func(o *Tab) bool { return o != t && !o.pinned }), act: shutAll(func(i, of int) bool { return i != of })},
		menuItem{label: "Close tabs to the right", off: i == len(w.tabs)-1, act: shutAll(func(i, of int) bool { return i > of })},
		reopen,
	)
	w.menu.show(at, 0, items)
	w.menu.still = func() bool { return w.tabOf(t.seat) >= 0 }
}

// moveTabToNewWindow moves tab i into a new window of its own, keeping its
// history and scroll place, without recording it in recentlyClosed.
func (w *Window) moveTabToNewWindow(i int) {
	if i < 0 || i >= len(w.tabs) || len(w.tabs) <= 1 || w.opt.NewWindow == nil {
		return
	}
	t := w.tabs[i]
	if !t.mayGo(false, func() { w.moveTabToNewWindow(w.tabOf(t.seat)) }) {
		return
	}
	k, ok := t.asClosed()
	pinned := t.pinned
	w.removeTab(i, false)
	if ok {
		w.opt.NewWindow(HomeURL, w.incognito(), func(to *Window) {
			to.fill(closedEntry{tabs: []keptTab{k}})
			if pinned && len(to.tabs) > 0 {
				to.pin(0)
			}
		})
		return
	}
	w.opt.NewWindow(HomeURL, w.incognito(), func(to *Window) {
		if pinned && len(to.tabs) > 0 {
			to.pin(0)
		}
	})
}

// duplicate opens the i-th tab once more, right of it, with its history.
func (w *Window) duplicate(i int) {
	if len(w.tabs) >= maxTabs {
		return
	}
	if k, ok := w.tabs[i].asClosed(); ok {
		w.restore(k, i+1)
		return
	}
	w.setCur(i)
	w.openTab(HomeURL, true)
}

// tabOther is what the mouse buttons and drag-to-reorder need of a tab.
type tabOther struct {
	area   image.Rectangle // in the strip
	down   bool            // the middle button
	drag   bool            // primary button held on this tab
	moved  bool            // crossed drag threshold
	pressX float32
}

// otherOnTab is what the mouse does on a tab: the middle button closes it when
// let go, the right one opens its menu, and dragging with the primary button
// reorders it within its pinned or unpinned section.
func (w *Window) otherOnTab(gtx layout.Context, t *Tab) {
	o := &t.other
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: o, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch {
		case e.Kind == pointer.Press && e.Buttons == pointer.ButtonSecondary:
			w.card.close()
			w.tabMenu(t, e.Position.Round())
		case e.Kind == pointer.Press && e.Buttons == pointer.ButtonPrimary:
			o.drag, o.moved, o.pressX = true, false, e.Position.X
		case e.Kind == pointer.Press:
			o.down = e.Buttons == pointer.ButtonTertiary
		case e.Kind == pointer.Drag && o.drag:
			dx := e.Position.X - o.pressX
			if dx < 0 {
				dx = -dx
			}
			if !o.moved && dx >= float32(gtx.Dp(8)) {
				o.moved = true
				w.card.close()
				if i := w.tabOf(t.seat); i >= 0 {
					w.setCur(i)
				}
			}
			if o.moved {
				w.dragTabTo(t, int(e.Position.X))
			}
		case e.Kind == pointer.Release || e.Kind == pointer.Cancel:
			o.drag, o.moved = false, false
			if o.down {
				o.down = false
				if p := e.Position.Round(); e.Kind == pointer.Release && p.In(o.area) {
					w.closeTab(w.tabOf(t.seat))
					return
				}
			}
		}
	}
}

// dragTabTo moves t left or right past a neighbor whose midpoint x has crossed.
func (w *Window) dragTabTo(t *Tab, x int) {
	i := w.tabOf(t.seat)
	if i < 0 {
		return
	}
	pins := w.pinned()
	lo, hi := pins, len(w.tabs)-1
	if t.pinned {
		lo, hi = 0, pins-1
	}
	if i > lo {
		prev := w.tabs[i-1].other.area
		if !prev.Empty() && x < (prev.Min.X+prev.Max.X)/2 {
			w.moveTab(i, -1)
			return
		}
	}
	if i < hi {
		next := w.tabs[i+1].other.area
		if !next.Empty() && x > (next.Min.X+next.Max.X)/2 {
			w.moveTab(i, 1)
		}
	}
}

// layout takes those buttons over the area, and leaves the left one to what is
// below.
func (o *tabOther) layout(gtx layout.Context, area image.Rectangle) {
	o.area = area
	defer clip.Rect(area).Push(gtx.Ops).Pop()
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, o)
}

// stripOther is what the right button does on the empty part of the tab strip.
type stripOther struct {
	area image.Rectangle
}

func (o *stripOther) layout(gtx layout.Context, area image.Rectangle) {
	o.area = area
	if area.Empty() {
		return
	}
	defer clip.Rect(area).Push(gtx.Ops).Pop()
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, o)
}

func (w *Window) stripEvents(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &w.stripOther, Kinds: pointer.Press | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if ok && e.Kind == pointer.Press && e.Buttons == pointer.ButtonSecondary {
			w.card.close()
			w.stripMenu(e.Position.Round())
		}
	}
}

// stripMenu is what the right button opens on the empty space of the tab strip
// (SystemMenuModelBuilder / TabStrip context menu).
func (w *Window) stripMenu(at image.Point) {
	w.menu.show(at, 0, []menuItem{
		{label: "New &tab", icon: "newtab", keys: keysFor(cmdNewTab), off: len(w.tabs) >= maxTabs, act: w.newTab},
		w.reopenItem(),
		{label: "&Bookmark all tabs...", icon: "folder", keys: keysFor(cmdBookmarkAll), line: true, off: w.saved == nil || len(w.bookmarkableTabs()) == 0, act: func(layout.Context) { w.bookmarkAllTabs() }},
	})
	w.menu.still = func() bool { return true }
}

// reopenItem is Ctrl+Shift+T in the menu.
func (w *Window) reopenItem() menuItem {
	e, ok := w.profile.lastClosed(false)
	label := "R&eopen closed tab"
	if e.window {
		label = "R&eopen closed window"
	}
	return menuItem{label: label, keys: keysFor(cmdReopen), off: !ok, act: func(layout.Context) { w.reopen() }}
}

// showOwn shows one of the browser's own pages as ShowSingletonTab does: in the
// tab that has it, in the place of a new tab page, or in a tab of its own.
func (w *Window) showOwn(at string) {
	if w.elsewhere(at) {
		return
	}
	for i, t := range w.tabs {
		if t.currentURL() == at {
			w.setCur(i)
			return
		}
	}
	if isHomeURL(w.tab().currentURL()) {
		w.tab().navigate(at, true)
		return
	}
	w.openTab(at, true)
}

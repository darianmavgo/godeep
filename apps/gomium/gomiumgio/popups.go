package gomiumgio

import (
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// tabOf is the index of the tab that scripts know as seat, or -1.
func (w *Window) tabOf(seat *content.Window) int {
	for i, t := range w.tabs {
		if seat != nil && t.seat == seat {
			return i
		}
	}
	return -1
}

// serveScripts does what scripts have asked of the window: opens tabs for them,
// loads pages in those, shows and closes them.
func (w *Window) serveScripts() {
	for _, a := range w.windows.Take() {
		if a.Do == content.WindowOpen {
			// The tools want their toolbox, which Chromium has around the page for the
			// device toolbar of undocked tools. There is no place for that yet.
			if len(w.tabs) >= maxTabs || strings.HasPrefix(a.URL, "devtools:") {
				if len(w.tabs) < maxTabs && w.opensTrace(a) {
					continue
				}
				a.Window.Closed()
				continue
			}
			t := newTab(w, a.Window)
			if i := w.tabOf(a.Window.Opener()); i >= 0 {
				t.openedBy(w.tabs[i])
				t.joins(w.tabs[i])
			} else { // scripts aren't to know: rel=noopener
				t.openedBy(w.tab())
			}
			w.place(t, true)
			t.follow(a)
			continue
		}
		i := w.tabOf(a.Window)
		if i < 0 {
			continue
		}
		t := w.tabs[i]
		switch a.Do {
		case content.WindowGo:
			t.follow(a)
		case content.WindowDownload:
			t.save(a)
		case content.WindowShow:
			w.setCur(i)
			if w.opt.Raise != nil {
				w.opt.Raise()
			}
		case content.WindowClose:
			if a.Surely || a.Window.Scripted() || len(t.history) <= 1 {
				w.closeTab(i)
			}
		case content.WindowBlocked:
			if len(t.blocked.asks) < blockedMost {
				t.blocked.asks = append(t.blocked.asks, a)
			}
		case content.WindowScripts:
			t.blocked.scripts = true
		}
	}
}

// follow loads what a script wants in the tab.
func (w *Tab) follow(a content.WindowAsk) {
	if w.heldBack(func() { w.follow(a) }) {
		return
	}
	w.byPage, w.from = true, &a.From
	defer func() { w.byPage, w.from = false, nil }()
	blank := w.at < len(w.history) && w.history[w.at] == "about:blank"
	switch {
	case a.Post != nil:
		w.navigateFormPost(*a.Post)
	case a.Replace || blank:
		w.navigateReplace(a.URL)
	default:
		w.navigate(a.URL, true)
	}
}

// onlyDownloaded closes a tab that a script opened for what was a download.
func (w *Tab) onlyDownloaded() {
	if !w.seat.Scripted() || w.web.has() {
		return
	}
	if w.win.tabOf(w.seat.Opener()) >= 0 {
		w.seat.Close()
	}
}

// How often the scripts of a tab run that isn't shown, as in Chromium: less after
// unseenLong, unless it plays something or another window knows of it.
const (
	unseenTick  = time.Second
	unseenLong  = 5 * time.Minute
	unseenTick2 = time.Minute
	unseenFloat = 15 * time.Millisecond // its video is seen
)

// runUnseen runs the scripts of a tab behind the one shown: they may be waiting
// for a pop-up they have opened, or play music.
func (w *Tab) runUnseen(gtx layout.Context) {
	ws := &w.web
	if !ws.has() || !w.takeBack(0) {
		return
	}
	ws.ticked = false
	w.drainPageSignals()
	if ws.page == nil || w.loading && !w.live {
		return
	}
	if w.shownAt.IsZero() { // opened behind another
		w.shownAt = gtx.Now
	}
	linked, every := w.seat.Linked(), unseenTick
	if !linked && gtx.Now.Sub(w.shownAt) > unseenLong && !ws.page.HasMedia() {
		every = unseenTick2
	}
	if w.toolsIn != nil { // the protocol goes on, with other tabs too
		linked = true
	}
	// The Recorder clicks in a window that a page has opened, with that page in front. In
	// Chromium that is a window of its own, which is seen beside it and has its frames.
	beside := w.seat.Popup() || w.win.tab().seat.Popup()
	seen := beside && !w.win.minimized && w.guests != nil && len(w.guests.sessions()) > 0
	if ws.page.Floating() || seen {
		linked, every = true, unseenFloat
	}
	if due := w.unseenAt.Add(every); gtx.Now.Before(due) && (ws.page.Hidden() || seen) && !(linked && (ws.page.Waits() || w.seat.Mail())) {
		gtx.Execute(op.InvalidateCmd{At: due})
		return
	}
	w.unseenAt = gtx.Now
	w.runAway(0, func(p *content.Page, focused *dom.Node) (tickResult, *dom.Node) {
		p.SetHidden(!seen)
		p.Tick()
		return tickResult{dirty: p.ConsumeDOMChanged()}, focused
	}, nil)
	if linked { // what came of it can't wait for the next time
		ws.away.miss()
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(every)})
}

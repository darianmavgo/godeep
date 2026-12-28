package gomiumgio

import (
	"slices"

	"gioui.org/layout"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/devtools"
)

// guests is a tab as the developer tools of other tabs have it: the Recorder follows a page
// into the windows that it opens. It lives as long as the tab, once something has asked
// for it, and has no frontend.
type guests struct{ *toolsView }

// Beside is devtools.Tabs's.
func (t *toolsView) Beside(id string, then func(devtools.Target)) {
	t.tell(func(layout.Context) {
		for _, w := range t.of.win.tabs {
			if w.seat.ID() != id {
				continue
			}
			if w.guests == nil {
				w.guests = &toolsView{of: w, seen: w.web.shown()}
				w.guestsNow.Store(w.guests)
			}
			then(guests{w.guests})
			w.poke()
			return
		}
		then(nil)
	})
}

// Joined and Left are devtools.Visited's.
func (g guests) Joined(s *devtools.Session) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.visits = append(g.visits, s)
}

func (g guests) Left(s *devtools.Session) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.visits = slices.DeleteFunc(slices.Clone(g.visits), func(o *devtools.Session) bool { return o == s })
}

// sessions are those that follow the page of the tab: that of its own tools, or of others.
func (t *toolsView) sessions() []*devtools.Session {
	if t.front != nil {
		return []*devtools.Session{t.front.Session}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.visits)
}

// toolsBegin has the tools go over to p, which is loading, before its first script runs, so
// that breakpoints hold there and nothing of it is missed. It is content.Options.Begins.
func (w *Tab) toolsBegin(p *content.Page) func(bool) {
	var ends []func(bool)
	for _, t := range []*toolsView{w.inspects.Load(), w.guestsNow.Load()} {
		if t == nil {
			continue
		}
		if end := t.begins(p); end != nil {
			ends = append(ends, end)
		}
	}
	if ends == nil {
		return nil
	}
	return func(live bool) {
		for _, end := range ends {
			end(live)
		}
	}
}

// toolsLose has the tools go back to the page shown from p, whose load has ended but which the
// window won't show.
func (w *Tab) toolsLose(p *content.Page) {
	for _, t := range []*toolsView{w.inspects.Load(), w.guestsNow.Load()} {
		if t == nil {
			continue
		}
		t.stays(p)
		t.mu.Lock()
		lost := t.with == p
		if lost {
			t.with = nil
		}
		t.mu.Unlock()
		if lost {
			for _, s := range t.sessions() {
				s.Shows()
			}
			w.poke()
		}
	}
}

// serveGuests is serveTools for the tools of other tabs.
func (w *Tab) serveGuests(gtx layout.Context) {
	t := w.guests
	if t == nil {
		return
	}
	for _, fn := range t.takeTold() {
		fn(gtx)
	}
	t.serve()
}

func (t *toolsView) takeTold() []func(layout.Context) {
	t.mu.Lock()
	defer t.mu.Unlock()
	l := t.told
	t.told = nil
	return l
}

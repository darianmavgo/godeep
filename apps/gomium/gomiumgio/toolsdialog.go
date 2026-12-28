package gomiumgio

import (
	"gioui.org/layout"

	"github.com/darianmavgo/gomium/web/devtools"
)

// The message boxes of a tab for clients of the developer tools: devtools.Asker.

func (w *Tab) listeners() (l []*devtools.Session) {
	for _, t := range []*toolsView{w.inspects.Load(), w.guestsNow.Load()} {
		if t != nil {
			l = append(l, t.sessions()...)
		}
	}
	return l
}

// asks tells the clients of a message box, and reports whether one has heard of it.
func (w *Tab) asks(kind, message, text string) (heard bool) {
	a := devtools.Asked{Kind: kind, URL: w.seat.Info().URL, Frame: w.seat.ID(), Message: message, Text: text, Seen: !w.opt.Unseen}
	for _, s := range w.listeners() {
		heard = s.Asks(a) || heard
	}
	return heard
}

func (w *Tab) replied(ok bool, text string) {
	for _, s := range w.listeners() {
		s.Replied(w.seat.ID(), ok, text)
	}
}

// Reply is devtools.Asker's.
func (t *toolsView) Reply(ok bool, text string) bool {
	w := t.of
	w.dialogs.mu.Lock()
	cur, other := w.dialogs.cur, w.dialogs.leaves
	if cur != nil {
		cur.release(ok, text)
		w.dialogs.cur = nil
	}
	w.dialogs.leaves = false
	w.dialogs.mu.Unlock()
	if cur == nil && other {
		t.tell(func(layout.Context) {
			if d := w.departs; d != nil && d.asks {
				w.leaves(d, ok)
			}
		})
	}
	w.poke()
	return cur != nil || other
}

// Unheard is devtools.Asker's.
func (t *toolsView) Unheard() {
	if !t.of.opt.Unseen {
		return // the person answers
	}
	for _, s := range t.of.listeners() {
		if s.Hears() {
			return
		}
	}
	t.Reply(false, "")
}

// leaves is what comes of the question whether to leave the page.
func (w *Tab) leaves(d *departure, leave bool) {
	w.dialogs.mu.Lock()
	w.dialogs.leaves = false
	w.dialogs.mu.Unlock()
	w.replied(leave, "")
	if leave {
		w.takeStep(d)
		return
	}
	if d.closes {
		w.win.profile.in.stay()
	}
	w.departs = nil
	for _, o := range w.win.tabs {
		o.parted = false
	}
	w.typed = false
	w.setAddress(w.address)
	w.poke()
}

// blankComes reports whether the tab, which has no page yet, is about to have an empty one. What
// clients ask waits for that: in Chromium a new tab has it from the start.
func (w *Tab) blankComes() bool {
	return !w.web.has() && (w.blank.Load() || w.owes && !w.seat.Held())
}

package gomiumgio

import (
	"slices"

	"gioui.org/layout"

	"github.com/darianmavgo/gomium/web/devtools"
)

// toolsSteps are the numbers that the developer tools know the entries of a tab's
// history by, for as long as they are open.
type toolsSteps []string

func (l *toolsSteps) of(s step) int {
	i := slices.Index(*l, s.nav.ID)
	if i < 0 {
		i = len(*l)
		*l = append(*l, s.nav.ID)
	}
	return i + 1
}

// History, Traverse and Forget are devtools.Historian's.
func (t *toolsView) History(done func(at int, entries []devtools.HistoryEntry)) {
	t.tell(func(layout.Context) {
		w := t.of
		l := make([]devtools.HistoryEntry, len(w.history))
		for i, at := range w.history {
			e := devtools.HistoryEntry{ID: t.steps.of(w.steps[i]), URL: at, Title: w.steps[i].title, Transition: "link"}
			if i == w.at {
				e.Title = w.title()
			}
			if from := w.froms[i]; from.Origin == "" {
				e.Typed, e.Transition = at, "typed"
				if isHomeURL(at) || i == 0 {
					e.Transition = "auto_toplevel"
				}
			}
			l[i] = e
		}
		done(w.at, l)
	})
}

func (t *toolsView) Forget(done func(ok bool)) {
	t.tell(func(layout.Context) {
		t.mu.Lock()
		comes := t.with != nil // the page that the tools know of is still to be shown
		t.mu.Unlock()
		if comes || t.of.web.away != nil { // the one shown is told too
			t.Forget(done)
			return
		}
		done(t.of.forgetOthers())
	})
}

func (t *toolsView) Traverse(id int, done func(found bool)) {
	t.tell(func(layout.Context) {
		w := t.of
		for i := range w.history {
			if t.steps.of(w.steps[i]) != id {
				continue
			}
			if i == w.at {
				w.reload()
			} else {
				w.traverse(i)
			}
			done(true)
			return
		}
		done(false)
	})
}

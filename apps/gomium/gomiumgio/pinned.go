package gomiumgio

import "gioui.org/layout"

// Pinned tabs stand at the left, as small as their icon, and have no button to
// close them (TabStripModel::SetTabPinned). They are not kept for the next start.

// pinned is how many there are.
func (w *Window) pinned() int {
	n := 0
	for _, t := range w.tabs {
		if !t.pinned {
			break
		}
		n++
	}
	return n
}

// pin pins the i-th tab, which goes to the end of the pinned ones, or unpins it.
func (w *Window) pin(i int) {
	if i < 0 {
		return
	}
	t, cur := w.tabs[i], w.tab()
	to := w.pinned()
	if t.pinned {
		to--
	}
	t.pinned = !t.pinned
	rest := append(append([]*Tab{}, w.tabs[:i]...), w.tabs[i+1:]...)
	w.tabs = append(append(append([]*Tab{}, rest[:to]...), t), rest[to:]...)
	w.cur, w.opened = w.tabOf(cur.seat), 0
}

func (w *Window) pinItem(t *Tab) menuItem {
	label, icon := "Pin", "keep"
	if t.pinned {
		label, icon = "Unpin", "kept"
	}
	return menuItem{label: label, icon: icon, act: func(layout.Context) { w.pin(w.tabOf(t.seat)) }}
}

package layout

import (
	"godeep/pkg/web/dom"
)

// Most pages are blocks one below the other, and when a script adds some at the end all
// before them are what they were, where they were. The next layout takes their boxes from
// the last one as they are. It isn't a copy, as for the items of a flex box (see kept):
// each is used once, and by then the last layout is of no use.

// stay notes the blocks in b, which is laid out in the end, that the next layout may use.
func (m *memory) stay(b *Box) {
	if m == nil || !keepsLayouts || m.tied {
		return
	}
	m.stayIn(b)
}

// stayIn is stay. It reports whether b goes by nothing but how it was laid out: not by
// how something is scrolled, or by the columns it is cut into.
func (m *memory) stayIn(b *Box) bool {
	if b == nil {
		return true
	}
	ok := b.shut.of == nil && !b.held && !b.Pinned && !b.scrollport()
	if st := b.Style; st != nil {
		ok = ok && st.Position != "sticky" && st.Position != "fixed" && !inColumns(st)
	}
	for i := range b.Lines {
		for j := range b.Lines[i].Runs {
			if !m.stayIn(b.Lines[i].Runs[j].Box) {
				ok = false
			}
		}
	}
	for _, c := range b.Children {
		if !m.stayIn(c) {
			ok = false
		}
	}
	if b.Anon || b.Node == nil {
		return ok
	}
	if c := b.from; ok && c != nil && c.inFlow && !c.item && !c.mixed && m.stayed[b.Node] == nil {
		m.stayed[b.Node] = b
	} else {
		delete(m.stayed, b.Node)
	}
	return ok
}

// stayedBox is the box that n has from the last layout, if c asks for the same at the same
// place. n and all that is in it are what they were, or it would have been dropped.
func (e *engine) stayedBox(n *dom.Node, c *call) *Box {
	b := e.memory.stayed[n]
	if b == nil {
		return nil
	}
	delete(e.memory.stayed, n) // what is around it may move it now
	if !c.inFlow || c.item || c.mixed || e.tied || e.subs != nil || e.inside != nil {
		return nil
	}
	o := b.from
	if o.x != c.x || o.y != c.y || o.cbW != c.cbW || o.fill != c.fill || o.as != c.as || o.definite != c.definite || o.inner != c.inner ||
		o.cbH != c.cbH && (e.old || byRoomHeight(c.as)) || o.at != [4]float64{b.X, b.Y, b.W, b.H} || o.margin != b.Margin || o.gave != b.outcome() {
		return nil
	}
	e.fill, e.inFlow, e.item = nil, nil, nil
	return b
}

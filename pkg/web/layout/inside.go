package layout

import (
	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// Around calls each for the elements that target is in as CSS has it, from the
// inside out: what holds a box that is out of the flow is the first element
// that such boxes are placed in, and the ones between are left out. It ends
// when each returns false.
func Around(target *dom.Node, styles map[*dom.Node]*css.Style, each func(n *dom.Node, st *css.Style, skipped bool) bool) {
	at := ""
	if st := styles[target]; st != nil {
		at = st.Position
	}
	for n := target.Up(); n != nil; n = n.Up() {
		st := styles[n]
		if n.Type != dom.TypeElement || st == nil || st.Display == "contents" {
			continue
		}
		skipped := at == "fixed" && !holdsFixed(st) || at == "absolute" && !holdsAbsolute(st)
		if !each(n, st, skipped) {
			return
		}
		if !skipped {
			at = st.Position
		}
	}
}

// Scrolls reports whether what is in b can be scrolled, if only by scripts.
func (b *Box) Scrolls() bool { return b.scrollport() }

package layout

import "godeep/pkg/web/dom"

// withBackdrops puts before those of kids that are in the top layer what
// stands between them and the rest of the page.
func (e *engine) withBackdrops(kids []*dom.Node) []*dom.Node {
	for i, c := range kids {
		if c.Top == 0 {
			continue
		}
		out := append([]*dom.Node(nil), kids[:i]...)
		for _, c := range kids[i:] {
			if st := e.styles[c]; c.Top != 0 && st != nil && st.Behind != nil && st.Display != "none" && st.Behind.Display != "none" {
				b := e.pseudoNode(c, "::backdrop", st.Behind, &e.pseudoBehind)
				b.Top = c.Top - 1
				out = append(out, b)
			}
			out = append(out, c)
		}
		return out
	}
	return kids
}

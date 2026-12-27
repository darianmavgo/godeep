package layout

import (
	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// Lit is a part of the text of an element that a ::highlight() with Style is for.
type Lit struct {
	From, To TextPlace
	All      bool // whatever it shows: a picture
	Style    *css.Style
}

// Light is what a ::highlight() covers of a run.
type Light struct {
	From, To int // bytes of the run's text
	Style    *css.Style
	Lines    Decor // along it, if Lines.Lines isn't 0
}

// Light gives the runs and pictures of b their highlights, by element, from the lowest
// up, and takes those they had.
func (b *Box) Light(lit map[*dom.Node][]Lit) {
	at := map[*dom.Node]TextPlace{}
	pictured := func(n *dom.Node) (l []*css.Style) {
		for _, of := range lit[n] {
			if of.All {
				l = append(l, of.Style)
			}
		}
		return l
	}
	var walk func(*Box)
	walk = func(b *Box) {
		if b == nil {
			return
		}
		b.Lit = pictured(b.Node)
		for i := range b.Lines {
			for _, r := range inOrder(&b.Lines[i]) {
				r.Lights, r.Lit = nil, nil
				if r.Box != nil {
					walk(r.Box)
					continue
				}
				of := lit[r.Node]
				if len(of) == 0 {
					continue
				}
				if r.picture() {
					r.Lit = pictured(r.Node)
				}
				if r.Face == nil || r.Text == "" {
					continue
				}
				from := at[r.Node]
				end := from
				for _, c := range r.Text {
					end = end.after(c)
				}
				at[r.Node] = end
				for _, l := range of {
					if l.All || !from.before(l.To) || !l.From.before(end) {
						continue
					}
					if a, z, _ := (Selected{From: l.From, To: l.To}).within(r.Text, from); a < z {
						in := Light{From: a, To: z, Style: l.Style}
						if l.Style.Decoration.Lines != 0 {
							in.Lines = decorOf(l.Style, r.Face, r.rise)
						}
						r.Lights = append(r.Lights, in)
					}
				}
			}
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(b)
}

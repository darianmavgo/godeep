package content

import (
	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
)

// lights are the ranges in CSS.highlights, which ::highlight() styles.
type lights struct {
	stale bool // they or the boxes have changed
	shown bool // some boxes have them
	any   bool // there are any
}

// LightsChanged is told by the scripts that CSS.highlights isn't as it was when it was
// last read.
func (p *Page) LightsChanged() { p.lights.stale, p.frameDirty = true, true }

// light puts the highlights into the boxes.
func (p *Page) light() {
	p.lights.stale = false
	if p.lastBox == nil || p.Runtime == nil {
		return
	}
	lit := map[*dom.Node][]layout.Lit{}
	got, _ := p.Runtime.Call("__lights") // from the lowest up: the name, and the ends of its ranges
	all, _ := got.([]any)
	p.lights.any = len(all) > 0
	places := placer{p: p}
	for _, one := range all {
		l, _ := one.([]any)
		if len(l) == 0 {
			continue
		}
		name, _ := l[0].(string)
		for l = l[1:]; len(l) >= 4; l = l[4:] {
			from, to := point{p.JSDOM.Node(toIntAny(l[0])), toIntAny(l[1])}, point{p.JSDOM.Node(toIntAny(l[2])), toIntAny(l[3])}
			if from.n == nil || to.n == nil {
				continue
			}
			p.lightRange(lit, name, from, to, &places)
		}
	}
	if len(lit) == 0 && !p.lights.shown {
		return
	}
	p.lights.shown = len(lit) > 0
	p.lastBox.Light(lit)
}

func (p *Page) lightRange(lit map[*dom.Node][]layout.Lit, name string, from, to point, places *placer) {
	style := func(n *dom.Node) *css.Style {
		if st := p.Styles[n]; st != nil {
			return st.LitBy(name)
		}
		return nil
	}
	p.between(from, to, visitor{
		enter: func(n *dom.Node) {
			switch n.Tag {
			case "img", "video", "canvas", "svg":
				if st := style(n); st != nil {
					lit[n] = append(lit[n], layout.Lit{All: true, Style: st})
				}
			}
		},
		text: func(n *dom.Node, a, b int) {
			up := n.Parent
			if up == nil || a == b {
				return
			}
			if st := style(up); st != nil {
				lit[up] = append(lit[up], layout.Lit{From: places.of(n, a), To: places.of(n, b), Style: st})
			}
		},
	})
}

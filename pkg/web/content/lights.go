package content

import (
	"unicode/utf16"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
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
	if p.lastBox == nil {
		return
	}
	lit := map[*dom.Node][]layout.Lit{}
	var got any
	if p.Runtime != nil {
		got, _ = p.Runtime.Call("__lights") // from the lowest up: the name, and the ends of its ranges
	}
	all, _ := got.([]any)
	p.lights.any = len(all)+len(p.misspelled) > 0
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
			p.lightRange(lit, func(st *css.Style) *css.Style { return st.LitBy(name) }, from, to, &places)
		}
	}
	var fields []*Misspelled
	for _, m := range p.misspelled {
		if fieldOfText(m.from.n) {
			fields = append(fields, m)
		} else if m.from.n.Document() == p.Doc && m.to.n.Document() == p.Doc {
			p.lightRange(lit, func(st *css.Style) *css.Style { return st.Misspelled(m.kind) }, m.from, m.to, &places)
		}
	}
	if len(lit)+len(fields) == 0 && !p.lights.shown {
		return
	}
	p.lights.shown = len(lit)+len(fields) > 0
	p.lastBox.Light(lit)
	for _, m := range fields {
		if st, t := p.Styles[m.from.n], p.linesOf(m.from.n); st != nil && t != nil {
			v := utf16.Encode([]rune(showing(m.from.n)))
			at := func(unit int) int { return len(utf16.Decode(v[:min(unit, len(v))])) }
			t.Light(at(m.from.off), at(m.to.off), st.Misspelled(m.kind))
		}
	}
}

func (p *Page) lightRange(lit map[*dom.Node][]layout.Lit, by func(*css.Style) *css.Style, from, to point, places *placer) {
	style := func(n *dom.Node) *css.Style {
		if st := p.Styles[n]; st != nil {
			return by(st)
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

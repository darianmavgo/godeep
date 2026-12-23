package layout

import (
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// ruby puts each text of the ruby element n that has a reading, an rt after
// it, in a box with the reading above it.
func (e *engine) ruby(n *dom.Node, kids []*dom.Node) []*dom.Node {
	st := e.style(n)
	if st.Display != "inline" {
		return kids
	}
	if out, ok := e.pseudoRuby[n]; ok {
		return out
	}
	var out, base []*dom.Node
	for _, c := range kids {
		if c.Type != dom.TypeElement || c.Tag != "rt" {
			base = append(base, c)
			continue
		}
		if e.style(c).Display != "block" {
			continue
		}
		for len(base) > 0 && base[0].Type == dom.TypeText && strings.TrimSpace(base[0].Text) == "" {
			base = base[1:]
		}
		col := &dom.Node{Type: dom.TypeElement, Tag: "::ruby", Parent: n}
		under := &dom.Node{Type: dom.TypeElement, Tag: "::base", Parent: col, Children: base}
		col.Children = []*dom.Node{c, under}
		cst := css.Anonymous(st, "inline-block")
		ust := css.Anonymous(cst, "block")
		ust.TextAlign = "center"
		// The reading is in the room that the line has above its letters.
		face := e.styleFace(st)
		if h, _, _ := e.strut(st); h > face.Ascent+face.Descent {
			cst.Margin[0] = css.Length{Unit: css.UnitPx, Value: -(h - face.Ascent - face.Descent) / 2}
		}
		if e.pseudoStyles == nil {
			e.pseudoStyles = map[*dom.Node]*css.Style{}
		}
		e.pseudoStyles[col], e.pseudoStyles[under] = cst, ust
		out, base = append(out, col), nil
	}
	out = append(out, base...)
	if e.pseudoRuby == nil {
		e.pseudoRuby = map[*dom.Node][]*dom.Node{}
	}
	e.pseudoRuby[n] = out
	return out
}

package layout

import (
	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// BrokenIcon is the size of the picture that stands for one that failed.
const BrokenIcon = 16

// showsAlt reports whether the img n is laid out as its text: its picture
// failed, and it has a text or no size.
func (e *engine) showsAlt(n *dom.Node) bool {
	if n.Tag != "img" || n.State&dom.Broken == 0 {
		return false
	}
	st := e.style(n)
	return n.Get("alt") != "" || st.Width.Unit == css.UnitAuto || st.Height.Unit == css.UnitAuto
}

// altText is what is in such an img: an icon with the text beside it. One
// with an empty text has an empty box.
func (e *engine) altText(n *dom.Node) []*dom.Node {
	alt := n.Get("alt")
	if in := e.pseudoAlt[n]; in != nil {
		return []*dom.Node{in}
	}
	if e.pseudoAlt == nil {
		e.pseudoAlt = map[*dom.Node]*dom.Node{}
	}
	if e.pseudoStyles == nil {
		e.pseudoStyles = map[*dom.Node]*css.Style{}
	}
	in := &dom.Node{Type: dom.TypeElement, Tag: "::alt", Parent: n}
	icon := &dom.Node{Type: dom.TypeElement, Tag: "::broken", Parent: in}
	if alt != "" || !n.HasAttr("alt") {
		in.Children = []*dom.Node{icon}
	}
	if alt != "" {
		in.Children = append(in.Children, &dom.Node{Type: dom.TypeText, Text: alt, Parent: in})
	}
	st := css.Anonymous(e.style(n), "inline-block")
	ist := css.Anonymous(st, "block")
	ist.Float = "left"
	ist.Width = css.Length{Unit: css.UnitPx, Value: BrokenIcon}
	ist.Height = ist.Width
	e.pseudoAlt[n], e.pseudoStyles[in], e.pseudoStyles[icon] = in, st, ist
	return []*dom.Node{in}
}

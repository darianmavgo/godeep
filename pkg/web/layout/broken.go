package layout

import (
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// BrokenIcon is the size of the picture that stands for one that failed.
const BrokenIcon = 16

// altOf is the text for n's picture. A button always has one.
func altOf(n *dom.Node) string {
	if n.Tag != "input" {
		return n.Get("alt")
	}
	for _, a := range [...]string{"alt", "title", "value"} {
		if n.HasAttr(a) {
			return n.Get(a)
		}
	}
	return "Submit"
}

// noPicture reports whether n has none to wait for.
func noPicture(n *dom.Node) bool {
	return n.State&dom.Broken != 0 || n.Tag == "input" && strings.TrimSpace(n.Get("src")) == ""
}

// showsAlt reports whether the img n is laid out as its text: its picture
// failed, and it has a text or no size.
func (e *engine) showsAlt(n *dom.Node) bool {
	if !n.IsPicture() || !noPicture(n) || e.contentPic(n) != nil {
		return false
	}
	st := e.style(n)
	if n.HasAttr("alt") && n.Get("alt") == "" && st.Width.Unit == css.UnitAuto && st.Height.Unit == css.UnitAuto {
		return false // there is nothing to see of it
	}
	return altOf(n) != "" || st.Width.Unit == css.UnitAuto || st.Height.Unit == css.UnitAuto
}

// altText is what is in such an img: an icon with the text beside it. One
// with an empty text has an empty box.
func (e *engine) altText(n *dom.Node) []*dom.Node {
	alt := altOf(n)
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
	if of := e.style(n); e.standsAlone(n, of) && of.Height.Unit != css.UnitAuto { // it cuts off what doesn't fit
		st.Overflow, st.Height = "hidden", css.Length{Unit: css.UnitPercent, Value: 100}
		if of.Width.Unit != css.UnitAuto {
			st.Width = st.Height
		}
	}
	ist := css.Anonymous(st, "block")
	ist.Float = "left"
	ist.Width = css.Length{Unit: css.UnitPx, Value: BrokenIcon}
	ist.Height = ist.Width
	e.pseudoAlt[n], e.pseudoStyles[in], e.pseudoStyles[icon] = in, st, ist
	return []*dom.Node{in}
}

// standsAlone reports whether n is no part of a line.
func (e *engine) standsAlone(n *dom.Node, st *css.Style) bool {
	if !strings.HasPrefix(st.Display, "inline") || floats(st) || outOfFlow(st) {
		return true
	}
	if n.Parent == nil {
		return false
	}
	up := e.style(n.Parent).Display
	return strings.HasSuffix(up, "flex") || strings.HasSuffix(up, "grid")
}

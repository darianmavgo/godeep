package content

import (
	"math"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// cursorOf is the cursor over (docX, docY), where n is: a keyword of CSS that
// isn't auto.
func (p *Page) cursorOf(n *dom.Node, docX, docY float64) string {
	if s := p.press.sized; s != nil {
		return resizeCursor(p.Styles[s])
	}
	if s := p.cornerAt(n, docX, docY); s != nil {
		return resizeCursor(p.Styles[s])
	}
	at := n
	if at != nil && at.Type != dom.TypeElement {
		at = at.Up()
	}
	if st := p.Styles[at]; st != nil && st.Cursor != "" { // pictures aren't shown, but the word after them is
		return st.Cursor
	}
	if at != nil && EditHost(at) != nil || p.Selecting() || p.overText(n, docX, docY) {
		return "text"
	}
	return "default"
}

// resizeCorner is how wide and high the corner is that a box is resized by.
const resizeCorner = 15

// cornerAt is the element that a press at (docX, docY), over n, resizes.
func (p *Page) cornerAt(n *dom.Node, docX, docY float64) *dom.Node {
	for ; n != nil; n = n.Up() {
		if !layout.Resizable(p.Styles[n]) {
			continue
		}
		x, y, w, h, ok := p.Rect(n)
		b := p.boxIndex().Box(n)
		if !ok || b == nil {
			continue
		}
		right, bottom := x+p.scrollX+w-b.BorderW[1], y+p.scrollY+h-b.BorderW[2]
		if docX < right && docX >= right-resizeCorner && docY < bottom && docY >= bottom-resizeCorner {
			return n
		}
	}
	return nil
}

func resizeCursor(st *css.Style) string {
	switch across, down := layout.ResizeWays(st); {
	case !down:
		return "ew-resize"
	case !across:
		return "ns-resize"
	}
	return "se-resize"
}

// grabCorner has the corner of n follow the mouse from (docX, docY) on.
func (p *Page) grabCorner(n *dom.Node, docX, docY float64) {
	b := p.boxIndex().Box(n)
	if b == nil {
		return
	}
	p.press.sized = n
	p.press.size = [2]float64{b.W - docX, b.H - docY}
}

// dragCorner gives the element whose corner is held its new size, in its style
// attribute as Chromium does.
func (p *Page) dragCorner(docX, docY float64) {
	n := p.press.sized
	if n == nil {
		return
	}
	b, st := p.boxIndex().Box(n), p.Styles[n]
	if b == nil || st == nil {
		return
	}
	w, h := max(resizeCorner, docX+p.press.size[0]), max(resizeCorner, docY+p.press.size[1])
	sameW, sameH := math.Abs(w-b.W) < 0.5, math.Abs(h-b.H) < 0.5
	if st.BoxSizing != "border-box" {
		w -= b.BorderW[1] + b.BorderW[3] + b.Pad[1] + b.Pad[3]
		h -= b.BorderW[0] + b.BorderW[2] + b.Pad[0] + b.Pad[2]
	}
	across, down := layout.ResizeWays(st)
	style := n.Get("style")
	if across && !sameW {
		style = withDecl(style, "width", strconv.Itoa(max(0, int(math.Round(w))))+"px")
	}
	if down && !sameH {
		style = withDecl(style, "height", strconv.Itoa(max(0, int(math.Round(h))))+"px")
	}
	if style != n.Get("style") {
		p.AttrGiven(n, "style", style, true)
		n.SetAttr("style", style)
		p.Changed()
	}
}

// withDecl is a style attribute with another value for a property.
func withDecl(style, prop, val string) string {
	var out []string
	done := false
	for _, d := range css.SplitDecls(style) {
		d = strings.TrimSpace(d)
		name, _, _ := strings.Cut(d, ":")
		if strings.EqualFold(strings.TrimSpace(name), prop) {
			if done {
				continue
			}
			d, done = prop+": "+val, true
		}
		if d != "" {
			out = append(out, d)
		}
	}
	if !done {
		out = append(out, prop+": "+val)
	}
	return strings.Join(out, "; ") + ";"
}

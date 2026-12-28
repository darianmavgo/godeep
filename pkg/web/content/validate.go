package content

import (
	_ "embed"
	"html"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/forms"
	"github.com/darianmavgo/gomium/web/layout"
)

// bubble is the message under a field that isn't as its page asks.
type bubble struct {
	at     *dom.Node
	page   *Page // the message, laid out as a page of its own
	until  time.Time
	inside *dom.Node // the element of that page that is the bubble
	upward bool
}

//go:embed bubble.css
var bubbleCSS string

const bubbleIcon = `<svg xmlns="http://www.w3.org/2000/svg" width="23" height="23" viewBox="0 0 47 47" id="icon"><rect width="47" height="47" rx="4" ry="4" fill="#ed5d00"/><rect x="20" y="9" width="7" height="18" fill="#fff"/><circle cx="23.5" cy="33" r="4" fill="#fff"/></svg>`

// showBubble tells the person text about n, with the line sub below.
func (p *Page) showBubble(n *dom.Node, text, sub string) {
	p.closeBubble()
	if text == "" || n == nil {
		return
	}
	dark := p.styler != nil && p.Styles[n] != nil && p.Styles[n].UsedDarkScheme
	src := "<!doctype html><style>" + bubbleCSS + "</style><body class=" + map[bool]string{true: "dark", false: "light"}[dark] + "><div id=container><div id=outer-arrow></div><div id=inner-arrow></div><main id=bubble-body>" +
		bubbleIcon + "<div dir=auto id=main-message>" + html.EscapeString(text) + "</div><div dir=auto id=sub-message>" + html.EscapeString(sub) + "</div></main></div>"
	page, err := LoadHTMLWithOptions(p.ctxOrBG(), "about:blank", src, Options{ViewportWidth: p.viewportW, ViewportHeight: p.viewportH, NoJS: true})
	if err != nil {
		return
	}
	long := max(5*time.Second, time.Duration(utf8.RuneCountInString(text)+utf8.RuneCountInString(sub))*50*time.Millisecond)
	p.bubble = &bubble{at: n, page: page, until: time.Now().Add(long), inside: page.Doc.ByID("container")}
	p.boxDirty, p.frameDirty = true, true
}

func (p *Page) closeBubble() {
	if p.bubble == nil {
		return
	}
	_ = p.bubble.page.Close()
	p.bubble = nil
	p.boxDirty, p.frameDirty = true, true
}

// bubbleTime closes a bubble that has been there for long enough, and tells
// how long it has left otherwise.
func (p *Page) bubbleTime() (left time.Duration) {
	if p.bubble == nil {
		return 0
	}
	if left = time.Until(p.bubble.until); left <= 0 {
		p.closeBubble()
		return 0
	}
	return left
}

// placeBubble puts the bubble in the layout that was just made: under the
// middle of its field, or over it if there is no room below.
func (p *Page) placeBubble() {
	b := p.bubble
	if b == nil {
		return
	}
	ix := layout.NewIndex(p.lastBox)
	x, y, w, h, ok := ix.NodeRect(b.at)
	if !ok {
		return
	}
	y += ix.ShownAt(b.at, p.view())
	vw, vh := p.viewportW, p.viewportH
	b.page.SetViewport(vw, vh)
	lay := func(left, top, arrow float64, class string) *layout.Box {
		num := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
		b.inside.SetAttr("class", class)
		b.inside.SetAttr("style", "left:"+num(left)+"px;top:"+num(top)+"px")
		for _, id := range []string{"outer-arrow", "inner-arrow"} {
			b.page.Doc.ByID(id).SetAttr("style", "left:"+num(arrow)+"px")
		}
		b.page.RefreshStyles()
		b.page.boxDirty = true
		return layout.NewIndex(b.page.LayoutBox(vw, nil)).Box(b.inside)
	}
	box := lay(0, 0, 10, "")
	if box == nil {
		return
	}
	bw, bh := box.W, box.H
	class, top := "", y+h
	if p.scrollY+vh-top < bh {
		class, top = "bottom-arrow", y-bh
	}
	left := max(0, min(x+w/2-bw/2, vw-bw))
	arrow := 18.0
	if from := min(x+8, x+w/2); left+arrow < from {
		arrow = min(from-left, bw-18)
	}
	if box = lay(left, top, arrow-8, class); box == nil {
		return
	}
	layout.PutOver(p.lastBox, box)
}

// commitField tells scripts of a change of the text in n once the person is
// done with it.
func (p *Page) commitField(n *dom.Node) {
	p.endComposing()
	if n == nil || p.entered.n != n {
		return
	}
	was, same := p.entered.text, p.entered.same
	p.entered.n, p.entered.same = nil, false
	n.State |= dom.Touched
	n.MarkStyle(dom.StyleAttr)
	if !same && nodeValue(n) != was {
		p.dispatchSimpleEvent(n, "change", true)
	}
}

// refuse reports whether form isn't sent because of what is in it. It tells
// the person about the first field that is wrong.
func (p *Page) refuse(form, submitter *dom.Node, res *ClickResult) bool {
	if form.HasAttr("novalidate") || submitter != nil && submitter.HasAttr("formnovalidate") {
		return false
	}
	l := forms.Controls(form)
	p.touch(l)
	if p.Runtime != nil && p.JSDOM != nil {
		v, err := p.Runtime.Call("__validate", p.JSDOM.ID(form))
		if err != nil || v == true {
			return false
		}
		if at := p.FocusedByScript(); at != nil {
			res.Focus = at
		}
		return true
	}
	for _, n := range l {
		if f := forms.Flaws(n); f != 0 {
			text, sub := forms.Message(n, f)
			p.dispatchFocus(res.Focus, n)
			res.Focus = n
			p.showBubble(n, text, sub)
			return true
		}
	}
	return false
}

// touch notes that the person has been told, or is about to be, if these
// fields are wrong.
func (p *Page) touch(l []*dom.Node) {
	for _, n := range l {
		if n.State&dom.Touched == 0 {
			n.State |= dom.Touched
			n.MarkStyle(dom.StyleAttr)
			p.stylesDirty = true
		}
	}
}

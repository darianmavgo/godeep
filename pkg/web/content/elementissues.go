package content

import (
	"math"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// LazyPicture reports whether n is a picture that is shown and loads late.
func (p *Page) LazyPicture(n *dom.Node) bool {
	return n.Tag == "img" && n.NS == "" && isLazy(n) && p.Styles[n] != nil && p.Renders(n)
}

// PictureAddress is the address of the picture that n shows, as the page has it.
func (p *Page) PictureAddress(n *dom.Node) string { return p.imageSrc(n) }

// WithoutSize reports whether the size of n, a LazyPicture, isn't known before its
// picture has come, or is nothing (blink's HTMLImageElement::DidFinishLifecycleUpdate).
func (p *Page) WithoutSize(n *dom.Node) bool {
	st := p.Styles[n]
	fixed := func(l css.Length) bool { return l.Unit != css.UnitAuto && !l.ByContent() }
	w, h := fixed(st.Width), fixed(st.Height)
	if !(w && h || st.AspectRatio > 0 && (w || h)) {
		return true
	}
	q, ok := p.QuadsOf(n)
	in := q.Content
	return ok && (math.Hypot(in[2]-in[0], in[3]-in[1]) < 0.5 || math.Hypot(in[6]-in[0], in[7]-in[1]) < 0.5)
}

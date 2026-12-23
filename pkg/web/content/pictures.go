package content

import (
	"image"
	"weak"

	"godeep/pkg/web/dom"
)

// Page.Replaced holds the pictures of the elements in the document. An
// element outside it, one a script removed or hasn't inserted yet, keeps its
// picture in Page.parked, for as long as something else keeps the element:
// a canvas can be drawn to and read there, and a thumbnail put back into the
// page shows at once.

// picture is n's picture, wherever n is.
func (p *Page) picture(n *dom.Node) image.Image {
	if n == nil {
		return nil
	}
	if img, ok := p.Replaced[n]; ok {
		return img
	}
	if len(p.parked) == 0 {
		return nil
	}
	return p.parked[weak.Make(n)]
}

// dropPicture forgets n's picture.
func (p *Page) dropPicture(n *dom.Node) {
	delete(p.Replaced, n)
	delete(p.parked, weak.Make(n))
}

// sortPictures moves each picture to where its element is now, and lets go of
// those whose element is gone. It runs before a layout.
func (p *Page) sortPictures() {
	for w, img := range p.parked {
		n := w.Value()
		if n != nil && !p.inDocument(n) {
			continue
		}
		delete(p.parked, w)
		if n == nil {
			continue
		}
		if _, newer := p.Replaced[n]; !newer {
			p.Replaced[n] = img
		}
	}
	for n, img := range p.Replaced {
		if p.inDocument(n) {
			continue
		}
		delete(p.Replaced, n)
		if n.Tag == "svg" {
			continue // drawn again from its markup
		}
		if p.parked == nil {
			p.parked = map[weak.Pointer[dom.Node]]image.Image{}
		}
		p.parked[weak.Make(n)] = img
	}
	for n := range p.svgCache {
		if _, ok := p.Replaced[n]; !ok {
			delete(p.svgCache, n)
		}
	}
}

// inDocument reports whether n is in the page's document or in a shadow tree
// of it.
func (p *Page) inDocument(n *dom.Node) bool {
	for n != nil && n != p.Doc {
		if n.Parent == nil {
			n = n.ShadowHost
		} else {
			n = n.Parent
		}
	}
	return n != nil
}

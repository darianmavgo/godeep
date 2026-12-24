package content

import (
	"image"
	"sync"

	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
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
	return p.parked.get(n)
}

// setPicture gives n a picture.
func (p *Page) setPicture(n *dom.Node, img image.Image) {
	if p.inDocument(n) {
		if p.Replaced == nil {
			p.Replaced = map[*dom.Node]image.Image{}
		}
		p.Replaced[n] = img
		p.parked.drop(n)
		return
	}
	delete(p.Replaced, n)
	p.parked.put(n, img)
}

// dropPicture forgets n's picture.
func (p *Page) dropPicture(n *dom.Node) {
	delete(p.Replaced, n)
	p.parked.drop(n)
}

// sortPictures moves each picture to where its element is now, and lets go of
// those whose element is gone. It runs before a layout.
func (p *Page) sortPictures() {
	for w, img := range p.parked.m {
		n := w.Value()
		if n != nil && !p.inDocument(n) {
			continue
		}
		delete(p.parked.m, w)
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
		if n.Tag == "svg" || n.Tag == "iframe" {
			continue // drawn again from its markup, or closed
		}
		p.parked.put(n, img)
	}
	p.forgetReadable()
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

// readableImages are the pictures that the page's scripts may read the pixels
// of. The goroutines that load pictures add to it.
type readableImages struct {
	mu sync.Mutex
	m  map[image.Image]struct{}
}

func (p *Page) setReadable(img image.Image) {
	p.readable.mu.Lock()
	defer p.readable.mu.Unlock()
	if p.readable.m == nil {
		p.readable.m = map[image.Image]struct{}{}
	}
	p.readable.m[img] = struct{}{}
}

// forgetReadable drops the pictures that no element shows any more, once
// there are many of them.
func (p *Page) forgetReadable() {
	p.readable.mu.Lock()
	defer p.readable.mu.Unlock()
	if len(p.readable.m) < 64+2*(len(p.Replaced)+len(p.parked.m)) {
		return
	}
	used := make(map[image.Image]struct{}, len(p.Replaced)+len(p.parked.m))
	for _, img := range p.Replaced {
		used[img] = struct{}{}
	}
	for _, img := range p.parked.m {
		used[img] = struct{}{}
	}
	for img := range p.readable.m {
		if _, ok := used[img]; !ok {
			delete(p.readable.m, img)
		}
	}
}

// canvasSource is what drawImage draws for the element with this id, and
// whether scripts may read the canvas afterwards.
func (p *Page) canvasSource(id int) (image.Image, bool) {
	n := p.JSDOM.Node(id)
	img := p.picture(n)
	if img != nil && n.Tag == "img" && (p.imageSrc(n) == "" || p.isChanging(n)) {
		img = nil // shown until the new one comes, but no longer its picture
	}
	if img == nil {
		return nil, false
	}
	if m, ok := img.(*mediaPicture); ok {
		return img, m.pl.foreign == nil || !m.pl.foreign()
	}
	p.readable.mu.Lock()
	defer p.readable.mu.Unlock()
	_, ok := p.readable.m[img]
	if m, ok := img.(*movingPicture); ok {
		img = m.of.Image
	}
	return skia.Raw(img), ok
}

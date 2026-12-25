package layout

import (
	"image"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

// Pictures of style sheets that have a place in the layout: those in content, and
// the bullets of lists.

// pictureTag is the tag of what stands for a picture in the content of a
// pseudo-element.
const pictureTag = "::picture"

// Pictured reports whether what is laid out as a picture in place of n goes by the
// size of the picture alone: an img, or what has a picture by the property content.
func Pictured(n *dom.Node) bool {
	switch n.Tag {
	case "canvas", "video", "svg", "audio", "iframe":
		return false
	}
	return true
}

// contentPic is the picture that the content of the element n is by its style.
func (e *engine) contentPic(n *dom.Node) *css.BGLayer {
	if n.Type != dom.TypeElement || !Pictured(n) || len(n.Tag) > 2 && n.Tag[:2] == "::" {
		return nil
	}
	if st := e.styles[n]; st != nil {
		return st.Stands()
	}
	return nil
}

// picture is what n shows if it is laid out as a picture.
func (e *engine) picture(n *dom.Node) image.Image {
	l := e.drawn[n]
	if l == nil {
		l = e.contentPic(n)
	}
	if l == nil {
		return e.replaced[n]
	}
	if l.Img == nil {
		return nil
	}
	return l.Img
}

// pictureNode is the picture l as a child of the pseudo-element pn.
func (e *engine) pictureNode(pn *dom.Node, l *css.BGLayer, st *css.Style) *dom.Node {
	n := &dom.Node{Type: dom.TypeElement, Tag: pictureTag, Parent: pn, Density: pixels(l)}
	if e.drawn == nil {
		e.drawn = map[*dom.Node]*css.BGLayer{}
	}
	e.drawn[n], e.pseudoStyles[n] = l, st
	return n
}

// pixels is how many pixels of l make a CSS pixel, 0 for one. That is for pictures
// of pixels alone: a drawing keeps its size, as in Chromium.
func pixels(l *css.BGLayer) float32 {
	if _, ok := l.Img.(*skia.SVG); ok {
		return 0
	}
	return float32(l.Density)
}

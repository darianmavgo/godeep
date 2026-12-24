package layout

import (
	"image"
	"image/color"

	"godeep/pkg/web/dom"
)

// Recolor gives the text in b another color, where of has one for the element
// that it is in.
func Recolor(b *Box, of func(*dom.Node) (color.NRGBA, bool)) {
	if b == nil {
		return
	}
	for i := range b.Lines {
		runs := b.Lines[i].Runs
		for j := range runs {
			r := &runs[j]
			if r.Node != nil && r.Box == nil {
				if c, ok := of(r.Node); ok {
					r.Color = c
				}
			}
			Recolor(r.Box, of)
		}
	}
	for _, c := range b.Children {
		Recolor(c, of)
	}
}

// Repicture shows the picture to where b shows from, which is as large. It
// reports whether that is anywhere.
func Repicture(b *Box, from, to image.Image) (found bool) {
	if b == nil {
		return false
	}
	if b.Image == from {
		b.Image, found = to, true
	}
	for i := range b.Lines {
		runs := b.Lines[i].Runs
		for j := range runs {
			if r := &runs[j]; r.Img == from {
				r.Img, found = to, true
			} else if r.Box != nil {
				found = Repicture(r.Box, from, to) || found
			}
		}
	}
	for _, c := range b.Children {
		found = Repicture(c, from, to) || found
	}
	return found
}

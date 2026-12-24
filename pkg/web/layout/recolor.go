package layout

import (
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

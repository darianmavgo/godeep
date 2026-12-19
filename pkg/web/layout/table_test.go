package layout

import (
	"strings"
	"testing"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/raster"
)

func TestTableLayoutSideBySideCells(t *testing.T) {
	doc, err := dom.Parse(strings.NewReader(`<!doctype html><html><body>
		<table style="width: 400px">
			<tr><td id="a">Left</td><td id="b">Right</td></tr>
			<tr><td id="c" colspan="2">Span</td></tr>
		</table>
	</body></html>`))
	if err != nil {
		t.Fatalf("dom.Parse: %v", err)
	}
	order := 0
	rules := css.Parse(css.UserAgent, css.OriginUA, &order)
	styles := css.Apply(doc, rules)
	root := Layout(doc, styles, nil, skia.NewFonts(), 800)

	var findBox func(b *Box, id string) *Box
	findBox = func(b *Box, id string) *Box {
		if b == nil {
			return nil
		}
		if b.Node != nil && b.Node.Get("id") == id {
			return b
		}
		for _, c := range b.Children {
			if hit := findBox(c, id); hit != nil {
				return hit
			}
		}
		return nil
	}
	ba := findBox(root, "a")
	bb := findBox(root, "b")
	bc := findBox(root, "c")
	if ba == nil || bb == nil || bc == nil {
		t.Fatalf("missing table cell boxes: a=%v b=%v c=%v", ba, bb, bc)
	}
	if bb.X <= ba.X {
		t.Errorf("expected cell b (x=%.1f) to the right of cell a (x=%.1f)", bb.X, ba.X)
	}
	if ba.Y != bb.Y {
		t.Errorf("expected cells a (y=%.1f) and b (y=%.1f) on same row", ba.Y, bb.Y)
	}
	if bc.Y < ba.Y+ba.H-0.1 {
		t.Errorf("expected row 2 cell c (y=%.1f) below row 1 (bottom=%.1f)", bc.Y, ba.Y+ba.H)
	}
	if bc.W < ba.W+bb.W-2 {
		t.Errorf("expected colspan=2 cell c width (%.1f) >= a.W+b.W (%.1f)", bc.W, ba.W+bb.W)
	}
}

package layout

import (
	"math"
	"testing"

	skia "godeep/pkg/web/raster"
)

// Where things stand on a line of 24 px: the numbers are from the top of
// the line. Chrome has the same ones with Arial, whose lines go down 1 px more.
func TestVerticalAlign(t *testing.T) {
	for _, c := range []struct {
		html    string
		y, h, H float64 // of #t, and the height of the line
	}{
		{`x <img id=t>`, 0, 30, 36},
		{`x <img> <b id=t class=b></b>`, 10, 20, 36},
		{`x <img style="vertical-align:middle"> <b id=t class=b style="vertical-align:middle"></b>`, 5, 20, 30},
		{`x <img style="vertical-align:top"> <b id=t class=b style="vertical-align:bottom"></b>`, 10, 20, 30},
		{`x <img style="margin:4px 10px 6px 12px"><b id=t class=b></b>`, 20, 20, 46},
		{`x <i id=t style="display:inline-block;border:1px solid;padding:3px">one<br>two</i>`, 0, 56, 56},
		{`x <i id=t style="background:red;border:2px solid;padding:0 6px">y</i>`, 1, 22, 24},
	} {
		doc, styles := styled(t, `<!doctype html><style>body{margin:0;font:16px/24px Go}.b{display:inline-block;width:20px;height:20px}img{width:30px;height:30px}</style><div id=d>`+c.html+`</div>`)
		root := Layout(doc, styles, nil, skia.NewFonts(), 500)
		_, y, _, h, ok := NodeRect(root, doc.ByID("t"))
		if !ok || y != c.y || h != c.h || root.ByID("d").H != c.H {
			t.Errorf("%s: at %v, %v high in %v, want %v, %v in %v", c.html, y, h, root.ByID("d").H, c.y, c.h, c.H)
		}
	}
}

// An inline element has a box on each of its lines, with its padding and
// borders where it begins and ends.
func TestInlineBoxes(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><body style="margin:0"><div id=d style="width:61px;font:10px Go Mono">a <i id=t style="border:1px solid;padding:0 2px;margin:0 3px">bc de fgh ijk</i>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 500)
	var got []Inline
	for _, l := range root.ByID("d").Lines {
		got = append(got, l.Inlines...)
	}
	if len(got) != 2 || math.Round(got[0].X*10) != 150 || got[0].BorderW != [4]float64{1, 0, 1, 1} || got[1].X != 0 || got[1].BorderW != [4]float64{1, 1, 1, 0} ||
		got[0].Cut != [2]bool{false, true} || got[1].Cut != [2]bool{true, false} {
		t.Errorf("%+v", got)
	}
}

// What is a block, whatever its display, has no inline box as well.
func TestBlocksHaveNoInlineBox(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><style>b{border:1px solid}</style><b style="position:fixed">x</b><b style="float:left">x</b><div style="display:flex"><b>x</b></div>`)
	var walk func(*Box)
	walk = func(b *Box) {
		for _, l := range b.Lines {
			for _, in := range l.Inlines {
				t.Errorf("an inline box for %s", in.Node.Tag)
			}
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(Layout(doc, styles, nil, skia.NewFonts(), 500))
}

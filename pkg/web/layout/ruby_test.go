package layout

import (
	"testing"

	skia "godeep/pkg/web/raster"
)

// A reading is above its text, in the middle of it, and only as much higher
// makes the line as there is no room for.
func TestRuby(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><style>div{width:300px;font:16px serif}</style>
		<div id=plain>base</div><div id=near><ruby>base<rt id=r1>up</rt></ruby> x</div>
		<div id=far style="line-height:40px"><ruby>base<rt>up</rt></ruby> x</div>
		<div id=two><ruby>one<rt id=a>1</rt>two<rt id=b>2</rt></ruby></div>`)
	root := Layout(doc, styles, nil, skia.NewFonts(), 800)
	plain, near, far := root.ByID("plain"), root.ByID("near"), root.ByID("far")
	if more := near.H - plain.H; more < 7 || more > 11 {
		t.Errorf("the reading makes the line %v higher", more)
	}
	if far.H != 40 {
		t.Errorf("a line of 40px with a reading is %v high", far.H)
	}
	r := root.ByID("r1")
	if r.Y < near.Y-1 || r.Y > near.Y+1 || r.X != near.X || len(r.Lines) != 1 || r.Lines[0].Runs[0].X <= near.X {
		t.Errorf("the reading is at %v, %v in a line at %v, %v", r.X, r.Y, near.X, near.Y)
	}
	if a, b := root.ByID("a"), root.ByID("b"); a.Y != b.Y || b.X < a.X+a.W-0.01 {
		t.Errorf("two readings: %v, %v and %v, %v", a.X, a.Y, b.X, b.Y)
	}
}

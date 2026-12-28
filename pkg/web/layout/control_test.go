package layout

import (
	"testing"

	skia "godeep/pkg/web/raster"
)

func TestMenuBox(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><style>select{font:20px Go}</style><div style="width:400px">
<select id=a><option>x<option id=o selected>longest one<option>y</select><br><select id=b></select><br>
<select id=c style="display:block"><option>longest one</select><select id=d style="display:block;width:100%"><option>x</select>
<div style="display:flex;flex-direction:column"><select id=e><option>x</select></div>
<select id=f size=3><option id=g>x<option>y</select><select id=h style="appearance:none"><option>longest one</select></div>`)
	fonts := skia.NewFonts()
	root := Layout(doc, styles, nil, fonts, 800)
	a, b := root.ByID("a"), root.ByID("b")
	if a == nil || b == nil || len(a.Lines) != 1 || a.Lines[0].Runs[0].Text != "longest one" || len(b.Lines) != 0 {
		t.Fatalf("a %+v, b %+v", a, b)
	}
	for id, w := range map[string]float64{"b": 22, "c": a.W, "d": 400, "e": 400, "h": a.W - 20} {
		if got := root.ByID(id).W; got != w {
			t.Errorf("%s is %v wide, want %v", id, got, w)
		}
	}
	face := fonts.Face("Go", 20, 400, false)
	if h := root.ByID("f").H; h != 3*(face.Ascent+face.Descent+2)+2 || root.ByID("g") == nil {
		t.Errorf("a list of 3 is %v high", h)
	}
	if root.ByID("o") != nil {
		t.Error("an option of a drop-down has a box")
	}
}

// The open list goes where there is room, and has the marked row in it.
func TestNewMenu(t *testing.T) {
	html := `<!doctype html><select id=a>`
	for range 50 {
		html += `<option>one`
	}
	doc, styles := styled(t, html+`<option id=z>last</select>`)
	sel := doc.ByID("a")
	fonts := skia.NewFonts()
	below := NewMenu(sel, styles[sel], fonts, 0, 100, 50, 20, 0, 600, 0, nil, nil)
	if below.Box.Y != 120 || len(below.Rows) != 20 {
		t.Errorf("at %v with %d rows", below.Box.Y, len(below.Rows))
	}
	above := NewMenu(sel, styles[sel], fonts, 0, 500, 50, 20, 0, 600, 99, nil, nil)
	if b := above.Box; b.Y+b.H != 500 || above.Rows[len(above.Rows)-1].Node != doc.ByID("z") {
		t.Errorf("from %v to %v, up to %v", b.Y, b.Y+b.H, above.Rows[len(above.Rows)-1].Node)
	}
}

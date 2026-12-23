package layout

import "testing"

// A button's content sits in the middle of its height, whatever it is.
func TestButtonContentCentered(t *testing.T) {
	for _, c := range []struct{ name, html string }{
		{"block", `<button id=b style="height:40px;padding:0;border:0"><div id=i style="height:24px"></div></button>`},
		{"inline-block", `<button id=b style="height:40px;padding:0;border:0;font-size:1px;line-height:1px"><span id=i style="display:inline-block;width:24px;height:24px"></span></button>`},
		{"min-height", `<button id=b style="min-height:40px;padding:0;border:0"><div id=i style="height:24px"></div></button>`},
		{"flex", `<button id=b style="height:40px;padding:0;border:0;display:flex;align-items:center"><span id=i style="width:24px;height:24px"></span></button>`},
	} {
		root := layoutHTML(t, `<body style="margin:0">`+c.html+`</body>`, 400)
		b, i := root.ByID("b"), root.ByID("i")
		if b == nil || i == nil {
			t.Errorf("%s: no box", c.name)
			continue
		}
		if above, below := i.Y-b.Y, b.Y+b.H-i.Y-i.H; b.H != 40 || above-below > 1.5 || below-above > 1.5 {
			t.Errorf("%s: %v above, %v below, in %v", c.name, above, below, b.H)
		}
	}

	root := layoutHTML(t, `<body style="margin:0"><button id=b style="height:60px;padding:0;border:0">Go</button></body>`, 400)
	b := root.ByID("b")
	if len(b.Lines) != 1 {
		t.Fatalf("%d lines", len(b.Lines))
	}
	ln := b.Lines[0]
	if d := ln.Baseline - ln.Y; d <= 0 || d > ln.H {
		t.Errorf("the text's baseline is %v below its line, which is %v high", d, ln.H)
	}
}

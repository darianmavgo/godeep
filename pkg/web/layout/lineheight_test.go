package layout

import "testing"

func TestLineAsHighAsItsFonts(t *testing.T) {
	root := layoutHTML(t, `<!doctype html><body style="margin:0;font:16px sans-serif"><p id=plain style="margin:0">abc</p>
		<p id=mixed style="margin:0">abc <span>漢字</span></p><p id=fixed style="margin:0;line-height:18px">漢字</p>`, 800)
	plain, mixed, fixed := root.ByID("plain"), root.ByID("mixed"), root.ByID("fixed")
	if mixed.H < plain.H {
		t.Errorf("a line with another font is %v high, one without %v", mixed.H, plain.H)
	}
	if mixed.Lines[0].Baseline-mixed.Y < plain.Lines[0].Baseline-plain.Y {
		t.Error("the baseline moved up")
	}
	if fixed.H != 18 {
		t.Errorf("a line of 18px is %v high", fixed.H)
	}
}

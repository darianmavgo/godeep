package skia

import (
	"image"
	"image/color"
	"os"
	"testing"
)

func TestWebFont(t *testing.T) {
	data, err := os.ReadFile("../../woff2/testdata/Inter.var.latin.woff2")
	if err != nil {
		t.Fatal(err)
	}
	fs := NewFonts()
	const list = `"Inter", monospace`
	plain := fs.Face(list, 20, 400, false).Measure("iiii")
	if want := fs.Face("monospace", 20, 400, false).Measure("iiii"); plain != want {
		t.Fatalf("an undeclared font measures %v, not as monospace %v", plain, want)
	}

	latin := [][2]rune{{0, 0xff}}
	first := fs.AddWeb(
		WebFont{Family: "inter", MinWeight: 100, MaxWeight: 900, Ranges: [][2]rune{{0x400, 0x4ff}}},
		WebFont{Family: "inter", MinWeight: 100, MaxWeight: 900, Ranges: latin},
		WebFont{Family: "icons", MinWeight: 400, MaxWeight: 400},
	)
	if got := fs.Wanted(); got != nil {
		t.Errorf("%v wanted before there is text", got)
	}
	f := fs.Face(list, 20, 400, false)
	if got := f.Measure("iiii"); got != plain {
		t.Errorf("while loading it measures %v, want the fallback's %v", got, plain)
	}
	if got := fs.Wanted(); len(got) != 1 || got[0] != first+1 {
		t.Fatalf("wanted %v, want only the Latin one", got)
	}
	if fs.Wanted() != nil {
		t.Error("wanted twice")
	}
	if got := fs.Face("icons, sans-serif", 20, 400, false).Measure("\uf002"); got != 0 {
		t.Errorf("an icon takes %v before its font has come", got)
	}
	if err := fs.LoadWeb(first+1, data); err != nil {
		t.Fatal(err)
	}
	if err := fs.LoadWeb(first+2, []byte("<html>")); err == nil {
		t.Error("HTML was taken for a font")
	}

	f = fs.Face(list, 20, 400, false)
	if got := f.Measure("iiii"); got <= 0 || got >= plain {
		t.Errorf("loaded, it measures %v; the fallback %v", got, plain)
	}
	bold := fs.Face(list, 20, 900, false)
	if f.Measure("HHHH") >= bold.Measure("HHHH") {
		t.Error("the weight axis isn't used")
	}
	if a, b := f.Measure("H"), f.Scaled(2).Measure("H"); b < 1.9*a || b > 2.1*a {
		t.Errorf("twice the size measures %v after %v", b, a)
	}

	// An H drawn at 100px has ink from the baseline to cap height, and none under it.
	img := image.NewNRGBA(image.Rect(0, 0, 120, 140))
	DrawText(img, fs.Face(list, 100, 400, false), "H", 10, 110, color.NRGBA{A: 255})
	top, bottom := 140, 0
	for y := range 140 {
		for x := range 120 {
			if img.NRGBAAt(x, y).A > 128 {
				top, bottom = min(top, y), max(bottom, y)
			}
		}
	}
	if top < 32 || top > 42 || bottom < 107 || bottom > 110 {
		t.Errorf("H spans rows %d to %d", top, bottom)
	}
}

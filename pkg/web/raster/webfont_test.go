package skia

import (
	"image"
	"image/color"
	"math"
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

// lean is how far the left edge of s goes to the right for its height.
func lean(f *Face, s string) float64 {
	img := image.NewNRGBA(image.Rect(0, 0, 400, 400))
	DrawText(img, f, s, 100, 300, color.NRGBA{A: 255})
	left := func(y int) int {
		for x := range 400 {
			if img.NRGBAAt(x, y).A > 127 {
				return x
			}
		}
		return -1
	}
	top, bottom := 0, 399
	for left(top) < 0 && top < bottom {
		top++
	}
	for left(bottom) < 0 && top < bottom {
		bottom--
	}
	// Away from serifs and round ends.
	d := (bottom - top) / 3
	top, bottom = top+d, bottom-d
	return float64(left(top)-left(bottom)) / float64(max(bottom-top, 1))
}

// Letters of a font without an italic are leant by a quarter, as in Chrome.
// Text whose own rule has no file goes to the next family, not to the other
// weights of this one.
func TestWebFontWithoutFile(t *testing.T) {
	fs := NewFonts()
	first := fs.AddWeb(WebFont{Family: "inter", MinWeight: 400, MaxWeight: 400}, WebFont{Family: "inter", MinWeight: 700, MaxWeight: 700})
	fs.Face("inter, serif", 20, 400, false).Measure("a")
	if got := fs.Wanted(); len(got) != 1 || got[0] != first {
		t.Fatalf("wanted %v, want %d", got, first)
	}
	_ = fs.LoadWeb(first, nil)
	if got, want := fs.Face("inter, serif", 20, 400, false).Measure("iiMM"), fs.Face("serif", 20, 400, false).Measure("iiMM"); got != want {
		t.Errorf("it measures %v, serif %v", got, want)
	}
	if got := fs.Wanted(); got != nil {
		t.Errorf("wanted %v after that", got)
	}
}

func TestSlantWithoutItalic(t *testing.T) {
	data, err := os.ReadFile("../../woff2/testdata/Inter.var.latin.woff2")
	if err != nil {
		t.Fatal(err)
	}
	fs := NewFonts()
	id := fs.AddWeb(WebFont{Family: "inter", MinWeight: 100, MaxWeight: 900})
	if err := fs.LoadWeb(id, data); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, family, text string
		italic             bool
		want               float64
	}{
		{"upright", "inter", "l", false, 0},
		{"web font", "inter", "l", true, 0.25},
		{"shaped web font", "inter", "l\u0301", true, 0.25},
	} {
		if got := lean(fs.Face(c.family, 200, 400, c.italic), c.text); got < c.want-0.03 || got > c.want+0.03 {
			t.Errorf("%s: leans by %.3f, want %.2f", c.name, got, c.want)
		}
	}
	own := NewFonts().Face("go", 200, 400, false)
	if got := lean(own, "l"); got != 0 {
		t.Errorf("a built-in font: leans by %.3f upright", got)
	}
	own = NewFonts().Face("go", 200, 400, false)
	own.Face.(*fallbackFace).slanted = true // as if it had no italic
	for _, s := range []string{"l", "l\u0301"} {
		if got := lean(own, s); got < 0.22 || got > 0.28 {
			t.Errorf("a built-in font, %q: leans by %.3f", s, got)
		}
	}
	up, it := fs.Face("inter", 20, 400, false), fs.Face("inter", 20, 400, true)
	if a, b := up.Measure("slant"), it.Measure("slant"); a != b {
		t.Errorf("leant it is %v wide, upright %v", b, a)
	}
}

// A font with cuts for small and large text (opsz) is cut for the size in CSS
// pixels, as in Chrome. It was the size on the display, so that on one with 2
// pixels for each the words were drawn narrower than the room they had got.
func TestOpticalSizeOnAFineDisplay(t *testing.T) {
	name := "../../woff2/testdata/Inter.var.latin.woff2" // without opsz
	if _, err := os.Stat("C:/Windows/Fonts/SegUIVar.ttf"); err == nil {
		name = "C:/Windows/Fonts/SegUIVar.ttf" // with it
	}
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	fs := NewFonts()
	if err := fs.LoadWeb(fs.AddWeb(WebFont{Family: "it", MinWeight: 100, MaxWeight: 900}), data); err != nil {
		t.Fatal(err)
	}
	for _, size := range []float64{13, 14, 18, 28} {
		f := fs.Face("it", size, 400, false)
		if got := f.Scaled(2).Scaled(1.5).key.optical; got != size {
			t.Errorf("text of %v px is cut for %v px", size, got)
		}
		for _, s := range []string{"continue", "Continue with SSO"} {
			if one, two := f.Measure(s), f.Scaled(2).Measure(s)/2; math.Abs(one-two) > 0.05 {
				t.Errorf("%q at %v px takes %.3f px, on a display with 2 for each %.3f", s, size, one, two)
			}
		}
	}
}

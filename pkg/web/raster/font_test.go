package skia

import (
	"math"
	"os"
	"testing"

	"golang.org/x/image/font"
)

// Text is as wide as it's drawn, and pairs of letters move together by as much
// as the font says at that size.
func TestKerning(t *testing.T) {
	fs := NewFonts()
	data, err := os.ReadFile("../../woff2/testdata/Inter.var.latin.woff2")
	if err != nil {
		t.Fatal(err)
	}
	if err := fs.LoadWeb(fs.AddWeb(WebFont{Family: "inter", MinWeight: 100, MaxWeight: 900}), data); err != nil {
		t.Fatal(err)
	}
	for _, family := range []string{"go", "sans-serif", "arial", "inter"} {
		testKerning(t, fs, family)
	}
}

func testKerning(t *testing.T, fs *Fonts, family string) {
	small, big := fs.Face(family, 16, 400, false), fs.Face(family, 64, 400, false)
	pairs := 0
	for _, s := range []string{"AV", "To", "Te", "Yo", "Va", "LT", "AVATAR To Yo"} {
		if got, want := small.Measure(s), float64(font.MeasureString(small.Face, s))/64; math.Abs(got-want) > 0.1 {
			t.Errorf("%q measures %v and is drawn %v wide", s, got, want)
		}
		if a, b := small.Measure(s)*4, big.Measure(s); math.Abs(a-b) > 0.5 {
			t.Errorf("%q is %v wide at 64 px, and at 16 px a quarter of %v", s, b, a)
		}
		if r := []rune(s); small.Face.Kern(r[0], r[1]) != 0 {
			pairs++
		}
	}
	t.Logf("%s: %d pairs are kerned", family, pairs)
}

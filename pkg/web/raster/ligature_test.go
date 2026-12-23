package skia

import (
	"image"
	"image/draw"
	"os"
	"testing"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

// The font is Material Symbols Outlined (Apache 2.0), cut down by Google
// Fonts to the icons "home" and "search".
func TestLigature(t *testing.T) {
	data, err := os.ReadFile("testdata/material-symbols-home-search.woff2")
	if err != nil {
		t.Fatal(err)
	}
	fs := NewFonts()
	id := fs.AddWeb(WebFont{Family: "material symbols outlined", MinWeight: 400, MaxWeight: 400})
	const list = "material symbols outlined"
	if _, ok := fs.Face(list, 24, 400, false).Ligature("search"); ok {
		t.Error("an icon before the font has come")
	}
	if err := fs.LoadWeb(id, data); err != nil {
		t.Fatal(err)
	}
	f := fs.Face(list, 24, 400, false)
	search, ok := f.Ligature("search")
	if !ok {
		t.Fatal("no icon for search")
	}
	home, ok := f.Ligature("home")
	if !ok || home == search {
		t.Fatalf("home is %q (%v), search %q", home, ok, search)
	}
	for _, s := range []string{"sear", "searches", "Search", "", "a b"} {
		if _, ok := f.Ligature(s); ok {
			t.Errorf("%q is an icon", s)
		}
	}
	if w := f.Measure(search); w != 24 {
		t.Errorf("the icon is %v wide, want 24", w)
	}
	if w := f.Scaled(2).Measure(search); w != 48 {
		t.Errorf("at twice the size it is %v wide, want 48", w)
	}
	img := image.NewRGBA(image.Rect(0, 0, 30, 30))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	(&font.Drawer{Dst: img, Src: image.Black, Face: f.Face, Dot: fixed.P(0, 24)}).DrawString(search)
	dark := 0
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i] < 128 {
			dark++
		}
	}
	if dark < 20 {
		t.Errorf("the icon has %d dark pixels", dark)
	}
	if _, ok := fs.Face("sans-serif", 24, 400, false).Ligature("search"); ok {
		t.Error("ordinary text is an icon")
	}
}

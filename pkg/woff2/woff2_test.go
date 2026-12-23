package woff2

import (
	"bytes"
	"os"
	"testing"

	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
)

// Inter.var.latin.woff2 is Inter (SIL Open Font License 1.1), as Google Fonts
// serves it: a variable font with transformed glyphs.
func read(t testing.TB) []byte {
	b, err := os.ReadFile("testdata/Inter.var.latin.woff2")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDecode(t *testing.T) {
	b, err := Decode(read(t))
	if err != nil {
		t.Fatal(err)
	}
	f, err := font.ParseTTF(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	glyph := func(r rune) (adv float32, box [4]float32, n int) {
		id, ok := f.NominalGlyph(r)
		if !ok {
			t.Fatalf("no glyph for %q", r)
		}
		o, ok := f.GlyphDataOutline(id)
		if !ok {
			t.Fatalf("no outline for %q", r)
		}
		box = [4]float32{1e9, 1e9, -1e9, -1e9}
		for _, s := range o.Segments {
			for _, p := range s.ArgsSlice() {
				box = [4]float32{min(box[0], p.X), min(box[1], p.Y), max(box[2], p.X), max(box[3], p.Y)}
			}
		}
		return f.HorizontalAdvance(id), box, len(o.Segments)
	}
	em := float32(f.Upem())
	// An H stands on the baseline at cap height, and an l is narrower.
	advH, box, n := glyph('H')
	if box[1] != 0 || box[3] < 0.68*em || box[3] > 0.76*em || box[0] <= 0 || box[2] >= advH || n < 12 {
		t.Errorf("H: advance %v, box %v, %d segments of an em of %v", advH, box, n, em)
	}
	if advL, _, _ := glyph('l'); advL <= 0 || advL >= advH/2 {
		t.Errorf("l is %v wide, H %v", advL, advH)
	}
	// é is made of other glyphs, and taller than e.
	_, e, _ := glyph('e')
	if _, acute, _ := glyph('é'); acute[3] <= e[3] {
		t.Errorf("é reaches %v, e %v", acute[3], e[3])
	}
	// The weight axis came through.
	thin := advH
	f.SetVariations([]font.Variation{{Tag: opentype.MustNewTag("wght"), Value: 900}})
	if black, _, _ := glyph('H'); black <= thin {
		t.Errorf("H is %v wide in black, %v in regular", black, thin)
	}
}

func TestDecodeDamaged(t *testing.T) {
	b := read(t)
	for _, n := range []int{0, 3, 4, 47, 60, 200, len(b) / 2, len(b) - 1} {
		if _, err := Decode(b[:n]); err == nil {
			t.Errorf("%d bytes of the font decoded", n)
		}
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(read(f))
	f.Fuzz(func(t *testing.T, b []byte) { _, _ = Decode(b) })
}

// FuzzGlyphs reaches the glyph transform, which compression hides from
// FuzzDecode.
func FuzzGlyphs(f *testing.F) {
	f.Add(make([]byte, 64))
	f.Add([]byte{0, 0, 0, 1, 0, 1, 0, 0, 0, 0, 0, 2, 0, 0, 0, 1, 0, 0, 0, 3, 0, 0, 0, 5, 0, 0, 0, 0, 0, 0, 0, 4, 0, 0, 0, 0, 0, 1, 3, 1, 20, 90, 1, 2, 3, 4, 0, 0, 0, 0, 0, 128})
	f.Fuzz(func(t *testing.T, b []byte) {
		_, loca, left, ok := glyphs(b)
		if ok && (len(loca) != 4*len(left)+4) {
			t.Error("loca doesn't match the glyphs")
		}
	})
}

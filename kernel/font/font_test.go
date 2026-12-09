package font

import (
	"image"
	"image/color"
	"sync"
	"testing"

	"golang.org/x/image/font/gofont/goregular"
)

func TestMonoMetrics(t *testing.T) {
	f, err := Mono(16)
	if err != nil {
		t.Fatal(err)
	}
	if f.Advance < 8 || f.Advance > 11 || f.Height < 18 || f.Ascent < 12 || f.Ascent >= f.Height {
		t.Fatalf("metrics: advance %d, ascent %d, height %d", f.Advance, f.Ascent, f.Height)
	}
	if w := f.Width("abc"); w != 3*f.Advance {
		t.Fatalf("Go Mono isn't monospace: Width(abc) = %d, advance %d", w, f.Advance)
	}
}

// coverage counts pixels a glyph changed, and partially covered ones.
func coverage(pix []byte) (changed, partial int) {
	for i := 0; i < len(pix); i += 4 {
		if pix[i+2] != 0 {
			changed++
			if pix[i+2] != 0xff {
				partial++
			}
		}
	}
	return
}

func TestGlyphAntialiased(t *testing.T) {
	f, err := Mono(20)
	if err != nil {
		t.Fatal(err)
	}
	const w, h = 40, 40
	pix := make([]byte, 4*w*h)
	adv := f.Glyph(pix, 4*w, image.Rect(0, 0, w, h), 4, 4, 'o', Regular, color.RGBA{0xff, 0xff, 0xff, 0xff})
	if adv != f.Advance {
		t.Fatalf("advance %d, want %d", adv, f.Advance)
	}
	changed, partial := coverage(pix)
	if changed < 20 || partial == 0 {
		t.Fatalf("'o': %d pixels drawn, %d partly: want an anti-aliased glyph", changed, partial)
	}
	// bold covers more
	pb := make([]byte, 4*w*h)
	f.Glyph(pb, 4*w, image.Rect(0, 0, w, h), 4, 4, 'o', Bold, color.RGBA{0xff, 0xff, 0xff, 0xff})
	if cb, _ := coverage(pb); cb <= changed {
		t.Fatalf("bold 'o' covers %d pixels, regular %d", cb, changed)
	}
	// a space draws nothing but advances
	ps := make([]byte, 4*w*h)
	if f.Glyph(ps, 4*w, image.Rect(0, 0, w, h), 4, 4, ' ', Regular, color.RGBA{0xff, 0, 0, 0xff}) != f.Advance {
		t.Fatal("space advance")
	}
	if c, _ := coverage(ps); c != 0 {
		t.Fatal("space drew pixels")
	}
}

func TestClipping(t *testing.T) {
	f, err := UI(24)
	if err != nil {
		t.Fatal(err)
	}
	const w, h = 30, 30
	pix := make([]byte, 4*w*h)
	// partly outside the buffer and the clip: must not panic or draw outside
	f.String(pix, 4*w, image.Rect(0, 0, 10, 10), -5, -8, "Wg█", Bold, color.RGBA{0xff, 0xff, 0xff, 0xff})
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if pix[4*(y*w+x)+2] != 0 && (x >= 10 || y >= 10) {
				t.Fatalf("drew outside the clip at %d,%d", x, y)
			}
		}
	}
	f.String(pix, 4*w, image.Rect(0, 0, 100, 100), 25, 25, "WWW", Regular, color.RGBA{0xff, 0xff, 0xff, 0xff})
}

func TestConcurrentUse(t *testing.T) {
	f, err := Mono(14)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pix := make([]byte, 4*200*20)
			f.String(pix, 4*200, image.Rect(0, 0, 200, 20), 0, 0, "hello, godeep ✓ λ", Style(i&1), color.RGBA{0xff, 0xff, 0xff, 0xff})
		}()
	}
	wg.Wait()
}

func TestMonoFrom(t *testing.T) {
	f, err := MonoFrom(goregular.TTF, nil, 16)
	if err != nil {
		t.Fatal(err)
	}
	if f.fallback == nil {
		t.Fatal("no Go Mono fallback")
	}
	// Go Regular is proportional: "iii" is narrower than "MMM" there,
	// unlike in Go Mono, so the face really is the loaded font.
	if f.Width("iii") >= f.Width("MMM") {
		t.Fatalf("Width(iii) %d >= Width(MMM) %d: not the loaded font", f.Width("iii"), f.Width("MMM"))
	}
	// A rune in neither font still draws something (the fallback's
	// replacement glyph) and has an advance.
	if _, _, adv := f.Raster(0x10fffd, Regular); adv <= 0 {
		t.Fatalf("advance %d for a missing rune", adv)
	}
	if _, err := MonoFrom([]byte("not a font"), nil, 16); err == nil {
		t.Fatal("garbage parsed as a font")
	}
	if _, err := MonoFrom(goregular.TTF, []byte("bad"), 16); err == nil {
		t.Fatal("garbage bold parsed")
	}
}

// TestMonoFromConcurrent: the loaded face and its fallback, drawn from
// many goroutines at once (the desktop's terminals), with the race detector.
func TestMonoFromConcurrent(t *testing.T) {
	f, err := MonoFrom(goregular.TTF, goregular.TTF, 14)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			pix := make([]byte, 4*200*40)
			for _, r := range "abc\U0010fffd漢字✓" {
				f.Glyph(pix, 4*200, image.Rect(0, 0, 200, 40), 0, 0, r, Style(i&1), color.RGBA{255, 255, 255, 255})
			}
		}(i)
	}
	wg.Wait()
}

// TestSymbolsStayText: a symbol in the emoji ranges that the font has and
// godeep has no sprite for (♠ U+2660 in Go Mono; ✓ in JetBrains Mono)
// draws as text in the text color; one with a sprite (😀) and one no font
// has (U+1FAE8, and ✓ for Go Mono) draw as sprites.
func TestSymbolsStayText(t *testing.T) {
	f, err := Mono(20)
	if err != nil {
		t.Fatal(err)
	}
	if f.asEmoji(0x2660) {
		t.Error("♠ drawn as a sprite though Go Mono has it")
	}
	if !f.asEmoji(0x2713) {
		t.Error("✓, which Go Mono lacks, isn't a sprite")
	}
	if !f.asEmoji('😀') {
		t.Error("😀 not drawn from its sprite")
	}
	if !f.asEmoji(0x1FAE8) {
		t.Error("an emoji no font has isn't a sprite")
	}
	if f.asEmoji('a') {
		t.Error("a is an emoji")
	}
	if w := f.Width("♠"); w != f.get(0x2660, Regular).advance {
		t.Errorf("Width(♠) %d, glyph advance %d", w, f.get(0x2660, Regular).advance)
	}
}

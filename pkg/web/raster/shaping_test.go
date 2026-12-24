package skia

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func TestShaping(t *testing.T) {
	fs := NewFonts()
	f := fs.Face("sans-serif", 20, 400, false)
	// An accent that is a character of its own takes no room.
	if a, b := f.Measure("e"), f.Measure("e\u0301"); math.Abs(a-b) > 0.5 {
		t.Errorf("é is %v wide, e %v", b, a)
	}
	// Letters of Hebrew are drawn from the right.
	ink := func(s string, f *Face) (first, last int) {
		img := image.NewNRGBA(image.Rect(0, 0, 200, 40))
		DrawText(img, f, s, 5, 30, color.NRGBA{A: 255})
		first, last = 200, 0
		for x := range 200 {
			for y := range 40 {
				if img.NRGBAAt(x, y).A > 60 {
					first, last = min(first, x), max(last, x)
				}
			}
		}
		return first, last
	}
	if a, b := f.Measure("אב"), f.Measure("בא"); math.Abs(a-b) > 0.5 || a < 10 {
		t.Errorf("two letters are %v wide, and %v", a, b)
	}
	if first, last := ink("שלום", f); first > 15 || last < 25 {
		t.Errorf("the word is drawn from %d to %d", first, last)
	}
	if a, b := f.Measure("abc"), f.Running(-1).Measure("abc"); math.Abs(a-b) > 0.01 {
		t.Errorf("text to the left is %v wide, not %v", b, a)
	}
	if f.Running(-1).Scaled(2).key.way != -1 {
		t.Error("a larger one runs to the right")
	}
}

func TestEmoji(t *testing.T) {
	if _, d := emojiFont.get(false); d.font() == nil {
		t.Skip("this system has no font of emoji")
	}
	f := NewFonts().Face("sans-serif", 32, 400, false)
	one := f.Measure("👩")
	for _, s := range []string{"👨‍👩‍👧", "👍🏽", "❤️", "1️⃣"} {
		if w := f.Measure(s); math.Abs(w-one) > one/8 {
			t.Errorf("%s is %v wide, one emoji %v", s, w, one)
		}
	}
	img := image.NewNRGBA(image.Rect(0, 0, 60, 60))
	DrawText(img, f, "😀", 5, 40, color.NRGBA{A: 255})
	yellow := 0
	for i := 0; i < len(img.Pix); i += 4 {
		if p := img.Pix[i:]; p[3] > 200 && p[0] > 200 && p[1] > 130 && p[2] < 140 {
			yellow++
		}
	}
	if yellow < 200 {
		t.Errorf("a smiley has %d yellow pixels", yellow)
	}
}

func FuzzShaping(f *testing.F) {
	for _, s := range []string{"a\u202eאב1\u2069", "👨‍👩‍👧\u200d", "\u0301", "क्षत्रिय", "\u200f\n\u2067", "🇺🇸🇺", "\xffא"} {
		f.Add(s)
	}
	face := NewFonts().Face("serif", 16, 400, false)
	f.Fuzz(func(t *testing.T, s string) {
		if w := face.Measure(s); math.IsNaN(w) || w < -1000 {
			t.Errorf("%q is %v wide", s, w)
		}
		if n := len([]rune(s)); n > 0 && len(Levels([]rune(s), true)) != n {
			t.Errorf("%q has not a level for each character", s)
		}
	})
}

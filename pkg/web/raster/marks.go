package skia

import (
	"image"
	"image/color"
	"math"
	"strings"
	"unicode"

	"golang.org/x/image/font"
)

// Marking is the font for the marks at the letters of text in f: half as big,
// as in Blink.
func (f *Face) Marking() *Face {
	if f == nil || f.fonts == nil {
		return f
	}
	key := f.key
	key.size, key.gap, key.caps, key.way, key.features = f.Size/2, 0, 0, 0, ""
	f.fonts.mu.Lock()
	defer f.fonts.mu.Unlock()
	return f.fonts.faceLocked(key)
}

// Em is how much of the font's size is above and below the baseline, for the
// font that r comes from. It is of that size, unlike Ascent and Descent.
func (f *Face) Em(r rune) (over, under float64) {
	part := 0.0
	if f.Ascent+f.Descent > 0 {
		part = f.Ascent / (f.Ascent + f.Descent)
	}
	fall, _ := f.Face.(*fallbackFace)
	if wf, ok := f.Face.(*webFace); ok && (r < 0x80 || wf.glyph(r).part < 0) {
		fall, _ = wf.fall.(*fallbackFace)
	}
	if fall != nil {
		if d := fall.find(r).data; d != nil {
			if l := d.lines(); l != nil && l.over > 0 {
				part = l.over
			}
		}
	}
	over = math.Round(f.Size*part*64) / 64
	return over, f.Size - over
}

// marked are punctuation that takes a mark although others don't.
const marked = "#%&@§¶٪؉؊‰‱⁊⁋⁓〽﹟﹠﹪﹫＃％＆＠"

// TakesMark reports whether an emphasis mark goes with r (Blink's
// CanReceiveTextEmphasis).
func TakesMark(r rune) bool {
	if unicode.In(r, unicode.Z, unicode.Cc, unicode.Cf) || strings.ContainsRune("\u1361\U00010100\U00010101\U0001039f\u0f0b\u0f0c", r) {
		return false
	}
	return !unicode.Is(unicode.P, r) || strings.ContainsRune(marked, r)
}

// DrawMarks draws mark in the font f at the middle of each letter of s, which
// is in face from x on. The baseline is that of the marks.
func DrawMarks(dst *image.NRGBA, f, face *Face, mark, s string, x, baseline float64, left bool, col color.NRGBA) {
	if f == nil || face == nil || face.Face == nil || col.A == 0 {
		return
	}
	r := []rune(mark)[0]
	var box, _, ok = font.Face(f.Face).GlyphBounds(r)
	if !ok {
		return
	}
	middle := float64(box.Min.X+box.Max.X) / 128
	gap, whole, from := float64(face.key.gap)/64, face.Measure(s), 0.0
	last := 0
	put := func(to int) { // the letter from last to there
		if to == last {
			return
		}
		end := whole
		if to < len(s) {
			end = face.Measure(s[:to])
		}
		at := (from + end - gap) / 2
		if left {
			at = whole - (from+end+gap)/2
		}
		if c := []rune(s[last:to])[0]; TakesMark(c) {
			DrawText(dst, f, mark, x+at-middle, baseline, col)
		}
		last, from = to, end
	}
	for i, r := range s {
		if !unicode.Is(unicode.M, r) && r != joiner {
			put(i)
		}
	}
	put(len(s))
}

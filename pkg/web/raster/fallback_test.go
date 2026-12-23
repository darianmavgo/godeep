package skia

import (
	"testing"

	"golang.org/x/image/math/fixed"
)

// Characters that the Go fonts lack come from the font that every godeep has.
func TestFallbackFont(t *testing.T) {
	f := NewFonts().Face("go", 20, 400, false)
	box := f.Measure("\uf123") // an icon of a font that didn't come
	for _, s := range []string{"❯", "⋯", "✓"} {
		dr, _, _, _, ok := f.Face.Glyph(fixed.P(20, 20), []rune(s)[0])
		if !ok || dr.Empty() || f.Measure(s) == box {
			t.Errorf("%s: %v wide, drawn in %v: the missing character's box is %v wide", s, f.Measure(s), dr, box)
		}
	}
	if got, want := f.Measure("a\u200d\ufe0fb"), f.Measure("ab"); got != want {
		t.Errorf("characters that show nothing: %v wide, want %v", got, want)
	}
}

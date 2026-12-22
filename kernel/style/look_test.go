package style

import (
	"image/color"
	"testing"
)

func luma(c color.NRGBA) int { return int(c.R)*3 + int(c.G)*6 + int(c.B) }

// Cards stand out from the page, and their edges from them, on dark and
// light styles alike; muted text stays readable on a card.
func TestLookOf(t *testing.T) {
	for _, c := range []struct{ page, text, accent color.NRGBA }{
		{color.NRGBA{0x2b, 0x2d, 0x31, 0xff}, color.NRGBA{0x00, 0xbc, 0xd7, 0xff}, color.NRGBA{0x00, 0xbc, 0xd7, 0xff}},
		{color.NRGBA{0x1a, 0x1b, 0x26, 0xff}, color.NRGBA{0xc0, 0xca, 0xf5, 0xff}, color.NRGBA{0x7a, 0xa2, 0xf7, 0xff}},
		{color.NRGBA{0xff, 0xff, 0xff, 0xff}, color.NRGBA{0x20, 0x21, 0x24, 0xff}, color.NRGBA{0x1a, 0x73, 0xe8, 0xff}},
	} {
		l := LookOf(c.page, c.text, c.accent)
		dir := 1
		if luma(c.page) > 1280 {
			dir = -1
		}
		if d := dir * (luma(l.Card) - luma(l.Page)); d < 50 {
			t.Errorf("%v: the card is %d from the page", c.page, d)
		}
		if d := dir * (luma(l.Edge) - luma(l.Card)); d < 50 {
			t.Errorf("%v: the edge is %d from the card", c.page, d)
		}
		if d := dir * (luma(l.Muted) - luma(l.Card)); d < 400 {
			t.Errorf("%v: muted text is only %d from the card", c.page, d)
		}
	}
}

package style

import "image/color"

// The house look, first drawn for the Settings window (Cmd+,) and since
// 2026-12-17 the look of everything in godeep: a page, a sidebar a shade
// lighter, rounded cards with a thin edge, quiet buttons tinted with the
// accent. The compositor's menus and notices (kernel/wm) and the Gio apps
// (pkg/panel) both take their colors and measures from here, so there is
// one place to change them. docs/os/StyleSheets.md, "The house look".

// Measures, in dp.
const (
	CardRadius   = 8  // cards, menus, notices
	ButtonRadius = 6  // buttons, fields, chosen rows
	CardInset    = 12 // a card's contents from its edge
	PageInset    = 20 // a page's contents from the window's edge
	RowGap       = 6  // between cards
	SideWidth    = 190
)

// Colors every style has in common: what went wrong, right, or needs a look.
var (
	Bad  = color.NRGBA{R: 0xf7, G: 0x76, B: 0x8e, A: 0xff}
	Good = color.NRGBA{R: 0x9e, G: 0xce, B: 0x6a, A: 0xff}
	Warn = color.NRGBA{R: 0xe0, G: 0xaf, B: 0x68, A: 0xff}
)

// Look is the house look's colors for one style sheet.
type Look struct {
	Page, Side, Card, Edge color.NRGBA // surfaces, from back to front, and a card's edge
	Control                color.NRGBA // a switch's track, a field's edge
	Text, Muted            color.NRGBA // what it says, what that means
	Accent, OnAccent       color.NRGBA // the main button and its text
	Tint                   color.NRGBA // quiet buttons, the chosen row
}

// LookOf derives the look from a style's page, text and accent.
func LookOf(page, text, accent color.NRGBA) Look {
	page.A, text.A, accent.A = 0xff, 0xff, 0xff
	return Look{
		Page: page, Side: Lift(page, 10), Card: Lift(page, 10), Edge: Lift(page, 26), Control: Lift(page, 46),
		Text: text, Muted: Mix(text, page, 0.65),
		Accent: accent, OnAccent: page, Tint: Mix(accent, page, 0.25),
	}
}

// Lift moves a surface n steps towards the viewer: a dark one gets
// lighter, a light one darker, so it stands out from what is behind it.
func Lift(c color.NRGBA, n int) color.NRGBA {
	if int(c.R)+int(c.G)+int(c.B) > 3*0x80 {
		n = -n
	}
	f := func(v uint8) uint8 { return uint8(min(255, max(0, int(v)+n))) }
	return color.NRGBA{R: f(c.R), G: f(c.G), B: f(c.B), A: 0xff}
}

// Mix is t of a and the rest of b, opaque.
func Mix(a, b color.NRGBA, t float64) color.NRGBA {
	f := func(x, y uint8) uint8 { return uint8(float64(x)*t + float64(y)*(1-t) + 0.5) }
	return color.NRGBA{R: f(a.R, b.R), G: f(a.G, b.G), B: f(a.B, b.B), A: 0xff}
}

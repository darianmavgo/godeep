package theme

import (
	"image/color"

	"gioui.org/font/gofont"
	"gioui.org/text"
	"gioui.org/widget/material"
)

// Palette defines the Tokyo-Night-inspired dark color tokens for GoTable.
type Palette struct {
	Bg         color.NRGBA
	Surface    color.NRGBA
	SurfaceAlt color.NRGBA
	HeaderBg   color.NRGBA
	Border     color.NRGBA
	Accent     color.NRGBA
	Text       color.NRGBA
	TextMuted  color.NRGBA
	NullText   color.NRGBA
	BlobText   color.NRGBA
	NumText    color.NRGBA
	ErrorText  color.NRGBA
	SuccessBg  color.NRGBA
	SelectedBg color.NRGBA
}

// Theme wraps Gio's material.Theme with our custom Palette.
type Theme struct {
	*material.Theme
	Colors Palette
}

// NewDark creates the default dark Theme using Go's built-in font collection,
// set in Go Mono.
func NewDark() *Theme {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	th.Face = "Go Mono" // monospace, like the rest of godeep's UI

	p := Palette{
		Bg:         rgb(0x1a, 0x1b, 0x26),
		Surface:    rgb(0x24, 0x28, 0x3b),
		SurfaceAlt: rgb(0x1f, 0x23, 0x35),
		HeaderBg:   rgb(0x29, 0x2e, 0x42),
		Border:     rgb(0x3b, 0x42, 0x61),
		Accent:     rgb(0x7a, 0xa2, 0xf7),
		Text:       rgb(0xc0, 0xca, 0xf5),
		TextMuted:  rgb(0x78, 0x7c, 0x99),
		NullText:   rgb(0x56, 0x5f, 0x89),
		BlobText:   rgb(0xbb, 0x9a, 0xf7),
		NumText:    rgb(0xff, 0x9e, 0x64),
		ErrorText:  rgb(0xf7, 0x76, 0x8e),
		SuccessBg:  rgb(0x2e, 0x4b, 0x3e),
		SelectedBg: rgb(0x2e, 0x3c, 0x64),
	}

	th.Palette.Bg = p.Bg
	th.Palette.Fg = p.Text
	th.Palette.ContrastBg = p.Accent
	th.Palette.ContrastFg = rgb(0x15, 0x16, 0x1e)

	return &Theme{
		Theme:  th,
		Colors: p,
	}
}

func rgb(r, g, b uint8) color.NRGBA {
	return color.NRGBA{R: r, G: g, B: b, A: 0xff}
}

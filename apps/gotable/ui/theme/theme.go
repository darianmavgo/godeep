package theme

import (
	"image/color"

	"gioui.org/widget/material"

	"godeep/kernel/style"
	"godeep/pkg/panel"
)

// Palette defines the color tokens for GoTable.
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

// NewDark is the house look (pkg/panel) in the colors of godeep's default
// style, kernel/wm/styles/godeep.gss: charcoal, the gopher's blue-green.
func NewDark() *Theme {
	th := panel.Theme(rgb(0x2b, 0x2d, 0x31), rgb(0x00, 0xbc, 0xd7), rgb(0x00, 0xbc, 0xd7), nil, nil)
	l := panel.Look(th)
	return &Theme{Theme: th, Colors: Palette{
		Bg:         l.Page,
		Surface:    l.Card,
		SurfaceAlt: style.Lift(l.Page, 5),
		HeaderBg:   l.Edge,
		Border:     l.Control,
		Accent:     l.Accent,
		Text:       l.Text,
		TextMuted:  l.Muted,
		NullText:   style.Mix(l.Text, l.Page, 0.4),
		BlobText:   rgb(0xbb, 0x9a, 0xf7),
		NumText:    rgb(0xff, 0x9e, 0x64),
		ErrorText:  style.Bad,
		SuccessBg:  style.Mix(style.Good, l.Page, 0.2),
		SelectedBg: l.Tint,
	}}
}

func rgb(r, g, b uint8) color.NRGBA {
	return color.NRGBA{R: r, G: g, B: b, A: 0xff}
}

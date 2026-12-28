// Package panel is the Gio kit every godeep window is made of: the look of
// the Settings window (a sidebar, a bold title, rounded cards, quiet
// buttons, monospaced text), in the colors of the desktop's style. The
// numbers and colors themselves are kernel/style's (look.go), which the
// compositor's menus use too. A new app takes its pieces from here and
// draws no cards, buttons or grays of its own.
package panel

import (
	"image"
	"image/color"
	"slices"
	"strings"
	"sync"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	kfont "godeep/kernel/font"
	"godeep/kernel/style"
	"github.com/darianmavgo/gomium/web/raster/roboto"
	"github.com/darianmavgo/puremedia/woff2"
)

// builtin is godeep's own font as Gio faces, with Roboto for the browser's
// window and Go's behind them.
var builtin = sync.OnceValue(func() []font.FontFace {
	return slices.Concat(faces(kfont.DefaultTTF()), faces(roboto.TTF), packed(roboto.Medium, font.Medium), packed(roboto.Bold, font.Bold), gofont.Collection())
})

// packed is a WOFF2 file of Roboto as its face of that weight.
func packed(b []byte, weight font.Weight) []font.FontFace {
	ttf, err := woff2.Decode(b)
	if err != nil {
		return nil
	}
	out := faces(ttf)
	for i := range out {
		out[i].Font = font.Font{Typeface: "Roboto", Weight: weight}
	}
	return out
}

// faces parses a family's files; what doesn't parse is left out.
func faces(files ...[]byte) []font.FontFace {
	var out []font.FontFace
	for _, b := range files {
		if len(b) == 0 {
			continue
		}
		if f, err := opentype.ParseCollection(b); err == nil {
			out = append(out, f...)
		}
	}
	return out
}

// Theme is a Material theme in a style's colors, set in its terminal font
// (regular and bold files; nil: godeep's own, JetBrains Mono).
func Theme(page, fg, accent color.NRGBA, regular, bold []byte) *material.Theme {
	th := material.NewTheme()
	own := faces(regular, bold)
	all := append(own[:len(own):len(own)], builtin()...)
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(all))
	th.Face = all[0].Font.Typeface
	ApplyPalette(th, page, fg, accent)
	return th
}

// ApplyPalette updates th's colors in place to match a style's page, text and
// accent colors. Call on the window's frame goroutine.
func ApplyPalette(th *material.Theme, page, fg, accent color.NRGBA) {
	l := style.LookOf(page, fg, accent)
	th.Palette = material.Palette{Bg: l.Page, Fg: l.Text, ContrastBg: l.Accent, ContrastFg: l.OnAccent}
}

// Look is the colors of th.
func Look(th *material.Theme) style.Look { return style.LookOf(th.Bg, th.Fg, th.ContrastBg) }

// Muted is the color of explanations and details.
func Muted(th *material.Theme) color.NRGBA { return Look(th).Muted }

// Tint is the background of a chosen row and of a quiet button.
func Tint(th *material.Theme) color.NRGBA { return Look(th).Tint }

// Rounded fills a rounded box.
func Rounded(gtx layout.Context, r image.Rectangle, rad unit.Dp, c color.NRGBA) {
	paint.FillShape(gtx.Ops, c, clip.UniformRRect(r, gtx.Dp(rad)).Op(gtx.Ops))
}

// Card is a rounded card around w, as wide as there is room.
func Card(gtx layout.Context, th *material.Theme, w layout.Widget) layout.Dimensions {
	return CardEdge(gtx, th, Look(th).Edge, w)
}

// CardEdge is a card whose edge says something: connected, in question.
func CardEdge(gtx layout.Context, th *material.Theme, edge color.NRGBA, w layout.Widget) layout.Dimensions {
	return Frame(gtx, th, edge, style.CardInset, w)
}

// Frame is a card with its contents inset from the edge.
func Frame(gtx layout.Context, th *material.Theme, edge color.NRGBA, inset unit.Dp, w layout.Widget) layout.Dimensions {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	rec := op.Record(gtx.Ops)
	d := layout.UniformInset(inset).Layout(gtx, w)
	call := rec.Stop()
	box := image.Rectangle{Max: d.Size}
	Rounded(gtx, box, style.CardRadius, edge)
	line := max(1, gtx.Dp(1))
	Rounded(gtx, box.Inset(line), style.CardRadius-1, Look(th).Card)
	defer clip.UniformRRect(box.Inset(line), gtx.Dp(style.CardRadius-1)).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
	return d
}

// Sidebar is the strip at a window's left, width wide, with w on it.
func Sidebar(gtx layout.Context, th *material.Theme, width unit.Dp, w layout.Widget) layout.Dimensions {
	sz := image.Pt(min(gtx.Dp(width), gtx.Constraints.Max.X), gtx.Constraints.Max.Y)
	gtx.Constraints = layout.Exact(sz)
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, Look(th).Side)
	w(gtx)
	return layout.Dimensions{Size: sz}
}

// Mark tints r: the chosen row.
func Mark(gtx layout.Context, th *material.Theme, r image.Rectangle) {
	Rounded(gtx, r.Inset(gtx.Dp(2)), style.ButtonRadius, Tint(th))
}

// Row is a full-width row that can be clicked: tinted when chosen, a shade
// lighter under the pointer.
func Row(gtx layout.Context, th *material.Theme, b *widget.Clickable, chosen bool, w layout.Widget) layout.Dimensions {
	return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		rec := op.Record(gtx.Ops)
		d := layout.Inset{Top: 5, Bottom: 5, Left: 12, Right: 12}.Layout(gtx, w)
		call := rec.Stop()
		r := image.Rectangle{Max: d.Size}
		switch {
		case chosen:
			Mark(gtx, th, r)
		case b.Hovered():
			Rounded(gtx, r.Inset(gtx.Dp(2)), style.ButtonRadius, Look(th).Edge)
		}
		call.Add(gtx.Ops)
		return d
	})
}

// Line is one line of text.
func Line(th *material.Theme, sp unit.Sp, s string, c color.NRGBA) layout.Widget {
	l := material.Label(th, sp, s)
	l.Color, l.MaxLines = c, 1
	return l.Layout
}

// Title is a page's title.
func Title(th *material.Theme, s string) layout.Widget {
	l := material.H6(th, s)
	l.Font.Weight, l.MaxLines = font.Bold, 1
	return l.Layout
}

// Head is a section's title, above its cards.
func Head(th *material.Theme, s string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := material.Label(th, 12, strings.ToUpper(s))
		l.Color, l.Font.Weight = Muted(th), font.Bold
		return layout.Inset{Top: 14, Bottom: 6}.Layout(gtx, l.Layout)
	}
}

// Note is an explanation under the cards it is about.
func Note(th *material.Theme, s string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := material.Label(th, 12, s)
		l.Color = Muted(th)
		return layout.Inset{Top: 4, Bottom: 8, Left: 2}.Layout(gtx, l.Layout)
	}
}

// Button is a quiet button, in the accent's tint.
func Button(th *material.Theme, b *widget.Clickable, label string) layout.Widget {
	l := Look(th)
	return ButtonIn(th, b, label, l.Tint, l.Text)
}

// Primary is the button for what the window is for, filled with the accent.
func Primary(th *material.Theme, b *widget.Clickable, label string) layout.Widget {
	l := Look(th)
	return ButtonIn(th, b, label, l.Accent, l.OnAccent)
}

// Danger is the button that takes something away.
func Danger(th *material.Theme, b *widget.Clickable, label string) layout.Widget {
	return ButtonIn(th, b, label, style.Mix(style.Bad, th.Bg, 0.2), style.Bad)
}

// ButtonIn is a button in colors that say something else.
func ButtonIn(th *material.Theme, b *widget.Clickable, label string, bg, fg color.NRGBA) layout.Widget {
	s := material.Button(th, b, label)
	s.TextSize, s.CornerRadius = 12, style.ButtonRadius
	s.Inset = layout.Inset{Top: 5, Bottom: 5, Left: 10, Right: 10}
	s.Background, s.Color = bg, fg
	return s.Layout
}

// Field is a text field in its frame, the accent around it while typed in.
func Field(gtx layout.Context, th *material.Theme, e *widget.Editor, hint string) layout.Dimensions {
	l := Look(th)
	edge := l.Control
	if gtx.Focused(e) {
		edge = l.Accent
	}
	return widget.Border{Color: edge, CornerRadius: style.ButtonRadius, Width: 1}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: 6, Bottom: 6, Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			s := material.Editor(th, e, hint)
			s.TextSize, s.HintColor = 13, l.Muted
			return s.Layout(gtx)
		})
	})
}

// Switch is an on/off switch.
func Switch(th *material.Theme, b *widget.Bool, name string) layout.Widget {
	l := Look(th)
	s := material.Switch(th, b, name)
	s.Color.Enabled, s.Color.Disabled, s.Color.Track = l.Accent, l.Muted, l.Control
	return s.Layout
}

// Dot is a small round sign of a state.
func Dot(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	d := gtx.Dp(10)
	Rounded(gtx, image.Rect(0, 0, d, d), 5, c)
	return layout.Dimensions{Size: image.Pt(d, d)}
}

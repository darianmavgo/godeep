package panel

import (
	"image"
	"image/color"

	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// Sheet draws a macOS-style window-attached modal sheet over the full window
// area with a subtle dimmed scrim, bold title, wrapped body, Cancel button,
// and Primary (or Danger) confirm button.
func Sheet(gtx layout.Context, th *material.Theme, title, body string, cancelB, okB *widget.Clickable, cancelLabel, okLabel string, danger bool) layout.Dimensions {
	l := Look(th)
	sz := gtx.Constraints.Max
	paint.Fill(gtx.Ops, color.NRGBA{0, 0, 0, 110})

	maxW := min(gtx.Dp(380), max(220, sz.X-gtx.Dp(40)))
	layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: 24, Left: 20, Right: 20}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = min(maxW, gtx.Constraints.Max.X)
			gtx.Constraints.Max.X = maxW
			return CardEdge(gtx, th, l.Accent, func(gtx layout.Context) layout.Dimensions {
				confirm := Primary(th, okB, okLabel)
				if danger {
					confirm = Danger(th, okB, okLabel)
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(Title(th, title)),
					layout.Rigid(layout.Spacer{Height: 6}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th, 13, body)
						lbl.Color = l.Muted
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: 14}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, layout.Spacer{}.Layout),
							layout.Rigid(Button(th, cancelB, cancelLabel)),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Rigid(confirm),
						)
					}),
				)
			})
		})
	})
	_ = image.Point{}
	return layout.Dimensions{Size: sz}
}

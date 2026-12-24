package gomiumgio

import (
	"errors"
	"image"
	"image/color"
	"runtime"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// A page's script may run as long as it likes. When a click or a key has waited
// for one for a while, the window asks what to do, as Chromium does.

// hungAfter is how long that is (Chromium's kHungRendererDelay).
var hungAfter = 15 * time.Second

// errHung is what a tab shows after its page was ended for that.
var errHung = errors.New("RESULT_CODE_HUNG")

type hungPage struct {
	since             time.Time // when the page was given what it hasn't taken yet
	exit, wait, again widget.Clickable
	block             bool // the tag of the area that keeps clicks from the page
}

// waits notes that the page has been given an event while it is away.
func (w *Tab) waits(gtx layout.Context) {
	if a := w.web.away; a != nil && w.dialog() == nil && w.hung.since.IsZero() {
		w.hung.since = gtx.Now
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(hungAfter)})
	}
}

// unresponsive reports whether the window asks about the page now.
func (w *Tab) unresponsive(now time.Time) bool {
	if w.web.away == nil {
		w.hung.since = time.Time{}
	}
	return !w.hung.since.IsZero() && now.Sub(w.hung.since) >= hungAfter
}

// exitPage ends the page and its scripts.
func (w *Tab) exitPage() {
	if w.leave != nil { // there is a load of another
		w.leavePage()
	} else {
		w.cancel()
	}
	w.web.reset()
	w.find.reset()
	w.err = errHung
}

// hungDialog asks about a page that is unresponsive.
func (w *Tab) hungDialog(gtx layout.Context) {
	if w.hung.exit.Clicked(gtx) {
		w.exitPage()
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	if w.hung.wait.Clicked(gtx) {
		w.hung.since = gtx.Now
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(hungAfter)})
	}
	if !w.unresponsive(gtx.Now) {
		return
	}
	exit := "Exit page"
	if runtime.GOOS == "darwin" || runtime.GOOS == "godeep" {
		exit = "Exit Page"
	}
	gtx.Constraints.Min = image.Point{}
	layout.Inset{Top: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.N.Layout(full(gtx), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
			rec := op.Record(gtx.Ops)
			d := layout.UniformInset(20).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return w.text(gtx, "Page Unresponsive", prose, 16, w.pal.ink, font.Bold)
					}),
					layout.Rigid(layout.Spacer{Height: 8}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := material.Label(w.th, 13, "You can wait for it to become responsive or exit the page.")
						l.Font, l.Color = prose, w.pal.ink
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: 8}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return w.text(gtx, w.title(), prose, 13, w.pal.dim, font.Normal)
					}),
					layout.Rigid(layout.Spacer{Height: 16}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
							layout.Rigid(w.dialogButton(&w.hung.exit, exit, false)),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Rigid(w.dialogButton(&w.hung.wait, "Wait", true)),
						)
					}),
				)
			})
			call := rec.Stop()
			w.rounded(gtx, d.Size.Add(image.Pt(2, 2)), w.pal.rule)
			defer op.Offset(image.Pt(1, 1)).Push(gtx.Ops).Pop()
			w.rounded(gtx, d.Size, w.pal.page)
			area := clip.Rect{Max: d.Size}.Push(gtx.Ops)
			event.Op(gtx.Ops, &w.hung.block)
			area.Pop()
			for {
				if _, ok := gtx.Event(pointer.Filter{Target: &w.hung.block, Kinds: pointer.Press | pointer.Release}); !ok {
					break
				}
			}
			call.Add(gtx.Ops)
			return d
		})
	})
}

func full(gtx layout.Context) layout.Context {
	gtx.Constraints.Min = gtx.Constraints.Max
	return gtx
}

func (w *Tab) dialogButton(c *widget.Clickable, label string, main bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		b := material.Button(w.th, c, label)
		b.Font, b.TextSize, b.CornerRadius = prose, 13, 16
		b.Inset = layout.Inset{Top: 8, Bottom: 8, Left: 16, Right: 16}
		b.Background, b.Color = w.pal.accent, w.pal.page
		if !main {
			b.Background, b.Color = withAlpha(w.pal.accent, 0x22), w.pal.accent
		}
		return b.Layout(gtx)
	}
}

// awSnap is what is there instead of a page that was ended.
func (w *Tab) awSnap(gtx layout.Context, code string) {
	if w.hung.again.Clicked(gtx) {
		w.reload()
	}
	line := func(s string, size unit.Sp, col color.NRGBA, wt font.Weight) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Label(w.th, size, s)
				l.Font, l.Color = prose, col
				l.Font.Weight = wt
				return l.Layout(gtx)
			})
		})
	}
	layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(560))
		gtx.Constraints.Min = image.Point{}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			line("Aw, Snap!", 24, w.pal.ink, font.Normal),
			line("Something went wrong while displaying this webpage.", 14, w.pal.dim, font.Normal),
			line("Error code: "+code, 12, w.pal.dim, font.Normal),
			layout.Rigid(w.dialogButton(&w.hung.again, "Reload", true)),
		)
	})
}

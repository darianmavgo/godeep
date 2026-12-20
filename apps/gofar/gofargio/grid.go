package gofargio

import (
	"fmt"
	"image"
	"image/color"
	"time"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"godeep/apps/gofar"
)

// gridView is sqlswift's grid: a gutter of row numbers, a header that
// sorts on a click, zebra rows, monospace cells.
func (w *Tab) gridView(gtx layout.Context, g *gofar.Grid) {
	if len(g.Columns) == 0 {
		w.message(gtx, "No rows", g.Banquet.String())
		return
	}
	if len(w.colW) != len(g.Columns) {
		w.colW = measureColumns(g)
	}
	if len(w.colClicks) < len(g.Columns) {
		w.colClicks = make([]widget.Clickable, len(g.Columns))
	}
	for i := range g.Columns {
		if w.colClicks[i].Clicked(gtx) {
			b := g.Banquet
			switch {
			case b.Sort == g.Columns[i] && !b.Desc:
				b.Desc = true
			case b.Sort == g.Columns[i]:
				b.Sort, b.Desc = "", false
			default:
				b.Sort, b.Desc = g.Columns[i], false
			}
			w.navigate(b.String(), true)
		}
	}
	rh := gtx.Dp(rowH)
	gw := gtx.Dp(gutterW)
	total := gtx.Constraints.Max
	w.gridHeader(gtx, g, rh, gw)
	hline(gtx, w.pal.ruleStrong, rh, total.X)

	st := op.Offset(image.Pt(0, rh+1)).Push(gtx.Ops)
	gtx.Constraints = layout.Exact(image.Pt(total.X, max(0, total.Y-rh-1)))
	w.gridList.Layout(gtx, len(g.Rows), func(gtx layout.Context, i int) layout.Dimensions {
		sz := image.Pt(total.X, rh)
		if i%2 == 1 {
			fill(gtx, withAlpha(w.pal.head, 0x73), sz)
		}
		fill(gtx, w.pal.head, image.Pt(gw, rh))
		vline(gtx, w.pal.rule, gw, rh)
		w.cellText(gtx, image.Pt(0, 0), gw-gtx.Dp(cellPadX), fmt.Sprint(g.Banquet.Start+i+1), w.pal.dim, true)
		x := gw
		for c, cell := range g.Rows[i] {
			cw := gtx.Dp(unit.Dp(w.colW[c]))
			col := w.pal.ink
			if cell.Null || cell.Blob {
				col = w.pal.dim
			}
			w.cellText(gtx, image.Pt(x, 0), cw, cell.Text, col, isNumber(cell.Text))
			x += cw
			vline(gtx, w.pal.rule, x-1, rh)
		}
		hline(gtx, w.pal.rule, rh-1, total.X)
		return layout.Dimensions{Size: sz}
	})
	st.Pop()
}

func (w *Tab) gridHeader(gtx layout.Context, g *gofar.Grid, rh, gw int) {
	fill(gtx, w.pal.head, image.Pt(gtx.Constraints.Max.X, rh))
	w.cellText(gtx, image.Pt(0, 0), gw-gtx.Dp(cellPadX), "#", w.pal.dim, true)
	x := gw
	for i, name := range g.Columns {
		cw := gtx.Dp(unit.Dp(w.colW[i]))
		label := name
		if g.Banquet.Sort == name {
			if g.Banquet.Desc {
				label += " ↓"
			} else {
				label += " ↑"
			}
		}
		st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		c := &w.colClicks[i]
		c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			sz := image.Pt(cw, rh)
			pointer.CursorPointer.Add(gtx.Ops)
			if c.Hovered() {
				fill(gtx, withAlpha(w.pal.ink, 0x10), sz)
			}
			return layout.Dimensions{Size: sz}
		})
		w.cellTextBold(gtx, image.Pt(0, 0), cw, label)
		st.Pop()
		x += cw
		vline(gtx, w.pal.rule, x-1, rh)
	}
}

// cellText draws s in a cell at at, width cw, clipped; right-aligned
// numbers, as sqlswift does.
func (w *Tab) cellText(gtx layout.Context, at image.Point, cw int, s string, col color.NRGBA, right bool) {
	pad := gtx.Dp(cellPadX)
	rh := gtx.Dp(rowH)
	defer clip.Rect{Min: at, Max: at.Add(image.Pt(cw, rh))}.Push(gtx.Ops).Pop()
	m := op.Record(gtx.Ops)
	lgtx := gtx
	lgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, rh)}
	d := w.text(lgtx, s, mono, 12.5, col, font.Normal)
	call := m.Stop()
	x := at.X + pad
	if right {
		x = at.X + cw - pad - d.Size.X
	}
	defer op.Offset(image.Pt(max(at.X+pad/2, x), at.Y+(rh-d.Size.Y)/2)).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

func (w *Tab) cellTextBold(gtx layout.Context, at image.Point, cw int, s string) {
	pad := gtx.Dp(cellPadX)
	rh := gtx.Dp(rowH)
	defer clip.Rect{Min: at, Max: at.Add(image.Pt(cw, rh))}.Push(gtx.Ops).Pop()
	m := op.Record(gtx.Ops)
	lgtx := gtx
	lgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, rh)}
	d := w.text(lgtx, s, sans, 13, w.pal.ink, font.Bold)
	call := m.Stop()
	defer op.Offset(image.Pt(at.X+max(pad/2, cw-pad-d.Size.X), at.Y+(rh-d.Size.Y)/2)).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

// measureColumns sizes each column to its longest value (in dp, mono at
// 12.5 sp is about 7.5 dp a character), clamped to sqlswift's 56..460.
func measureColumns(g *gofar.Grid) []int {
	ws := make([]int, len(g.Columns))
	for i, c := range g.Columns {
		n := utf8.RuneCountInString(c) + 2
		for _, r := range g.Rows {
			if i < len(r) {
				n = max(n, utf8.RuneCountInString(r[i].Text))
			}
		}
		ws[i] = min(int(colMaxW), max(int(colMinW), n*15/2+2*int(cellPadX)))
	}
	return ws
}

func isNumber(s string) bool {
	if s == "" {
		return false
	}
	dot := false
	for i, r := range s {
		switch {
		case r >= '0' && r <= '9':
		case r == '-' && i == 0:
		case r == '.' && !dot:
			dot = true
		default:
			return false
		}
	}
	return true
}

// ---- the status bar

func (w *Tab) statusBar(gtx layout.Context) layout.Dimensions {
	h := gtx.Dp(statusH)
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
	fill(gtx, w.pal.head, gtx.Constraints.Max)
	hline(gtx, w.pal.rule, 0, gtx.Constraints.Max.X)
	return layout.Inset{Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(w.timingBadge),
			layout.Rigid(gap(10)),
			layout.Rigid(w.pager),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					s := w.hover
					if s == "" {
						if w.web.page != nil {
							s = w.web.page.URL
						} else if w.doc != nil {
							s = w.doc.Target
						}
					}
					return w.text(gtx, s, mono, 11, w.pal.dim, font.Normal)
				})
			}),
			layout.Rigid(gap(12)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				engine := fmt.Sprintf("gofar · %d layers", gofar.MaxLayers)
				if w.web.page != nil {
					engine = "gofar · blink + quickjs"
				} else if w.doc != nil && w.doc.Grid != nil {
					engine = "gofar · banquet"
				}
				return w.text(gtx, engine, mono, 11, w.pal.dim, font.Normal)
			}),
		)
	})
}

func (w *Tab) timingBadge(gtx layout.Context) layout.Dimensions {
	s := ""
	switch {
	case w.loading:
		s = "loading " + ms(time.Since(w.started))
	case w.web.page != nil:
		s = ms(w.took)
		s += fmt.Sprintf(" · %d imgs · js %d", len(w.web.page.Replaced), w.web.page.ScriptsRun)
		_, consoleErrs, netErrs := w.web.page.TelemetrySummary()
		if consoleErrs > 0 {
			s += fmt.Sprintf(" · %d err", consoleErrs)
		}
		if netErrs > 0 {
			s += fmt.Sprintf(" · %d net err", netErrs)
		}
	case w.doc != nil || w.err != nil:
		s = ms(w.took)
		if w.doc != nil && w.doc.Kind == gofar.KindHTML {
			s += fmt.Sprintf(" · %d images", len(w.images))
			if js := w.doc.Scripts; js != nil {
				s += fmt.Sprintf(" · js %d", js.Ran)
				if n := len(js.Errors); n > 0 {
					s += fmt.Sprintf(", %d errors", n)
				}
			}
		}
	default:
		return layout.Dimensions{}
	}
	return w.text(gtx, s, mono, 11, w.pal.accent, font.Normal)
}

// pager pages a grid through its Banquet slice.
func (w *Tab) pager(gtx layout.Context) layout.Dimensions {
	g := w.grid()
	if g == nil {
		return layout.Dimensions{}
	}
	b := g.Banquet
	end := min(int64(b.Limit()), g.Total)
	label := fmt.Sprintf("%s–%s / %s", thousands(int64(min(int64(b.Start+1), end))), thousands(end), thousands(g.Total))
	arrow := func(c *widget.Clickable, s string, on bool) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			col := w.pal.dim
			if !on {
				col = withAlpha(col, 0x50)
			}
			return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: 4, Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return w.text(gtx, s, sans, 12, col, font.Normal)
				})
			})
		}
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(arrow(&w.prevBtn, "‹", b.Start > 0)),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return w.text(gtx, label, mono, 11, w.pal.ink, font.Normal)
		}),
		layout.Rigid(arrow(&w.nextBtn, "›", int64(b.Limit()) < g.Total)),
	)
}

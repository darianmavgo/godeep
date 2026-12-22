package grid

import (
	"image"
	"image/color"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/apps/gotable/query"
	"godeep/apps/gotable/ui/theme"
)

// Grid is a virtualized 2D data grid for SQLite query results.
type Grid struct {
	rowList     widget.List
	colClicks   []widget.Clickable
	SortCol     string
	SortDesc    bool
	ColWidth    unit.Dp
	RowHeight   unit.Dp
	SelectedRow int
	rowClicks   []widget.Clickable
}

// New creates a Grid with sensible defaults.
func New() *Grid {
	g := &Grid{
		ColWidth:    unit.Dp(170),
		RowHeight:   unit.Dp(28),
		SelectedRow: -1,
	}
	g.rowList.Axis = layout.Vertical
	return g
}

// Event is emitted when the user clicks a column header to sort.
type SortEvent struct {
	Column string
	Desc   bool
}

// Layout renders the sticky header and virtualized rows.
func (g *Grid) Layout(gtx layout.Context, th *theme.Theme, res *query.Result) (layout.Dimensions, *SortEvent) {
	if res == nil || !res.HasRows || len(res.Columns) == 0 {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Theme, "No rows to display")
			lbl.Color = th.Colors.TextMuted
			return lbl.Layout(gtx)
		}), nil
	}

	if len(g.colClicks) != len(res.Columns) {
		g.colClicks = make([]widget.Clickable, len(res.Columns))
	}
	if len(g.rowClicks) != len(res.Rows) {
		g.rowClicks = make([]widget.Clickable, len(res.Rows))
	}

	var sortEvt *SortEvent
	for i, col := range res.Columns {
		if g.colClicks[i].Clicked(gtx) {
			if g.SortCol == col {
				g.SortDesc = !g.SortDesc
			} else {
				g.SortCol = col
				g.SortDesc = false
			}
			sortEvt = &SortEvent{Column: g.SortCol, Desc: g.SortDesc}
		}
	}

	colPx := gtx.Dp(g.ColWidth)
	rowPx := gtx.Dp(g.RowHeight)

	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// Sticky Header Row
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return paintRect(gtx, th.Colors.HeaderBg, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = rowPx
				gtx.Constraints.Max.Y = rowPx
				children := make([]layout.FlexChild, len(res.Columns))
				for i, col := range res.Columns {
					i, col := i, col
					title := col
					if g.SortCol == col {
						if g.SortDesc {
							title += " ▼"
						} else {
							title += " ▲"
						}
					}
					children[i] = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = colPx
						gtx.Constraints.Max.X = colPx
						return g.colClicks[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									lbl := material.Body2(th.Theme, title)
									lbl.Color = th.Colors.Accent
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								})
							})
						})
					})
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
			})
		}),
		// Virtualized Data Rows
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return material.List(th.Theme, &g.rowList).Layout(gtx, len(res.Rows), func(gtx layout.Context, rowIdx int) layout.Dimensions {
				if g.rowClicks[rowIdx].Clicked(gtx) {
					g.SelectedRow = rowIdx
				}
				bg := th.Colors.Bg
				if rowIdx%2 == 1 {
					bg = th.Colors.SurfaceAlt
				}
				if rowIdx == g.SelectedRow {
					bg = th.Colors.SelectedBg
				}
				row := res.Rows[rowIdx]
				return g.rowClicks[rowIdx].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return paintRect(gtx, bg, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.Y = rowPx
						gtx.Constraints.Max.Y = rowPx
						children := make([]layout.FlexChild, len(row))
						for cIdx, cell := range row {
							cell := cell
							children[cIdx] = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								gtx.Constraints.Min.X = colPx
								gtx.Constraints.Max.X = colPx
								return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Body2(th.Theme, cell.Text)
										lbl.MaxLines = 1
										switch cell.Kind {
										case query.KindNull:
											lbl.Color = th.Colors.NullText
										case query.KindBlob:
											lbl.Color = th.Colors.BlobText
										case query.KindInt, query.KindFloat:
											lbl.Color = th.Colors.NumText
										default:
											lbl.Color = th.Colors.Text
										}
										return lbl.Layout(gtx)
									})
								})
							})
						}
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
					})
				})
			})
		}),
	)

	return dims, sortEvt
}

func paintRect(gtx layout.Context, col color.NRGBA, w layout.Widget) layout.Dimensions {
	m := op.Record(gtx.Ops)
	dims := w(gtx)
	call := m.Stop()

	r := image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, dims.Size.Y)}
	stack := clip.Rect(r).Push(gtx.Ops)
	paint.Fill(gtx.Ops, col)
	stack.Pop()

	call.Add(gtx.Ops)
	return dims
}

// Package sqlitergio is Sqliter's window: the address of what is shown (a
// Banquet URL), the file's tables and views on the left, and the rows.
// One goroutine (the window's) owns it.
package sqlitergio

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/apps/sqliter"
	"godeep/kernel/style"
	"godeep/pkg/panel"
)

// Sizes, from sqlswift's design tokens.
const (
	sideW    = unit.Dp(255)
	rowH     = unit.Dp(28)
	cellPadX = unit.Dp(10)
	gutterW  = unit.Dp(64)
	colMinW  = 56
	colMaxW  = 460
)

// Options are what the window needs from its host.
type Options struct {
	Open  func(ctx context.Context, target string) (*sqliter.Grid, error)
	Go    func(name string, fn func()) // starts fn on a goroutine accounted to the app
	Close func()
}

type loaded struct {
	seq  int
	at   int
	grid *sqliter.Grid
	err  error
}

// Window is the window's state.
type Window struct {
	th   *material.Theme
	c    style.Look
	opt  Options
	wake chan struct{}
	done chan loaded

	ctx    context.Context
	end    context.CancelFunc
	cancel context.CancelFunc // of the load under way
	seq    int

	history []string
	at      int
	loading bool
	grid    *sqliter.Grid
	err     error

	bar                           widget.Editor
	back, fwd, reload, prev, next widget.Clickable
	side                          widget.List
	rows                          widget.List
	picks                         map[string]*widget.Clickable
	cols                          []widget.Clickable
	colW                          []int
}

// New makes the window's state and starts reading target.
func New(th *material.Theme, opt Options, target string) *Window {
	w := &Window{th: th, c: panel.Look(th), opt: opt, wake: make(chan struct{}, 1), done: make(chan loaded, 1),
		at: -1, picks: map[string]*widget.Clickable{}}
	w.ctx, w.end = context.WithCancel(context.Background())
	w.bar.SingleLine, w.bar.Submit = true, true
	w.side.Axis, w.rows.Axis = layout.Vertical, layout.Vertical
	if target != "" {
		w.open(target)
	}
	return w
}

// Closed stops what the window still reads.
func (w *Window) Closed() { w.end() }

// Wake is sent to when there is something new to draw.
func (w *Window) Wake() <-chan struct{} { return w.wake }

// open shows target, after what was shown before in the history.
func (w *Window) open(target string) {
	if target = strings.TrimSpace(target); target == "" {
		return
	}
	w.history = append(w.history[:w.at+1], target)
	w.show(len(w.history) - 1)
}

func (w *Window) show(at int) {
	if at < 0 || at >= len(w.history) {
		return
	}
	if w.cancel != nil {
		w.cancel()
	}
	ctx, cancel := context.WithCancel(w.ctx)
	w.at, w.cancel, w.loading = at, cancel, true
	w.seq++
	seq, target := w.seq, w.history[at]
	w.bar.SetText(target)
	w.opt.Go("sqliter-load", func() {
		g, err := w.opt.Open(ctx, target)
		select {
		case w.done <- loaded{seq, at, g, err}:
		case <-ctx.Done():
			return
		}
		select {
		case w.wake <- struct{}{}:
		default:
		}
	})
}

func (w *Window) receive() {
	for {
		select {
		case l := <-w.done:
			if l.seq != w.seq {
				continue
			}
			w.loading, w.err = false, l.err
			if l.err != nil {
				w.grid = nil
				continue
			}
			w.grid = l.grid
			w.cols, w.colW = make([]widget.Clickable, len(l.grid.Columns)), measure(l.grid)
			w.rows.Position = layout.Position{}
			w.history[l.at] = l.grid.Banquet.String()
			w.bar.SetText(w.history[l.at])
		default:
			return
		}
	}
}

// Frame lays out one frame.
func (w *Window) Frame(gtx layout.Context) {
	w.receive()
	w.events(gtx)
	paint.Fill(gtx.Ops, w.c.Page)
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(w.toolbar),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return panel.Sidebar(gtx, w.th, sideW, w.tables)
				}),
				layout.Flexed(1, w.content),
			)
		}),
		layout.Rigid(w.status),
	)
}

func (w *Window) events(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: "L", Required: key.ModShortcut}, key.Filter{Name: "R", Required: key.ModShortcut},
			key.Filter{Name: "[", Required: key.ModShortcut}, key.Filter{Name: "]", Required: key.ModShortcut},
			key.Filter{Name: "W", Required: key.ModShortcut})
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case "L":
			gtx.Execute(key.FocusCmd{Tag: &w.bar})
			w.bar.SetCaret(w.bar.Len(), 0)
		case "R":
			w.show(w.at)
		case "[":
			w.show(w.at - 1)
		case "]":
			w.show(w.at + 1)
		case "W":
			if w.opt.Close != nil {
				w.opt.Close()
			}
		}
	}
	for {
		ev, ok := w.bar.Update(gtx)
		if !ok {
			break
		}
		if s, ok := ev.(widget.SubmitEvent); ok {
			w.open(s.Text)
		}
	}
	if w.back.Clicked(gtx) {
		w.show(w.at - 1)
	}
	if w.fwd.Clicked(gtx) {
		w.show(w.at + 1)
	}
	if w.reload.Clicked(gtx) {
		w.show(w.at)
	}
	g := w.grid
	if g == nil {
		return
	}
	for _, t := range g.Tables {
		if w.pick(t.Name).Clicked(gtx) {
			w.open(sqliter.Banquet{Dataset: g.Banquet.Dataset, Table: t.Name}.String())
			return
		}
	}
	for i := range w.cols {
		if w.cols[i].Clicked(gtx) {
			w.open(g.Banquet.SortedBy(g.Columns[i]).String())
			return
		}
	}
	if w.prev.Clicked(gtx) && g.Banquet.Start > 0 {
		w.open(g.Banquet.Page(-1).String())
	} else if w.next.Clicked(gtx) && int64(g.Banquet.Limit()) < g.Total {
		w.open(g.Banquet.Page(1).String())
	}
}

func (w *Window) pick(name string) *widget.Clickable {
	c := w.picks[name]
	if c == nil {
		c = new(widget.Clickable)
		w.picks[name] = c
	}
	return c
}

func (w *Window) toolbar(gtx layout.Context) layout.Dimensions {
	button := func(c *widget.Clickable, s string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: 6}.Layout(gtx, panel.Button(w.th, c, s))
		})
	}
	return layout.UniformInset(8).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			button(&w.back, "‹"), button(&w.fwd, "›"), button(&w.reload, "Reload"),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return panel.Field(gtx, w.th, &w.bar, "file.db, file.db/table/-column[0:100]?column=value")
			}),
		)
	})
}

// tables are the file's tables, then its views.
func (w *Window) tables(gtx layout.Context) layout.Dimensions {
	g := w.grid
	if g == nil || len(g.Tables) == 0 {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	views := len(g.Tables)
	for i, t := range g.Tables {
		if t.View {
			views = i
			break
		}
	}
	return material.List(w.th, &w.side).Layout(gtx, len(g.Tables), func(gtx layout.Context, i int) layout.Dimensions {
		t := g.Tables[i]
		label := t.Name
		if t.Rows >= 0 {
			label = fmt.Sprintf("%s  %d", t.Name, t.Rows)
		}
		row := func(gtx layout.Context) layout.Dimensions {
			return panel.Row(gtx, w.th, w.pick(t.Name), t.Name == g.Banquet.Table, panel.Line(w.th, 13, label, w.c.Text))
		}
		head := ""
		switch {
		case i == views:
			head = "Views"
		case i == 0:
			head = "Tables"
		default:
			return row(gtx)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(panel.Head(w.th, head)), layout.Rigid(row))
	})
}

func (w *Window) content(gtx layout.Context) layout.Dimensions {
	size := gtx.Constraints.Max
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	say := func(title, detail string) {
		layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(panel.Title(w.th, title)), layout.Rigid(panel.Note(w.th, detail)))
		})
	}
	switch g := w.grid; {
	case w.err != nil:
		say("Could not open it", w.err.Error())
	case g == nil && w.loading:
		say("Reading…", w.bar.Text())
	case g == nil:
		say("Sqliter", "Type the path of a SQLite file above.")
	case len(g.Columns) == 0:
		say("No tables", g.Banquet.Dataset)
	default:
		w.table(gtx, g)
	}
	return layout.Dimensions{Size: size}
}

// table is the rows: their numbers, a header that sorts on a click, and
// every second row shaded.
func (w *Window) table(gtx layout.Context, g *sqliter.Grid) {
	rh, gw, total := gtx.Dp(rowH), gtx.Dp(gutterW), gtx.Constraints.Max
	fill(gtx, w.c.Side, image.Rect(0, 0, total.X, rh))
	w.cell(gtx, 0, gw, "#", w.c.Muted, true, font.Normal)
	x := gw
	for i, name := range g.Columns {
		label := name
		if g.Banquet.Sort == name {
			if g.Banquet.Desc {
				label += " ↓"
			} else {
				label += " ↑"
			}
		}
		cw := gtx.Dp(unit.Dp(w.colW[i]))
		c := &w.cols[i]
		st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			pointer.CursorPointer.Add(gtx.Ops)
			if c.Hovered() {
				fill(gtx, w.c.Control, image.Rect(0, 0, cw, rh))
			}
			return layout.Dimensions{Size: image.Pt(cw, rh)}
		})
		w.cell(gtx, 0, cw, label, w.c.Text, false, font.Bold)
		st.Pop()
		x += cw
	}
	fill(gtx, w.c.Control, image.Rect(0, rh-1, total.X, rh))

	defer op.Offset(image.Pt(0, rh)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(image.Pt(total.X, max(0, total.Y-rh)))
	material.List(w.th, &w.rows).Layout(gtx, len(g.Rows), func(gtx layout.Context, i int) layout.Dimensions {
		if i%2 == 1 {
			fill(gtx, w.c.Card, image.Rect(0, 0, total.X, rh))
		}
		w.cell(gtx, 0, gw, fmt.Sprint(g.Banquet.Start+i+1), w.c.Muted, true, font.Normal)
		x := gw
		for c, v := range g.Rows[i] {
			cw := gtx.Dp(unit.Dp(w.colW[c]))
			col := w.c.Text
			if v.Null || v.Blob {
				col = w.c.Muted
			}
			w.cell(gtx, x, cw, v.Text, col, v.Number, font.Normal)
			x += cw
			fill(gtx, w.c.Control, image.Rect(x-1, 0, x, rh))
		}
		return layout.Dimensions{Size: image.Pt(total.X, rh)}
	})
}

// cell draws s at x in a cell cw wide, clipped; numbers are on the right.
func (w *Window) cell(gtx layout.Context, x, cw int, s string, col color.NRGBA, right bool, weight font.Weight) {
	pad, rh := gtx.Dp(cellPadX), gtx.Dp(rowH)
	defer clip.Rect{Min: image.Pt(x, 0), Max: image.Pt(x+cw, rh)}.Push(gtx.Ops).Pop()
	m := op.Record(gtx.Ops)
	l := material.Label(w.th, 12.5, s)
	l.Color, l.MaxLines, l.Font.Weight = col, 1, weight
	lgtx := gtx
	lgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, rh)}
	d := l.Layout(lgtx)
	call := m.Stop()
	at := x + pad
	if right {
		at = max(x+pad/2, x+cw-pad-d.Size.X)
	}
	defer op.Offset(image.Pt(at, (rh-d.Size.Y)/2)).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

func (w *Window) status(gtx layout.Context) layout.Dimensions {
	g := w.grid
	if g == nil || len(g.Columns) == 0 {
		return layout.Dimensions{}
	}
	b := g.Banquet
	end := min(int64(b.Limit()), g.Total)
	s := fmt.Sprintf("rows %d to %d of %d   %.1f ms", min(int64(b.Start)+1, end), end, g.Total, float64(g.Took)/float64(time.Millisecond))
	if w.loading {
		s = "Reading…"
	}
	return layout.UniformInset(6).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(panel.Button(w.th, &w.prev, "Previous")),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(panel.Button(w.th, &w.next, "Next")),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Rigid(panel.Line(w.th, 12, s, w.c.Muted)),
		)
	})
}

// measure sizes each column to its longest value.
func measure(g *sqliter.Grid) []int {
	ws := make([]int, len(g.Columns))
	for i, c := range g.Columns {
		n := utf8.RuneCountInString(c) + 2
		for _, r := range g.Rows {
			n = max(n, utf8.RuneCountInString(r[i].Text))
		}
		ws[i] = min(colMaxW, max(colMinW, n*15/2+2*int(cellPadX)))
	}
	return ws
}

func fill(gtx layout.Context, c color.NRGBA, r image.Rectangle) {
	paint.FillShape(gtx.Ops, c, clip.Rect(r).Op())
}

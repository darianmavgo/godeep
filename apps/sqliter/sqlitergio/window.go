// Package sqlitergio is Sqliter's window: the address of what is shown (a
// Banquet URL), the file's tables and views on the left, and the rows.
// One goroutine (the window's) owns it.
package sqlitergio

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"io/fs"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/clipboard"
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
	Run   func(ctx context.Context, file, sql string, mode sqliter.Mode) (*sqliter.Grid, error)
	New   func(ctx context.Context, file string) error // makes an empty database
	Go    func(name string, fn func())                 // starts fn on a goroutine accounted to the app
	Close func()
}

type loaded struct {
	ran  bool // by Run
	seq  int
	at   int
	grid *sqliter.Grid
	err  error
}

// pane is a grid as it is shown.
type pane struct {
	grid   *sqliter.Grid
	err    error
	cols   []widget.Clickable // the headers
	colW   []int
	picks  []widget.Clickable // the rows
	picked int                // -1: none
	cell   int                // the column picked
	whole  widget.Editor      // the text of the cell picked
	copy   widget.Clickable
	shut   widget.Clickable
	rows   widget.List
	x      int // how far it is scrolled to the right
	pan    gesture.Scroll
	bar    widget.Scrollbar
}

func (p *pane) set(g *sqliter.Grid, err error) {
	*p = pane{grid: g, err: err, picked: -1}
	p.rows.Axis = layout.Vertical
	p.whole.ReadOnly = true
	if g != nil {
		p.cols, p.colW, p.picks = make([]widget.Clickable, len(g.Columns)), measure(g), make([]widget.Clickable, len(g.Rows))
	}
}

// maxShown is how much of a cell's text is laid out. Copy takes all of it.
const maxShown = 100_000

// pick shows the whole text of a cell.
func (p *pane) pick(row, col int) {
	p.picked, p.cell = row, col
	s := p.grid.Rows[row][col].Whole()
	if len(s) > maxShown {
		s = strings.ToValidUTF8(s[:maxShown], "")
	}
	p.whole.SetText(s)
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
	pane    // the table

	sql     bool // the statements and their result are shown, not the table
	result  pane
	runSeq  int
	running bool
	stop    context.CancelFunc // of the run under way

	bar                           widget.Editor
	back, fwd, reload, prev, next widget.Clickable
	side                          widget.List
	names                         map[string]*widget.Clickable
	filter, code                  widget.Editor
	apply, clear, run, showSQL    widget.Clickable
	readOnly                      widget.Bool
	make                          widget.Clickable
}

// New makes the window's state and starts reading target.
func New(th *material.Theme, opt Options, target string) *Window {
	w := &Window{th: th, c: panel.Look(th), opt: opt, wake: make(chan struct{}, 1), done: make(chan loaded, 2),
		at: -1, names: map[string]*widget.Clickable{}}
	w.ctx, w.end = context.WithCancel(context.Background())
	w.bar.SingleLine, w.bar.Submit = true, true
	w.filter.SingleLine, w.filter.Submit = true, true
	w.code.SetText("SELECT name, type FROM sqlite_schema ORDER BY type, name;")
	w.readOnly.Value = true
	w.side.Axis = layout.Vertical
	w.pane.set(nil, nil)
	w.result.set(nil, nil)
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
	if w.bar.Text() != target {
		w.bar.SetText(target)
	}
	w.load(ctx, func() loaded {
		g, err := w.opt.Open(ctx, target)
		return loaded{false, seq, at, g, err}
	})
}

// canMake reports whether the file asked for isn't there and could be made.
func (w *Window) canMake() bool {
	b, ok := sqliter.ParseBanquet(w.history[w.at])
	return ok && errors.Is(w.err, fs.ErrNotExist) && sqliter.IsFile(b.Dataset)
}

// makeNew makes the file asked for and opens it.
func (w *Window) makeNew() {
	b, _ := sqliter.ParseBanquet(w.history[w.at])
	w.seq++
	ctx, seq, at := w.ctx, w.seq, w.at
	w.load(ctx, func() loaded {
		err := w.opt.New(ctx, b.Dataset)
		var g *sqliter.Grid
		if err == nil {
			g, err = w.opt.Open(ctx, b.Dataset)
		}
		return loaded{false, seq, at, g, err}
	})
	w.loading = true
}

// runSQL runs the statements on the file shown.
func (w *Window) runSQL() {
	if w.running {
		w.stop()
		return
	}
	if w.grid == nil {
		return
	}
	ctx, cancel := context.WithCancel(w.ctx)
	w.stop, w.running = cancel, true
	w.runSeq++
	seq, file, sql, mode := w.runSeq, w.grid.Banquet.Dataset, w.code.Text(), sqliter.Write
	if w.readOnly.Value {
		mode = sqliter.Read
	}
	w.load(w.ctx, func() loaded {
		defer cancel()
		g, err := w.opt.Run(ctx, file, sql, mode)
		return loaded{true, seq, 0, g, err}
	})
}

// load has receive get what fn returns, unless ctx ends first.
func (w *Window) load(ctx context.Context, fn func() loaded) {
	w.opt.Go("sqliter-load", func() {
		l := fn()
		select {
		case w.done <- l:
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
			if l.ran {
				if l.seq == w.runSeq {
					w.running = false
					w.result.set(l.grid, l.err)
					if !w.readOnly.Value && w.at >= 0 {
						w.show(w.at) // the table may have changed
					}
				}
				continue
			}
			if l.seq != w.seq {
				continue
			}
			w.loading = false
			if w.pane.set(l.grid, l.err); l.err != nil {
				continue
			}
			if f := l.grid.Banquet.Filter; w.filter.Text() != f { // or the caret would go to the start
				w.filter.SetText(f)
			}
			w.history[l.at] = l.grid.Banquet.String()
			if to := w.history[l.at]; w.bar.Text() != to {
				w.bar.SetText(to)
			}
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
	if w.make.Clicked(gtx) && w.at >= 0 && !w.loading && w.canMake() {
		w.makeNew()
	}
	if w.showSQL.Clicked(gtx) {
		w.sql = !w.sql
	}
	if w.run.Clicked(gtx) {
		w.runSQL()
	}
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &w.code, Name: key.NameReturn, Required: key.ModShortcut},
			key.Filter{Focus: &w.code, Name: key.NameEnter, Required: key.ModShortcut})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press && !w.running {
			w.runSQL()
		}
	}
	filter := w.apply.Clicked(gtx)
	for {
		ev, ok := w.filter.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			filter = true
		}
	}
	if w.clear.Clicked(gtx) {
		w.filter.SetText("")
		filter = true
	}
	g := w.grid
	if g == nil {
		// A condition that is wrong leaves no table: go on from the address.
		if b, ok := sqliter.ParseBanquet(w.bar.Text()); filter && ok && w.err != nil {
			w.open(b.Filtered(w.filter.Text()).String())
		}
		return
	}
	if filter {
		w.open(g.Banquet.Filtered(w.filter.Text()).String())
		return
	}
	for _, t := range g.Tables {
		if w.name(t.Name).Clicked(gtx) {
			w.sql = false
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

func (w *Window) name(name string) *widget.Clickable {
	c := w.names[name]
	if c == nil {
		c = new(widget.Clickable)
		w.names[name] = c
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
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				b := panel.Button
				if w.sql {
					b = panel.Primary
				}
				return layout.Inset{Left: 6}.Layout(gtx, b(w.th, &w.showSQL, "SQL"))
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
			return panel.Row(gtx, w.th, w.name(t.Name), t.Name == g.Banquet.Table, panel.Line(w.th, 13, label, w.c.Text))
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
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: 12}.Layout(gtx, panel.Head(w.th, head))
		}), layout.Rigid(row))
	})
}

// content is the table under its filter, or the statements over their result.
func (w *Window) content(gtx layout.Context) layout.Dimensions {
	top, p := w.filterRow, &w.pane
	if w.sql {
		top, p = w.statements, &w.result
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(top),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return w.shown(gtx, p) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return w.wholeCell(gtx, p) }),
	)
}

// wholeCell shows the text of the cell picked, to read, select and copy.
func (w *Window) wholeCell(gtx layout.Context, p *pane) layout.Dimensions {
	if p.shut.Clicked(gtx) {
		p.picked = -1
	}
	if p.grid == nil || p.picked < 0 {
		return layout.Dimensions{}
	}
	c := p.grid.Rows[p.picked][p.cell]
	if p.copy.Clicked(gtx) {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(c.Whole()))})
	}
	title := p.grid.Columns[p.cell]
	if c.Cut {
		title += "   (only its start: the rows here have too much text)"
	} else if len(c.Whole()) > maxShown {
		title += "   (its start; Copy takes all of it)"
	}
	return layout.UniformInset(8).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, panel.Line(w.th, 13, title, w.c.Text)),
					layout.Rigid(panel.Button(w.th, &p.copy, "Copy")),
					layout.Rigid(layout.Spacer{Width: 6}.Layout), layout.Rigid(panel.Button(w.th, &p.shut, "Close")),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, min(gtx.Dp(110), gtx.Constraints.Max.Y)))
				return panel.Field(gtx, w.th, &p.whole, "")
			}),
		)
	})
}

func (w *Window) filterRow(gtx layout.Context) layout.Dimensions {
	if w.grid == nil && w.err == nil {
		return layout.Dimensions{}
	}
	return layout.Inset{Left: 8, Right: 8, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return panel.Field(gtx, w.th, &w.filter, "Only rows where, such as: id > 10 AND status = 'active'")
			}),
			layout.Rigid(layout.Spacer{Width: 6}.Layout), layout.Rigid(panel.Button(w.th, &w.apply, "Filter")),
			layout.Rigid(layout.Spacer{Width: 6}.Layout), layout.Rigid(panel.Button(w.th, &w.clear, "Clear")),
		)
	})
}

func (w *Window) statements(gtx layout.Context) layout.Dimensions {
	run := "Run"
	if w.running {
		run = "Stop"
	}
	return layout.Inset{Left: 8, Right: 8, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Max.Y = min(gtx.Dp(180), gtx.Constraints.Max.Y/2)
				gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
				return panel.Field(gtx, w.th, &w.code, "SQL statements")
			}),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(panel.Primary(w.th, &w.run, run)),
					layout.Rigid(layout.Spacer{Width: 12}.Layout),
					layout.Rigid(panel.Switch(w.th, &w.readOnly, "Read-only")),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(panel.Line(w.th, 13, "Read-only", w.c.Text)),
				)
			}),
		)
	})
}

func (w *Window) shown(gtx layout.Context, p *pane) layout.Dimensions {
	size := gtx.Constraints.Max
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	say := func(title, detail string) {
		layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(panel.Title(w.th, title)), layout.Rigid(panel.Note(w.th, detail)))
		})
	}
	switch g := p.grid; {
	case p.err != nil && w.sql:
		say("It didn't run", p.err.Error())
	case p.err != nil && w.canMake():
		layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(panel.Title(w.th, "There is no such file")), layout.Rigid(panel.Note(w.th, w.bar.Text())),
				layout.Rigid(layout.Spacer{Height: 10}.Layout),
				layout.Rigid(panel.Primary(w.th, &w.make, "Make a new database")))
		})
	case p.err != nil:
		say("Could not open it", p.err.Error())
	case g == nil && w.sql && w.grid != nil:
	case g != nil && w.sql && len(g.Columns) == 0:
		say("Done", fmt.Sprintf("%d rows changed", g.Changed))
	case g == nil && w.loading:
		say("Reading…", w.bar.Text())
	case g == nil:
		say("Sqliter", "Type the path of a SQLite file above.")
	case len(g.Columns) == 0:
		say("No tables", g.Banquet.Dataset)
	default:
		w.table(gtx, p)
	}
	return layout.Dimensions{Size: size}
}

// table is the rows: their numbers, a header that sorts on a click, and
// every second row shaded.
func (w *Window) table(gtx layout.Context, p *pane) {
	g := p.grid
	rh, gw, total := gtx.Dp(rowH), gtx.Dp(gutterW), gtx.Constraints.Max
	wide := gw
	for _, cw := range p.colW {
		wide += gtx.Dp(unit.Dp(cw))
	}
	if most := max(0, wide-total.X); most > 0 {
		defer w.scrollX(gtx, p, most, wide, total)
		total.Y -= gtx.Dp(12) // for the bar
		gtx.Constraints = layout.Exact(total)
	}
	fill(gtx, w.c.Side, image.Rect(0, 0, total.X, rh))
	wide = max(total.X, wide)
	header := op.Offset(image.Pt(-p.x, 0)).Push(gtx.Ops)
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
		cw := gtx.Dp(unit.Dp(p.colW[i]))
		c := &p.cols[i]
		st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if !w.sql {
				pointer.CursorPointer.Add(gtx.Ops)
			}
			if c.Hovered() && !w.sql {
				fill(gtx, w.c.Control, image.Rect(0, 0, cw, rh))
			}
			return layout.Dimensions{Size: image.Pt(cw, rh)}
		})
		w.cell(gtx, 0, cw, label, w.c.Text, false, font.Bold)
		st.Pop()
		x += cw
	}
	header.Pop()
	fill(gtx, w.c.Control, image.Rect(0, rh-1, total.X, rh))

	defer op.Offset(image.Pt(0, rh)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(image.Pt(total.X, max(0, total.Y-rh)))
	material.List(w.th, &p.rows).Layout(gtx, len(g.Rows), func(gtx layout.Context, i int) layout.Dimensions {
		defer op.Offset(image.Pt(-p.x, 0)).Push(gtx.Ops).Pop()
		if p.picks[i].Clicked(gtx) {
			at, col := gw, 0
			if h := p.picks[i].History(); len(h) > 0 {
				for ; col < len(p.colW)-1; col++ {
					if at += gtx.Dp(unit.Dp(p.colW[col])); h[len(h)-1].Position.X < at {
						break
					}
				}
			}
			p.pick(i, col)
			gtx.Execute(op.InvalidateCmd{})
		}
		if i == p.picked {
			fill(gtx, w.c.Tint, image.Rect(0, 0, wide, rh))
		} else if i%2 == 1 {
			fill(gtx, w.c.Card, image.Rect(0, 0, wide, rh))
		}
		p.picks[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(wide, rh)}
		})
		w.cell(gtx, 0, gw, fmt.Sprint(g.Banquet.Start+i+1), w.c.Muted, true, font.Normal)
		x := gw
		for c, v := range g.Rows[i] {
			cw := gtx.Dp(unit.Dp(p.colW[c]))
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

// scrollX moves the columns, which are most wider than there is room for, with
// the wheel and with a bar under them.
func (w *Window) scrollX(gtx layout.Context, p *pane, most, wide int, size image.Point) {
	area := clip.Rect{Max: size}.Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	p.pan.Add(gtx.Ops)
	pass.Pop()
	area.Pop()
	was := p.x
	p.x += p.pan.Update(gtx.Metric, gtx.Source, gtx.Now, gesture.Horizontal, pointer.ScrollRange{Min: -p.x, Max: most - p.x}, pointer.ScrollRange{})
	p.x += int(p.bar.ScrollDistance() * float32(wide))
	p.x = min(max(p.x, 0), most)
	if p.x != was {
		gtx.Execute(op.InvalidateCmd{})
	}
	b := material.Scrollbar(w.th, &p.bar)
	defer op.Offset(image.Pt(0, size.Y-gtx.Dp(b.Width()))).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(image.Pt(size.X, gtx.Dp(b.Width())))
	b.Layout(gtx, layout.Horizontal, float32(p.x)/float32(wide), float32(p.x+size.X)/float32(wide))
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
	if w.sql {
		return w.resultStatus(gtx)
	}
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

func (w *Window) resultStatus(gtx layout.Context) layout.Dimensions {
	s := ""
	switch g := w.result.grid; {
	case w.running:
		s = "Running…"
	case g != nil:
		s = fmt.Sprintf("%d rows", g.Total)
		if n := int64(len(g.Rows)); n < g.Total {
			s = fmt.Sprintf("the first %d of %d rows", n, g.Total)
		}
		if g.Changed > 0 {
			s += fmt.Sprintf(", %d changed", g.Changed)
		}
		s += fmt.Sprintf("   %.1f ms", float64(g.Took)/float64(time.Millisecond))
	}
	return layout.UniformInset(10).Layout(gtx, panel.Line(w.th, 12, s, w.c.Muted))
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
